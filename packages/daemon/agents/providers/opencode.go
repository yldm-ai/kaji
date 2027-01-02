//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// OpenCodeProvider runs OpenCode 2 or later through `opencode acp`, which takes the MCP servers of each session and runs one process per turn.
type OpenCodeProvider struct {
	*ACPProvider
	mu sync.Mutex
	// majors caches the major version of each launched binary.
	majors map[string]int
}

func NewOpenCodeProvider(conf protocol.ProviderUserConf) *OpenCodeProvider {
	acp := NewACPProvider(ACPProviderSpec{
		ID:             "opencode",
		Label:          "OpenCode",
		Description:    "OpenCode 2 coding agent",
		Command:        "opencode",
		Args:           []string{"acp"},
		DocsURL:        "https://opencode.ai",
		InstallCommand: "curl -fsSL https://opencode.ai/install | bash",
	}, conf)
	acp.awaitModels, acp.chooseModel, acp.notReady = openCodeModelsReady, openCodeModel, openCodeNotReady
	return &OpenCodeProvider{ACPProvider: acp, majors: make(map[string]int)}
}

// everyAPIRouter is the model with which EveryAPI itself picks one for each request.
const everyAPIRouter = "everyapi/smart-everyapi"

// everyAPIModelsWait bounds the wait for the models of EveryAPI. Without them the turn fails, so it is long enough for a computer that is busy with builds.
var everyAPIModelsWait = time.Minute

var errEveryAPIModelsMissing = errors.New("OpenCode did not load the models of EveryAPI, and its own would not run through EveryAPI")

// openCodeModelsReady waits for the providers of OpenCode's configuration. A session lists only OpenCode's free models until they are read, and through EveryAPI none of those may answer.
func openCodeModelsReady(launch LaunchOverride, model string, opt *acpConfigOption, waited time.Duration) (bool, error) {
	if everyAPITool(launch.Command) == "opencode" && !slices.ContainsFunc(opt.Options, func(c acpConfigChoice) bool { return strings.HasPrefix(c.Value, everyAPICommand) }) {
		if waited >= everyAPIModelsWait {
			return false, errEveryAPIModelsMissing
		}
		return false, nil
	}
	return model == "" || model == "default" || opt.hasValue(model) || waited >= acpModelsWait, nil
}

// openCodeNotReady reports that OpenCode refused a session because it still reads its providers.
func openCodeNotReady(err error) bool { return strings.Contains(err.Error(), "CatalogNotReady") }

// openCodeModel takes EveryAPI's router where OpenCode merely took the first model of the list, because EveryAPI names none in a launch without a terminal. A model from the user's configuration stays.
func openCodeModel(launch LaunchOverride, opt *acpConfigOption) string {
	if everyAPITool(launch.Command) != "opencode" || len(opt.Options) == 0 || opt.CurrentValue != opt.Options[0].Value || !opt.hasValue(everyAPIRouter) {
		return ""
	}
	return everyAPIRouter
}

func (o *OpenCodeProvider) Capabilities() protocol.AgentCapabilityFlags {
	caps := o.ACPProvider.Capabilities()
	caps.SupportsSessionListing = true
	caps.SupportsCompaction = true
	return caps
}

var openCodeModes = []protocol.SessionMode{
	{ID: "build", Label: "Build", Description: "Full coding and editing access"},
	{ID: "plan", Label: "Plan", Description: "Read-only exploration and planning"},
	autoMode,
	fullAccessMode,
}

func (o *OpenCodeProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	snap := o.ACPProvider.Snapshot(ctx)
	snap.DefaultModeID = "build"
	snap.Modes = openCodeModes
	if major, ok := openCodeMajor(snap.Version); ok && major < 2 {
		if o.conf.BinaryPath == "" {
			if other, version := probeOpenCode2(ctx, snap.BinaryPath); other != "" {
				snap.BinaryPath, snap.Version = other, version
				return snap
			}
		}
		snap.Status = protocol.ProviderStatusUnavailable
		snap.Error = openCodeOutdated(snap.Version).Error()
	}
	return snap
}

// openCodeMajor extracts the major version from the first `(?:^|\s)v?(\d+)\.\d+\.\d+` token without regex allocations.
func openCodeMajor(version string) (int, bool) {
	n := len(version)
	for i := 0; i < n; i++ {
		if i > 0 {
			prev := version[i-1]
			if prev != ' ' && prev != '\t' && prev != '\n' && prev != '\r' && prev != '\v' && prev != '\f' {
				continue
			}
		}
		j := i
		if j < n && version[j] == 'v' {
			j++
		}
		d1Start := j
		for j < n && version[j] >= '0' && version[j] <= '9' {
			j++
		}
		if j == d1Start || j >= n || version[j] != '.' {
			continue
		}
		d1End := j
		j++
		d2Start := j
		for j < n && version[j] >= '0' && version[j] <= '9' {
			j++
		}
		if j == d2Start || j >= n || version[j] != '.' {
			continue
		}
		j++
		d3Start := j
		for j < n && version[j] >= '0' && version[j] <= '9' {
			j++
		}
		if j == d3Start {
			continue
		}
		major, err := strconv.Atoi(version[d1Start:d1End])
		return major, err == nil
	}
	return 0, false
}

// openCodeOutdatedError refuses an OpenCode older than version 2.
type openCodeOutdatedError struct{ version string }

func (e *openCodeOutdatedError) Error() string {
	return fmt.Sprintf("OpenCode %s is not supported; Kaji needs OpenCode 2 or later (curl -fsSL https://opencode.ai/install | bash)", e.version)
}

func openCodeOutdated(version string) error {
	// EveryAPI writes a line of its own before the output of the program.
	version = strings.TrimSpace(version)
	version = strings.TrimSpace(version[strings.LastIndexByte(version, '\n')+1:])
	return &openCodeOutdatedError{strings.TrimPrefix(version, "opencode ")}
}

// prepare refuses an OpenCode older than version 2 and adds the acp subcommand to a profile command, which replaces the ACP client's own arguments. A version that cannot be read is let through. With an old one first on the PATH, a newer one after it runs instead.
func (o *OpenCodeProvider) prepare(ctx context.Context, launch LaunchOverride) (LaunchOverride, error) {
	bin, prefix, ok := launch.resolve(o.conf.BinaryPath, "opencode")
	if !ok {
		return launch, errors.New("opencode CLI not found on PATH; install OpenCode or choose another provider")
	}
	named := len(launch.Command) > 0
	if named {
		launch.Command = append(append([]string(nil), launch.Command...), "acp")
	}
	// EveryAPI starts what the shim finds on the PATH. Asking through both starts OpenCode several times, which takes too long on a busy computer.
	routed := false
	if launch.ShimDir != "" && everyAPITool(launch.Command) == "opencode" {
		if first, ok := lookupBinary("opencode", ""); ok {
			bin, prefix, routed = first, nil, true
		}
	}
	major, version, ok := o.major(ctx, launch, bin, prefix)
	if !ok || major >= 2 {
		return launch, nil
	}
	if routed || !named && o.conf.BinaryPath == "" {
		for _, other := range otherOpenCodes(bin) {
			if major, _, ok := o.major(ctx, launch, other, nil); ok && major >= 2 {
				if !routed {
					launch.Command = []string{other, "acp"}
				}
				return launch, nil
			}
		}
	}
	return launch, openCodeOutdated(version)
}

// major asks a program for its version; ok is false when it cannot be read. From version 2 on it is cached per binary and modification time, so an upgrade while the daemon runs is noticed.
func (o *OpenCodeProvider) major(ctx context.Context, launch LaunchOverride, bin string, prefix []string) (major int, version string, ok bool) {
	key := strings.Join(append([]string{binaryStamp(bin)}, prefix...), "\x00")
	o.mu.Lock()
	major, ok = o.majors[key]
	o.mu.Unlock()
	if ok {
		return major, "", true
	}
	vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(vctx, bin, append(prefix, "--version")...)
	cmd.WaitDelay = time.Second
	launch.apply(cmd)
	out, err := cmd.Output()
	if err != nil {
		return 0, "", false
	}
	major, ok = openCodeMajor(string(out))
	if ok && major >= 2 {
		o.mu.Lock()
		o.majors[key] = major
		o.mu.Unlock()
	}
	return major, string(out), ok
}

// otherOpenCodes lists the other opencode programs on the PATH, in its order. OpenCode's installer puts version 2 in a folder of its own and leaves the version 1 of a package manager where it is.
func otherOpenCodes(first string) []string {
	var found []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if bin, err := exec.LookPath(filepath.Join(dir, "opencode")); err == nil && bin != first && !slices.Contains(found, bin) {
			found = append(found, bin)
		}
	}
	return found
}

// probeOpenCode2 returns the first OpenCode of version 2 or later on the PATH beside first, as far as the versions are known by now.
func probeOpenCode2(ctx context.Context, first string) (bin, version string) {
	for _, other := range otherOpenCodes(first) {
		version := probeBinaryVersion(ctx, other)
		if major, ok := openCodeMajor(version); ok && major >= 2 {
			return other, version
		}
	}
	return "", ""
}

var openCodeOnPath = sync.OnceValue(func() *OpenCodeProvider { return NewOpenCodeProvider(protocol.ProviderUserConf{}) })

// HasProgram reports whether a program that Kaji can run is on the PATH. An OpenCode older than version 2 is none.
// Note: see .agents/notes/implemented/bug-fix/2026-12-30-a-connected-host-gets-every-agent.md.
func HasProgram(program string) bool {
	if _, err := exec.LookPath(program); err != nil {
		return false
	}
	if program != "opencode" {
		return true
	}
	_, err := openCodeOnPath().prepare(context.Background(), LaunchOverride{})
	_, old := errors.AsType[*openCodeOutdatedError](err)
	return !old
}

func (o *OpenCodeProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	launch, err := o.prepare(ctx, req.Launch)
	if err != nil {
		return TurnResult{}, err
	}
	req.Launch = launch
	return o.ACPProvider.RunTurn(ctx, req, sink)
}

func (o *OpenCodeProvider) FetchCatalog(ctx context.Context, launch LaunchOverride) (ProviderCatalog, error) {
	return o.FetchCatalogIn(ctx, launch, probeDir())
}

func (o *OpenCodeProvider) FetchCatalogIn(ctx context.Context, launch LaunchOverride, dir string) (ProviderCatalog, error) {
	launch, err := o.prepare(ctx, launch)
	if err != nil {
		return ProviderCatalog{}, err
	}
	cat, err := o.ACPProvider.FetchCatalogIn(ctx, launch, dir)
	if err != nil {
		return ProviderCatalog{}, err
	}
	if len(cat.Modes) > 0 && !hasMode(cat.Modes, fullAccessMode.ID) {
		cat.Modes = append(slices.Clone(cat.Modes), fullAccessMode)
	}
	return cat, nil
}

// Compact runs OpenCode's /compact command, which answers the prompt once the summary is stored.
func (o *OpenCodeProvider) Compact(ctx context.Context, req CompactRequest, sink EventSink) (TurnResult, error) {
	if req.Resume == nil || req.Resume.ProviderSessionID == "" {
		return TurnResult{}, errors.New("this session has no OpenCode session to compact yet")
	}
	turn := req.TurnRequest
	turn.Prompt = compactCommand(req.Instructions)
	turn.SystemPrompt = ""
	return o.RunTurn(ctx, turn, sink)
}

// openSession starts an ACP process outside a turn and initializes it. It has the environment of the provider, which can name the folder that OpenCode keeps its sessions in.
func (o *OpenCodeProvider) openSession(ctx context.Context, cwd string, onNotify func(string, json.RawMessage)) (*stdioRPC, error) {
	launch, err := o.prepare(ctx, LaunchOverride{Env: o.conf.Env})
	if err != nil {
		return nil, err
	}
	bin, args, env, ok := o.launch(launch)
	if !ok {
		return nil, errNotInstalled
	}
	if cwd == "" {
		cwd = probeDir()
	}
	if onNotify == nil {
		onNotify = func(string, json.RawMessage) {}
	}
	rpc, err := startStdioRPC(ctx, bin, args, cwd, env, onNotify)
	if err != nil {
		return nil, err
	}
	if _, err := rpc.Call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "kaji", "version": "0.1.0"},
	}); err != nil {
		rpc.Close()
		return nil, err
	}
	return rpc, nil
}

// ListSessions lists the latest OpenCode sessions, those of cwd when it is set, without the child sessions its subagents ran in.
func (o *OpenCodeProvider) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	if _, ok := lookupBinary(o.conf.BinaryPath, "opencode"); !ok {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	rpc, err := o.openSession(ctx, cwd, nil)
	if err != nil {
		return nil, err
	}
	defer rpc.Close()
	params := map[string]any{}
	if cwd != "" {
		params["cwd"] = cwd
	}
	raw, err := rpc.Call(ctx, "session/list", params)
	if err != nil {
		return nil, err
	}
	var list struct {
		Sessions []struct {
			SessionID string                     `json:"sessionId"`
			Cwd       string                     `json:"cwd"`
			Title     string                     `json:"title"`
			UpdatedAt time.Time                  `json:"updatedAt"`
			Meta      map[string]json.RawMessage `json:"_meta"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("opencode session/list: %w", err)
	}
	var out []protocol.ProviderSessionSummary
	for _, s := range list.Sessions {
		if _, child := s.Meta["opencode/child-session"]; child || s.SessionID == "" {
			continue
		}
		out = append(out, protocol.ProviderSessionSummary{Provider: "opencode", ProviderSessionID: s.SessionID, Cwd: s.Cwd, Title: s.Title, UpdatedAt: s.UpdatedAt})
		if len(out) == 25 {
			break
		}
	}
	return out, nil
}

// ReadSessionHistory rebuilds a session's timeline from the conversation session/load streams.
func (o *OpenCodeProvider) ReadSessionHistory(ctx context.Context, providerSessionID, cwd string) ([]protocol.TimelineItem, error) {
	if strings.TrimSpace(providerSessionID) == "" {
		return nil, nil
	}
	var mu sync.Mutex
	h := acpHistory{tools: make(map[string]int)}
	rpc, err := o.openSession(ctx, cwd, func(method string, params json.RawMessage) {
		if method == "session/update" {
			mu.Lock()
			h.add(params)
			mu.Unlock()
		}
	})
	if err != nil {
		return nil, err
	}
	defer rpc.Close()
	if cwd == "" {
		cwd = probeDir()
	}
	if _, err := rpc.Call(ctx, "session/load", map[string]any{"sessionId": providerSessionID, "cwd": cwd, "mcpServers": []any{}}); err != nil {
		if acpNoSuchSession(err) {
			return nil, ErrNoSuchConversation
		}
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	return h.finish(), nil
}

// acpHistory collects replayed session updates as timeline items, joining the chunks of one message in O(N) time.
type acpHistory struct {
	items []protocol.TimelineItem
	// lastType / lastMsgID identify the message the latest item belongs to; zero when it is not text.
	lastType  protocol.TimelineItemType
	lastMsgID string
	lastBuf   strings.Builder
	tools     map[string]int
	// calls holds what the updates of each tool call said so far.
	calls map[string]*ACPToolCall
}

func (h *acpHistory) flush() {
	if h.lastType != "" && h.lastBuf.Len() > 0 && len(h.items) > 0 {
		h.items[len(h.items)-1].Text = h.lastBuf.String()
	}
	h.lastBuf.Reset()
}

func (h *acpHistory) finish() []protocol.TimelineItem {
	h.flush()
	return h.items
}

func (h *acpHistory) appendChunk(typ protocol.TimelineItemType, msgID, text string) {
	// Kaji's own instructions went out as a separate block of the prompt.
	if text == "" || (typ == protocol.TimelineUserMessage && strings.HasPrefix(text, "<system-instructions>")) {
		return
	}
	if h.lastType == typ && h.lastMsgID == msgID {
		writeBuilderString2x(&h.lastBuf, text)
		return
	}
	h.flush()
	h.lastType = typ
	h.lastMsgID = strings.Clone(msgID)
	writeBuilderString2x(&h.lastBuf, text)
	h.items = append(h.items, protocol.TimelineItem{Type: typ})
}

func (h *acpHistory) add(raw json.RawMessage) {
	upd := gjson.GetBytes(raw, "update")
	if !upd.IsObject() {
		return
	}
	var sessionUpdate, msgID, text string
	upd.ForEach(func(k, v gjson.Result) bool {
		switch k.Str {
		case "sessionUpdate":
			sessionUpdate = v.Str
		case "messageId":
			if v.Type == gjson.String {
				msgID = v.Str
			}
		case "content":
			if v.IsObject() {
				if t := v.Get("text"); t.Type == gjson.String {
					text = t.Str
				}
			}
		}
		return true
	})

	var typ protocol.TimelineItemType
	switch sessionUpdate {
	case "user_message_chunk":
		typ = protocol.TimelineUserMessage
	case "agent_message_chunk":
		typ = protocol.TimelineAssistantMessage
	case "agent_thought_chunk":
		typ = protocol.TimelineReasoning
	}
	if typ != "" {
		h.appendChunk(typ, msgID, text)
		return
	}
	if sessionUpdate != "tool_call" && sessionUpdate != "tool_call_update" {
		return
	}
	var u acpNotificationUpdate
	if jsonv2.Unmarshal([]byte(upd.Raw), &u, jsonv2Compat) != nil || u.ToolCallID == "" {
		return
	}
	title := ""
	if u.Title != nil {
		title = *u.Title
	}
	i, seen := h.tools[u.ToolCallID]
	if !seen {
		h.flush()
		i = len(h.items)
		h.tools[u.ToolCallID] = i
		h.lastType = ""
		h.lastMsgID = ""
		h.items = append(h.items, protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: u.ToolCallID, ToolName: title, ToolStatus: protocol.ToolCallCompleted})
	}
	if h.calls == nil {
		h.calls = map[string]*ACPToolCall{}
	}
	call := h.calls[u.ToolCallID]
	if call == nil {
		call = &ACPToolCall{}
		h.calls[u.ToolCallID] = call
	}
	call.merge(&u, title, decodeACPJSONValue(u.RawInput), len(u.RawInput) > 0, decodeACPJSONValue(u.RawOutput), len(u.RawOutput) > 0)
	it := &h.items[i]
	it.Detail = acpToolDetail(*call)
	if u.Status == "failed" {
		it.ToolStatus = protocol.ToolCallFailed
	}
}
