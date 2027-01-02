//go:build !js

package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Plugin process protocol: newline-delimited JSON objects with a "type" field over the plugin's stdin/stdout, mirroring Paseo's plugin-process-protocol.ts. Any stdout line that is not such an object, and all of stderr, is recorded in the plugin's log tail.
const (
	pluginReadyTimeout   = 30 * time.Second
	pluginRequestTimeout = 30 * time.Second
	pluginStopGrace      = 5 * time.Second
)

// ProviderContribution registers an ACP agent provider launched by command.
type ProviderContribution struct {
	ID          string            `json:"id"`
	Label       string            `json:"label"`
	Description string            `json:"description,omitempty"`
	Command     []string          `json:"command"`
	Env         map[string]string `json:"env,omitempty"`
	DocsURL     string            `json:"docsUrl,omitempty"`
	LaunchWrap  bool              `json:"launchWrap,omitempty"`
	Models      []struct {
		ID        string `json:"id"`
		Label     string `json:"label"`
		IsDefault bool   `json:"isDefault,omitempty"`
	} `json:"models,omitempty"`
}

// UsageSourceContribution registers a usage source answered by usage.fetch.
type UsageSourceContribution struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Provider string `json:"provider,omitempty"`
}

// TunnelProviderContribution registers a tunnel provider answered by tunnel.open / tunnel.close.
type TunnelProviderContribution struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// ToolContribution is a session tool definition; execution stays in the plugin process.
type ToolContribution struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

// WorktreeManagerCaps declares that the plugin takes over git worktree creation (and optionally removal).
type WorktreeManagerCaps struct {
	HasRemove bool `json:"hasRemove"`
}

// Contributions is what a plugin process declares in its "ready" message. A later "ready" replaces it.
type Contributions struct {
	Methods         []string                     `json:"methods,omitempty"`
	Subscriptions   []string                     `json:"subscriptions,omitempty"`
	Providers       []ProviderContribution       `json:"providers,omitempty"`
	UsageSources    []UsageSourceContribution    `json:"usageSources,omitempty"`
	Hooks           []string                     `json:"hooks,omitempty"`
	Tools           []ToolContribution           `json:"tools,omitempty"`
	WorktreeManager *WorktreeManagerCaps         `json:"worktreeManager,omitempty"`
	TunnelProviders []TunnelProviderContribution `json:"tunnelProviders,omitempty"`
}

func (c Contributions) hasHook(name string) bool {
	for _, h := range c.Hooks {
		if h == name {
			return true
		}
	}
	return false
}

func (c Contributions) tool(name string) (ToolContribution, bool) {
	for _, t := range c.Tools {
		if t.Name == name {
			return t, true
		}
	}
	return ToolContribution{}, false
}

// processMessage is the union of every plugin-to-daemon message.
type processMessage struct {
	Type           string          `json:"type"`
	RequestID      string          `json:"requestId,omitempty"`
	Output         json.RawMessage `json:"output,omitempty"`
	Error          string          `json:"error,omitempty"`
	SubscriptionID string          `json:"subscriptionId,omitempty"`
	Event          json.RawMessage `json:"event,omitempty"`
	ExposureID     string          `json:"exposureId,omitempty"`
	Level          string          `json:"level,omitempty"`
	Message        string          `json:"message,omitempty"`
	Notification   json.RawMessage `json:"notification,omitempty"`
	Item           json.RawMessage `json:"item,omitempty"`
	// Labels carries a workspace.labels.set request: {workspaceId, add, remove}.
	Labels json.RawMessage `json:"labels,omitempty"`
	// ChatMessage carries a chat.message from the chat service that the manifest declares.
	ChatMessage json.RawMessage `json:"chatMessage,omitempty"`
	Contributions
}

type processReply struct {
	output json.RawMessage
	err    error
}

type tunnelEvent struct {
	url string
	err error
}

type pluginProcess struct {
	pluginID string
	mgr      *Manager
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	logs     *logRing
	// chats means that the manifest lets the process bring chat messages.
	chats bool

	// writeSlot is held by the message that is being written to stdin.
	writeSlot chan struct{}
	reqSeq    atomic.Uint64

	mu       sync.Mutex
	status   string
	lastErr  string
	contrib  Contributions
	pending  map[string]chan processReply
	tunnels  map[string]chan tunnelEvent
	stopping bool

	readyOnce sync.Once
	ready     chan struct{}
	done      chan struct{}
	dead      atomic.Bool
}

// resolvePluginCommand resolves a manifest argv: a relative executable path stays confined to the plugin directory, a bare name resolves on PATH.
func resolvePluginCommand(root string, argv []string) ([]string, error) {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return nil, errors.New("plugin server.command must be a non-empty argv array")
	}
	out := append([]string(nil), argv...)
	exe := out[0]
	if strings.ContainsRune(exe, '/') || strings.ContainsRune(exe, filepath.Separator) {
		if filepath.IsAbs(exe) {
			return out, nil
		}
		full := filepath.Join(root, filepath.Clean(filepath.FromSlash(exe)))
		rel, err := filepath.Rel(root, full)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("plugin server command %q escapes plugin root", exe)
		}
		out[0] = full
		return out, nil
	}
	p, err := exec.LookPath(exe)
	if err != nil {
		return nil, fmt.Errorf("plugin server command %q not found on PATH", exe)
	}
	out[0] = p
	return out, nil
}

func startPluginProcess(ctx context.Context, mgr *Manager, p protocol.PluginManifest, logs *logRing) (*pluginProcess, error) {
	root, err := filepath.Abs(p.Path)
	if err != nil {
		return nil, err
	}
	argv, err := resolvePluginCommand(root, p.Server.Command)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = root
	dataDir := mgr.pluginDataDir(p.ID)
	env := append(childenv.Environ(),
		"KAJI_PLUGIN_ID="+p.ID,
		"KAJI_PLUGIN_DIR="+root,
		"KAJI_PLUGIN_DATA_DIR="+dataDir,
	)
	for k, v := range p.Server.Env {
		env = append(env, k+"="+v)
	}
	cmd.Env = env
	procgroup.Isolate(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderrW := &lineWriter{stream: "stderr", ring: logs}
	cmd.Stderr = stderrW
	// A child that outlives the server and holds its output must not hide that the server is gone.
	cmd.WaitDelay = toolExitGrace
	proc := &pluginProcess{
		pluginID:  p.ID,
		mgr:       mgr,
		cmd:       cmd,
		stdin:     stdin,
		logs:      logs,
		chats:     p.Chat != nil,
		writeSlot: make(chan struct{}, 1),
		status:    protocol.PluginStatusStarting,
		pending:   make(map[string]chan processReply),
		tunnels:   make(map[string]chan tunnelEvent),
		ready:     make(chan struct{}),
		done:      make(chan struct{}),
	}
	logs.add("kaji", "loading: "+strings.Join(argv, " "))
	if err := cmd.Start(); err != nil {
		logs.add("stderr", "start failed: "+err.Error())
		return nil, err
	}
	go proc.readLoop(stdout)
	go func() {
		werr := cmd.Wait()
		if errors.Is(werr, exec.ErrWaitDelay) {
			werr = nil
		}
		stderrW.flush()
		proc.exited(werr)
	}()

	settings, _ := mgr.GetSettings(p.ID)
	if settings == nil {
		settings = map[string]any{}
	}
	if err := proc.send(map[string]any{
		"type":              "initialize",
		"pluginId":          p.ID,
		"pluginDirectory":   root,
		"settingsDirectory": dataDir,
		"appVersion":        "kaji",
		"settings":          settings,
	}); err != nil {
		proc.stop()
		return nil, err
	}
	select {
	case <-proc.ready:
	case <-proc.done:
		return nil, fmt.Errorf("plugin %s exited before ready: %s", p.ID, proc.lastError())
	case <-ctx.Done():
		proc.stop()
		return nil, fmt.Errorf("plugin %s was stopped before it was ready", p.ID)
	case <-time.After(pluginReadyTimeout):
		proc.stop()
		return nil, fmt.Errorf("plugin %s did not send ready within %s", p.ID, pluginReadyTimeout)
	}
	return proc, nil
}

func (p *pluginProcess) lastError() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastErr
}

func (p *pluginProcess) currentStatus() (string, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status, p.lastErr
}

func (p *pluginProcess) contributions() Contributions {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.contrib
}

func (p *pluginProcess) alive() bool {
	if p.dead.Load() {
		return false
	}
	select {
	case <-p.done:
		p.dead.Store(true)
		return false
	default:
		return true
	}
}

var (
	pluginJSONMarshalOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsontext.EscapeForHTML(false),
	)
	pluginJSONUnmarshalOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsonv1.ReportErrorsWithLegacySemantics(false),
	)
)

type pooledPluginEncoder struct {
	buf bytes.Buffer
	enc *jsontext.Encoder
}

var (
	pluginSendEncPool = sync.Pool{
		New: func() any {
			pe := &pooledPluginEncoder{}
			pe.buf.Grow(512)
			pe.enc = jsontext.NewEncoder(&pe.buf, pluginJSONMarshalOpts)
			return pe
		},
	}
	pluginWriteDonePool = sync.Pool{
		New: func() any {
			return make(chan error, 1)
		},
	}
	pluginSendTimerPool = sync.Pool{
		New: func() any {
			t := time.NewTimer(pluginRequestTimeout)
			t.Stop()
			return t
		},
	}
)

func (pe *pooledPluginEncoder) release() {
	if pe.buf.Cap() <= 64*1024 {
		pe.buf.Reset()
		pluginSendEncPool.Put(pe)
	}
}

// send writes a message that no caller waits on.
func (p *pluginProcess) send(msg map[string]any) error {
	pe := pluginSendEncPool.Get().(*pooledPluginEncoder)
	handedOver := false
	defer func() {
		if !handedOver {
			pe.release()
		}
	}()
	pe.buf.Reset()
	pe.enc.Reset(&pe.buf, pluginJSONMarshalOpts)
	if err := jsonv2.MarshalEncode(pe.enc, msg); err != nil {
		return err
	}
	payload := pe.buf.Bytes()
	var timer *time.Timer
	select {
	case p.writeSlot <- struct{}{}:
	default:
		timer = pluginSendTimerPool.Get().(*time.Timer)
		timer.Reset(pluginRequestTimeout)
		select {
		case p.writeSlot <- struct{}{}:
		case <-timer.C:
			pluginSendTimerPool.Put(timer)
			return fmt.Errorf("plugin %s does not read its input: %w", p.pluginID, context.DeadlineExceeded)
		}
	}
	if !p.alive() {
		<-p.writeSlot
		if timer != nil {
			timer.Stop()
			pluginSendTimerPool.Put(timer)
		}
		return fmt.Errorf("plugin %s is not running", p.pluginID)
	}
	handedOver = true
	written := pluginWriteDonePool.Get().(chan error)
	go func() {
		_, err := p.stdin.Write(payload)
		pe.release()
		<-p.writeSlot
		written <- err
	}()
	if timer == nil {
		timer = pluginSendTimerPool.Get().(*time.Timer)
		timer.Reset(pluginRequestTimeout)
	}
	select {
	case err := <-written:
		timer.Stop()
		pluginSendTimerPool.Put(timer)
		pluginWriteDonePool.Put(written)
		return err
	case <-timer.C:
		pluginSendTimerPool.Put(timer)
		return fmt.Errorf("plugin %s does not read its input: %w", p.pluginID, context.DeadlineExceeded)
	}
}

// sendContext writes a message to the plugin, and gives up when ctx ends: a plugin that does not read its input blocks the write once the pipe is full. A write that has begun goes on, because half a message would spoil the next one.
func (p *pluginProcess) sendContext(ctx context.Context, msg map[string]any) error {
	pe := pluginSendEncPool.Get().(*pooledPluginEncoder)
	handedOver := false
	defer func() {
		if !handedOver {
			pe.release()
		}
	}()
	pe.buf.Reset()
	pe.enc.Reset(&pe.buf, pluginJSONMarshalOpts)
	if err := jsonv2.MarshalEncode(pe.enc, msg); err != nil {
		return err
	}
	payload := pe.buf.Bytes()
	select {
	case p.writeSlot <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("plugin %s does not read its input: %w", p.pluginID, ctx.Err())
	}
	if !p.alive() {
		<-p.writeSlot
		return fmt.Errorf("plugin %s is not running", p.pluginID)
	}
	handedOver = true
	written := pluginWriteDonePool.Get().(chan error)
	go func() {
		_, err := p.stdin.Write(payload)
		pe.release()
		<-p.writeSlot
		written <- err
	}()
	select {
	case err := <-written:
		pluginWriteDonePool.Put(written)
		return err
	case <-ctx.Done():
		return fmt.Errorf("plugin %s does not read its input: %w", p.pluginID, ctx.Err())
	}
}

// call sends a correlated request and waits for its result or error message.
func (p *pluginProcess) call(ctx context.Context, msg map[string]any) (json.RawMessage, error) {
	var idBuf [24]byte
	idBytes := append(idBuf[:0], "req-"...)
	idBytes = strconv.AppendUint(idBytes, p.reqSeq.Add(1), 36)
	reqID := string(idBytes)
	msg["requestId"] = reqID
	ch := make(chan processReply, 1)
	p.mu.Lock()
	p.pending[reqID] = ch
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, reqID)
		p.mu.Unlock()
	}()
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, pluginRequestTimeout)
		defer cancel()
	}
	if err := p.sendContext(ctx, msg); err != nil {
		return nil, err
	}
	select {
	case r := <-ch:
		return r.output, r.err
	case <-p.done:
		return nil, fmt.Errorf("plugin %s stopped: %s", p.pluginID, p.lastError())
	case <-ctx.Done():
		return nil, fmt.Errorf("plugin %s %v timed out: %w", p.pluginID, msg["type"], ctx.Err())
	}
}

// tryDispatchFastJSON decodes and dispatches high-frequency plugin messages using gjson
// without allocating a full processMessage via reflection. Returns handled=false to fall back
// to jsonv2.Unmarshal for control messages or unexpected shapes.
func (p *pluginProcess) tryDispatchFastJSON(trimmed []byte) (handled bool) {
	if !gjson.ValidBytes(trimmed) {
		return false
	}
	root := gjson.ParseBytes(trimmed)
	if !root.IsObject() {
		return false
	}
	var typ, level, message, reqID, errMsg, subID, expID string
	var outputRaw, eventRaw string
	var hasType, complexMsg bool
	root.ForEach(func(k, v gjson.Result) bool {
		switch k.Str {
		case "type":
			if v.Type != gjson.String {
				complexMsg = true
				return false
			}
			typ = v.Str
			hasType = true
		case "level":
			if v.Type != gjson.String && v.Type != gjson.Null {
				complexMsg = true
				return false
			}
			level = v.Str
		case "message":
			if v.Type != gjson.String && v.Type != gjson.Null {
				complexMsg = true
				return false
			}
			message = v.Str
		case "requestId":
			if v.Type != gjson.String && v.Type != gjson.Null {
				complexMsg = true
				return false
			}
			reqID = v.Str
		case "error":
			if v.Type != gjson.String && v.Type != gjson.Null {
				complexMsg = true
				return false
			}
			errMsg = v.Str
		case "output":
			outputRaw = v.Raw
		case "subscriptionId":
			if v.Type != gjson.String && v.Type != gjson.Null {
				complexMsg = true
				return false
			}
			subID = v.Str
		case "event":
			eventRaw = v.Raw
		case "exposureId":
			if v.Type != gjson.String && v.Type != gjson.Null {
				complexMsg = true
				return false
			}
			expID = v.Str
		default:
			if strings.EqualFold(k.Str, "type") || strings.EqualFold(k.Str, "level") ||
				strings.EqualFold(k.Str, "message") || strings.EqualFold(k.Str, "requestId") ||
				strings.EqualFold(k.Str, "error") || strings.EqualFold(k.Str, "output") ||
				strings.EqualFold(k.Str, "subscriptionId") || strings.EqualFold(k.Str, "event") ||
				strings.EqualFold(k.Str, "exposureId") {
				complexMsg = true
				return false
			}
		}
		return true
	})
	if complexMsg || !hasType || typ == "" {
		return false
	}
	switch typ {
	case "log":
		var text string
		if level != "" {
			text = "[" + level + "] " + message
		} else {
			text = strings.Clone(message)
		}
		p.logs.add("stdout", text)
		return true
	case "result", "error":
		p.mu.Lock()
		ch := p.pending[reqID]
		p.mu.Unlock()
		if ch == nil {
			return true
		}
		var reply processReply
		if typ == "error" {
			reply = processReply{err: errors.New(strings.Clone(errMsg))}
		} else if outputRaw != "" {
			reply = processReply{output: json.RawMessage(bytes.Clone([]byte(outputRaw)))}
		}
		select {
		case ch <- reply:
		default:
			p.logs.add("kaji", "ignored duplicate reply for "+strings.Clone(reqID))
		}
		return true
	case "subscription.event":
		var ev json.RawMessage
		if eventRaw != "" {
			ev = json.RawMessage(bytes.Clone([]byte(eventRaw)))
		}
		p.mgr.subscriptionEvent(p.pluginID, strings.Clone(subID), ev)
		return true
	case "subscription.closed":
		p.mgr.subscriptionClosed(p.pluginID, strings.Clone(subID), strings.Clone(errMsg))
		return true
	case "fatal":
		ownedErr := strings.Clone(errMsg)
		p.mu.Lock()
		p.lastErr = ownedErr
		p.mu.Unlock()
		p.logs.add("stderr", "fatal: "+ownedErr)
		return true
	case "tunnel.closed":
		ownedErr := strings.Clone(errMsg)
		if ownedErr == "" {
			ownedErr = "tunnel closed"
		}
		ownedExp := strings.Clone(expID)
		p.deliverTunnel(ownedExp, tunnelEvent{err: errors.New(ownedErr)})
		p.mgr.tunnelClosed(ownedExp)
		return true
	default:
		return false
	}
}

func (p *pluginProcess) readLoop(r io.Reader) {
	lines := stdiorpc.NewLineReader(r)
	for line := range lines.Lines() {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		if trimmed[0] == '{' && p.tryDispatchFastJSON(trimmed) {
			continue
		}
		var msg processMessage
		if trimmed[0] != '{' || jsonv2.Unmarshal(trimmed, &msg, pluginJSONUnmarshalOpts) != nil || msg.Type == "" {
			p.logs.add("stdout", string(trimmed))
			continue
		}
		p.handle(msg)
	}
	// A plugin whose output can no longer be read would block on a full pipe, so it is failed with the read error instead.
	if err := lines.Err(); err != nil {
		p.mu.Lock()
		if p.lastErr == "" {
			p.lastErr = "reading plugin output: " + err.Error()
		}
		p.mu.Unlock()
		procgroup.Kill(p.cmd)
	}
}

func (p *pluginProcess) handle(msg processMessage) {
	switch msg.Type {
	case "ready":
		p.mu.Lock()
		p.contrib = msg.Contributions
		p.status = protocol.PluginStatusRunning
		p.mu.Unlock()
		first := false
		p.readyOnce.Do(func() {
			first = true
			p.logs.add("kaji", "ready")
			close(p.ready)
		})
		if !first {
			p.mgr.contributionsChanged()
		}
	case "result", "error":
		p.mu.Lock()
		ch := p.pending[msg.RequestID]
		p.mu.Unlock()
		if ch == nil {
			return
		}
		reply := processReply{output: msg.Output}
		if msg.Type == "error" {
			reply = processReply{err: errors.New(msg.Error)}
		}
		// Non-blocking: a duplicate reply for the same request must not stall the read loop, which also serves every other request.
		select {
		case ch <- reply:
		default:
			p.logs.add("kaji", "ignored duplicate reply for "+msg.RequestID)
		}
	case "hooks.changed", "worktree_manager.changed", "tunnel_providers.changed":
		// Paseo plugins re-register these contributions at runtime without re-sending ready.
		p.mu.Lock()
		switch msg.Type {
		case "hooks.changed":
			p.contrib.Hooks = msg.Hooks
		case "worktree_manager.changed":
			p.contrib.WorktreeManager = msg.WorktreeManager
		case "tunnel_providers.changed":
			p.contrib.TunnelProviders = msg.TunnelProviders
		}
		p.mu.Unlock()
		p.mgr.contributionsChanged()
	case "subscription.event":
		p.mgr.subscriptionEvent(p.pluginID, msg.SubscriptionID, msg.Event)
	case "subscription.closed":
		p.mgr.subscriptionClosed(p.pluginID, msg.SubscriptionID, msg.Error)
	case "notification.send":
		var in NotificationInput
		if err := jsonv2.Unmarshal(msg.Notification, &in, pluginJSONUnmarshalOpts); err != nil {
			_ = p.send(map[string]any{"type": "notification.error", "requestId": msg.RequestID, "error": "invalid notification: " + err.Error()})
			return
		}
		status, id, err := p.mgr.dispatchNotification(p.pluginID, in)
		if err != nil {
			_ = p.send(map[string]any{"type": "notification.error", "requestId": msg.RequestID, "error": err.Error()})
			return
		}
		result := map[string]any{"status": status}
		if id != "" {
			result["notificationId"] = id
		}
		_ = p.send(map[string]any{"type": "notification.result", "requestId": msg.RequestID, "result": result})
	case "timeline.append":
		var req protocol.SessionTimelineAppendRequest
		err := jsonv2.Unmarshal(msg.Item, &req, pluginJSONUnmarshalOpts)
		if err == nil {
			req.PluginID = p.pluginID
			err = p.mgr.timelineAppend(req)
		}
		if err != nil {
			_ = p.send(map[string]any{"type": "timeline.append.error", "requestId": msg.RequestID, "error": err.Error()})
			return
		}
		_ = p.send(map[string]any{"type": "timeline.append.result", "requestId": msg.RequestID})
	case "workspace.labels.set":
		// Amp plugins label threads; a Kaji plugin labels workspaces through the same daemon path as sessions and the CLI.
		var req protocol.WorkspaceLabelsEditRequest
		err := jsonv2.Unmarshal(msg.Labels, &req, pluginJSONUnmarshalOpts)
		var res protocol.WorkspaceLabelsEditResponse
		if err == nil {
			res, err = p.mgr.setWorkspaceLabels(req)
		}
		if err != nil {
			_ = p.send(map[string]any{"type": "workspace.labels.set.error", "requestId": msg.RequestID, "error": err.Error()})
			return
		}
		_ = p.send(map[string]any{"type": "workspace.labels.set.result", "requestId": msg.RequestID, "result": res})
	case "chat.message":
		err := p.chatMessage(msg.ChatMessage)
		if msg.RequestID == "" {
			return
		}
		// The answer says that the message reached Kaji, never whether its chat may ask.
		if err != nil {
			_ = p.send(map[string]any{"type": "chat.message.error", "requestId": msg.RequestID, "error": err.Error()})
			return
		}
		_ = p.send(map[string]any{"type": "chat.message.result", "requestId": msg.RequestID})
	case "tunnel.event":
		var ev struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		}
		_ = jsonv2.Unmarshal(msg.Event, &ev, pluginJSONUnmarshalOpts)
		if ev.URL != "" {
			p.deliverTunnel(msg.ExposureID, tunnelEvent{url: ev.URL})
		}
	case "tunnel.closed":
		errMsg := msg.Error
		if errMsg == "" {
			errMsg = "tunnel closed"
		}
		p.deliverTunnel(msg.ExposureID, tunnelEvent{err: errors.New(errMsg)})
		p.mgr.tunnelClosed(msg.ExposureID)
	case "log":
		text := msg.Message
		if msg.Level != "" {
			text = "[" + msg.Level + "] " + text
		}
		p.logs.add("stdout", text)
	case "fatal":
		p.mu.Lock()
		p.lastErr = msg.Error
		p.mu.Unlock()
		p.logs.add("stderr", "fatal: "+msg.Error)
	default:
		p.logs.add("kaji", "ignored unknown message type "+msg.Type)
	}
}

func (p *pluginProcess) deliverTunnel(exposureID string, ev tunnelEvent) {
	p.mu.Lock()
	ch := p.tunnels[exposureID]
	p.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- ev:
	default:
	}
}

// openTunnel asks the plugin to expose target and waits for the first URL event.
func (p *pluginProcess) openTunnel(ctx context.Context, providerID, exposureID, target string) (url string, err error) {
	defer func() {
		if err != nil {
			p.mu.Lock()
			delete(p.tunnels, exposureID)
			p.mu.Unlock()
		}
	}()
	ch := make(chan tunnelEvent, 4)
	p.mu.Lock()
	p.tunnels[exposureID] = ch
	p.mu.Unlock()
	if err := p.sendContext(ctx, map[string]any{
		"type":       "tunnel.open",
		"exposureId": exposureID,
		"providerId": providerID,
		"target":     map[string]any{"url": target},
	}); err != nil {
		return "", err
	}
	select {
	case ev := <-ch:
		return ev.url, ev.err
	case <-p.done:
		return "", fmt.Errorf("plugin %s stopped", p.pluginID)
	case <-ctx.Done():
		_ = p.closeTunnel(exposureID)
		return "", ctx.Err()
	}
}

func (p *pluginProcess) closeTunnel(exposureID string) error {
	p.mu.Lock()
	delete(p.tunnels, exposureID)
	p.mu.Unlock()
	return p.send(map[string]any{"type": "tunnel.close", "exposureId": exposureID})
}

func (p *pluginProcess) exited(err error) {
	p.mu.Lock()
	stopping := p.stopping
	if stopping {
		p.status = protocol.PluginStatusStopped
	} else {
		p.status = protocol.PluginStatusFailed
		if p.lastErr == "" {
			if err != nil {
				p.lastErr = "process exited: " + err.Error()
			} else {
				p.lastErr = "process exited"
			}
		}
	}
	lastErr := p.lastErr
	p.mu.Unlock()
	p.dead.Store(true)
	close(p.done)
	if stopping {
		p.logs.add("kaji", "stopped")
	} else {
		p.logs.add("kaji", "failed: "+lastErr)
	}
	// Run outside the exit path: stop() may be waiting on done while holding no manager lock, but processExited takes it.
	go p.mgr.processExited(p)
}

// stop asks the plugin to shut down, then kills its process group after a grace period.
func (p *pluginProcess) stop() {
	p.mu.Lock()
	if p.stopping {
		p.mu.Unlock()
		<-p.done
		return
	}
	p.stopping = true
	p.mu.Unlock()
	p.logs.add("kaji", "stopping")
	grace, cancel := context.WithTimeout(context.Background(), pluginStopGrace)
	defer cancel()
	_ = p.sendContext(grace, map[string]any{"type": "shutdown"})
	select {
	case p.writeSlot <- struct{}{}:
		_ = p.stdin.Close()
		<-p.writeSlot
	case <-grace.Done():
	}
	select {
	case <-p.done:
	case <-grace.Done():
		procgroup.Kill(p.cmd)
		<-p.done
	}
	// Reap anything the plugin left in its process group.
	procgroup.Kill(p.cmd)
}
