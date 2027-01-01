//go:build !js

package providers

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/daemon/agents/toolaction"
	"github.com/yldm-ai/kaji/packages/daemon/agents/toolhooks"
	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var jsonv2Compat = jsonv2.JoinOptions(
	jsontext.AllowDuplicateNames(true),
	jsontext.AllowInvalidUTF8(true),
)

// ACPProviderSpec configures an ACP (Agent Client Protocol) JSON-RPC 2.0 or streaming CLI provider.
type ACPProviderSpec struct {
	ID             string
	Label          string
	Description    string
	Command        string
	Args           []string
	Env            map[string]string
	DocsURL        string
	InstallCommand string
	Source         string
	Models         []protocol.AgentModelDefinition
	// ForceJSONRPC selects ACP JSON-RPC whatever the arguments are, for the agents of plugins and those the user adds.
	ForceJSONRPC bool
	// Vendor names the agent whose own tool calls and notifications Kaji translates (see acpVendors); empty keeps the generic mapping. It is a name rather than functions because worker processes build the provider from this spec.
	Vendor string
	// AuthMethod is the ACP authentication method requested after the handshake, for an agent whose credentials come with its launch; empty leaves the agent to its own sign-in.
	AuthMethod string
}

// ACPProvider runs an Agent Client Protocol (JSON-RPC 2.0 over stdio) coding agent subprocess,
// falling back to line-streaming CLI mode when the provider is not configured for ACP/RPC.
type ACPProvider struct {
	spec          ACPProviderSpec
	conf          protocol.ProviderUserConf
	vendor        acpVendor
	defaultModels []protocol.AgentModelDefinition
	// awaitModels is set for an agent that answers session/new before it has read all its models and sends the rest in a config_option_update. It gets the options so far and how long they were waited for, and says whether to go on, or why the session cannot be used.
	awaitModels func(launch LaunchOverride, model string, opt *acpConfigOption, waited time.Duration) (ready bool, err error)
	// notReady reports an error of session/new that goes away by itself once the agent has started up.
	notReady func(error) bool
	// chooseModel names the model of a turn for which nobody chose one; "" leaves it to the agent.
	chooseModel func(launch LaunchOverride, opt *acpConfigOption) string

	cmdMu        sync.Mutex
	lastCommands []protocol.SlashCommand

	// left are the commands that go on after their turn. Kaji runs them itself, so they need no agent.
	left leftRunning
}

// CloseSession ends what the session left running.
func (p *ACPProvider) CloseSession(sessionID string) {
	if sessionID != "" {
		p.left.close(sessionID)
	}
}

// StopBackgroundWork ends one command that the session left running.
func (p *ACPProvider) StopBackgroundWork(ctx context.Context, sessionID, itemID string) error {
	return p.left.stop(ctx, sessionID, itemID)
}

func (p *ACPProvider) stopHelpers(force bool) {
	if force {
		p.left.close("")
	}
}

func NewACPProvider(spec ACPProviderSpec, conf protocol.ProviderUserConf) *ACPProvider {
	if spec.Source == "" {
		spec.Source = "builtin"
	}
	defaultModels := spec.Models
	if len(defaultModels) == 0 {
		defaultModels = []protocol.AgentModelDefinition{
			{Provider: spec.ID, ID: "default", Label: "Default", IsDefault: true, IsSelectable: true},
		}
	}
	return &ACPProvider{spec: spec, conf: conf, vendor: acpVendors[spec.Vendor], defaultModels: defaultModels}
}

func (p *ACPProvider) ID() string { return p.spec.ID }

func (p *ACPProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
	}
}

func (p *ACPProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	bin, ok := lookupBinary(p.conf.BinaryPath, p.spec.Command)
	status, version, problem := installed(ctx, bin, ok, expandHome(cmp.Or(p.spec.Env["PATH"], p.conf.Env["PATH"])))
	models := p.spec.Models
	if len(models) == 0 {
		models = p.defaultModels
	}
	return protocol.ProviderSnapshotEntry{
		Provider:       p.spec.ID,
		Label:          p.spec.Label,
		Description:    p.spec.Description,
		DocsURL:        p.spec.DocsURL,
		InstallCommand: p.spec.InstallCommand,
		Source:         p.spec.Source,
		Status:         status,
		Enabled:        true,
		BinaryPath:     bin,
		Version:        version,
		Error:          problem,
		FetchedAt:      nowISO(),
		DefaultModeID:  "default",
		Modes:          defaultModes(),
		Models:         models,
	}
}

// launch resolves the executable, arguments and environment for one run, applying a profile command (which replaces the spec command and args) and profile environment.
func (p *ACPProvider) launch(l LaunchOverride) (bin string, args []string, env []string, ok bool) {
	if len(l.Command) > 0 {
		bin, args, ok = l.resolve("", "")
	} else {
		bin, ok = lookupBinary(p.conf.BinaryPath, p.spec.Command)
		args = append([]string(nil), p.spec.Args...)
	}
	extra := make(map[string]string, len(p.spec.Env)+1)
	for k, v := range p.spec.Env {
		extra[k] = v
	}
	if p.spec.Vendor == "antigravity" && everyAPITool(l.Command) == "" {
		if dir := cmp.Or(accountDir("antigravity", l.Env), accountDir("antigravity", p.conf.Env)); dir != "" {
			expanded := expandHome(dir)
			if !hasArgFlag(args, "--gemini-dir") {
				args = append(args, "--gemini-dir", expanded)
			}
			if _, set := l.Env["AGY_CLI_FORCE_FILE_TOKEN_STORAGE"]; !set {
				extra["AGY_CLI_FORCE_FILE_TOKEN_STORAGE"] = "1"
			}
		}
	}
	env = withPathDirs(LaunchOverride{Env: l.Env, ShimDir: l.ShimDir, PathDirs: l.PathDirs}.environ(extra), binaryDirs(bin)...)
	return bin, args, env, ok
}

func hasArgFlag(args []string, flag string) bool {
	prefix := flag + "="
	for _, a := range args {
		if a == flag || strings.HasPrefix(a, prefix) {
			return true
		}
	}
	return false
}

// usesJSONRPC reports whether a run with these arguments speaks ACP. The command of a profile always does.
func (p *ACPProvider) usesJSONRPC(args []string, launch LaunchOverride) bool {
	return p.spec.ForceJSONRPC || len(launch.Command) > 0 || acpArgsUseJSONRPC(args)
}

func acpArgsUseJSONRPC(args []string) bool {
	for _, a := range args {
		low := strings.ToLower(a)
		if strings.Contains(low, "acp") || low == "rpc" || strings.Contains(low, "stdio") {
			return true
		}
	}
	return false
}

func (p *ACPProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	bin, args, env, ok := p.launch(req.Launch)
	if !ok {
		return TurnResult{}, fmt.Errorf("%s CLI (%s) not found on PATH", p.spec.Label, p.spec.Command)
	}
	if !strings.HasPrefix(req.Prompt, "/") {
		// A command of the agent has to stand first.
		req.Prompt = p.left.note(req.SessionID) + req.Prompt
	}
	if p.usesJSONRPC(args, req.Launch) {
		return p.runACPTurn(ctx, bin, args, env, req, sink)
	}
	return p.runStreamingCLITurn(ctx, bin, args, env, req, sink)
}

func (p *ACPProvider) runACPTurn(ctx context.Context, bin string, args, env []string, req TurnRequest, sink EventSink) (TurnResult, error) {
	cmd, end := harnessCommand(ctx, bin, args...)
	defer end()
	cmd.Dir = req.Cwd
	cmd.Env = env
	applyTurnEnv(cmd, req.Env)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return TurnResult{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, err
	}
	var stderrBuf lockedBuffer
	cmd.Stderr = &stderrBuf
	applyLaunch(cmd, req)
	if err := cmd.Start(); err != nil {
		return TurnResult{}, err
	}
	trackHarness(cmd, req.SessionID)
	defer untrackHarness(cmd)

	var (
		result    TurnResult
		lastText  strings.Builder
		seenTools = make(map[string]bool)
		stateMu   sync.Mutex
		state     acpSessionState
		usage     protocol.SessionUsage
		toolCalls = make(map[string]*ACPToolCall)
		mcpNames  = sortedKeys(req.McpServers)
		terminals = newACPTerminals(req.Cwd, env)
		// replaying is set while an earlier session is reopened: session/load streams the whole history again, which is not output of this turn.
		replaying atomic.Bool
	)
	defer terminals.closeAll()

	// Only trust capabilities from this process, never a different session's cached catalog.
	swarm := (p.spec.ID == "antigravity" || p.spec.Vendor == "antigravity") && strings.HasPrefix(req.Prompt, "/swarm ")
	var ready chan struct{}
	var onCommands func([]protocol.SlashCommand)
	if swarm {
		ready = make(chan struct{}, 1)
		onCommands = func(cmds []protocol.SlashCommand) {
			for _, cmd := range cmds {
				if cmd.Name == "/swarm" {
					select {
					case ready <- struct{}{}:
					default:
					}
					return
				}
			}
		}
	}
	// Notifications are handled in arrival order on the read goroutine; requests that wait on the user or on disk reply from their own goroutine.
	conn := stdiorpc.New(stdin, stdout, stdiorpc.Options{Name: "acp", Handle: func(r *stdiorpc.Request) {
		switch r.Method {
		case "session/update":
			p.handleACPSessionNotification(r.Params, sink, &lastText, seenTools, toolCalls, mcpNames, req.Pictures, &stateMu, &state, &usage, replaying.Load(), onCommands)
		case "session/request_permission":
			// The calls belong to this goroutine, so the request is read before it waits for the user.
			ask, options := p.acpPermissionRequest(r.Params, toolCalls, mcpNames)
			go p.handleACPPermission(ctx, r, ask, options, req, sink)
		case "fs/read_text_file":
			go p.handleACPReadTextFile(r, req.Cwd, req.ExtraDirs...)
		case "fs/write_text_file", "terminal/create":
			if req.ReadOnly {
				_ = r.Reply(nil, errReadOnlyTurn)
				return
			}
			if r.Method == "terminal/create" {
				go terminals.handle(r.Method, r.Params, r.Reply)
				return
			}
			go p.handleACPWriteTextFile(r, req.Cwd, req.ExtraDirs...)
		case "terminal/output", "terminal/wait_for_exit", "terminal/kill", "terminal/release":
			go terminals.handle(r.Method, r.Params, r.Reply)
		default:
			if r.Notif && p.vendor.notification != nil && p.vendor.notification(r.Method, r.Params, sink) {
				return
			}
			_ = r.Reply(nil, stdiorpc.MethodNotFound("method not supported: "+r.Method))
		}
	}})
	call := func(method string, params any) (json.RawMessage, error) {
		return conn.Call(ctx, method, params)
	}
	exitError := func(err error) error {
		return harnessExitError(ctx, p.spec.Label, err, cmd, conn.Drained(), &stderrBuf)
	}
	// stop ends the turn's process after a failed handshake: the read loop drains before Wait closes stdout. A child that outlives its launcher (npx, uvx) may hold the output open, so end bounds the wait.
	stop := func() {
		_ = conn.Close()
		_ = cmd.Process.Kill()
		end()
		<-conn.Drained()
		_ = cmd.Wait()
	}

	// 1. Initialize ACP handshake
	initRaw, err := call("initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": acpClientCapabilities(req.Options),
		"clientInfo":         map[string]any{"name": "kaji", "version": "0.1.0"},
	})
	if err != nil {
		// A launcher that gave up before the agent started (EveryAPI signed out) says why on stderr only.
		err = exitError(err)
		stop()
		return result, err
	}

	if p.spec.AuthMethod != "" {
		if _, err := call("authenticate", map[string]any{"methodId": p.spec.AuthMethod}); err != nil {
			err = exitError(err)
			stop()
			return result, err
		}
	}

	mcpList := buildACPMcpServers(req.McpServers)
	if v, set := optionBool(req.Options, "supportsMcpServers"); set && !v {
		mcpList = []any{}
	}

	inFolders := func(params map[string]any) map[string]any {
		if len(req.ExtraDirs) > 0 && acpTakesDirectories(initRaw) {
			params["additionalDirectories"] = req.ExtraDirs
		}
		return params
	}

	// 2. Open or resume ACP session
	providerSessionID := ""
	if req.Resume != nil && req.Resume.ProviderSessionID != "" {
		var refused error
		replaying.Store(true)
		for _, method := range acpResumeMethods(initRaw) {
			raw, err := call(method, inFolders(map[string]any{
				"sessionId":  req.Resume.ProviderSessionID,
				"cwd":        req.Cwd,
				"mcpServers": mcpList,
			}))
			if err != nil {
				if !acpUnknownMethod(err) {
					refused = err
				}
				continue
			}
			providerSessionID = req.Resume.ProviderSessionID
			stateMu.Lock()
			state = parseACPSessionState(p.spec.ID, raw)
			stateMu.Unlock()
			break
		}
		replaying.Store(false)
		if providerSessionID == "" {
			var err error = &SessionLostError{Message: p.spec.Label + " cannot reopen a conversation."}
			if refused != nil && acpCanReload(initRaw) {
				err = exitError(refused)
				if acpLostSession(refused) {
					err = &SessionLostError{Message: refused.Error()}
				}
			}
			stop()
			return result, err
		}
	}
	if providerSessionID == "" {
		raw, err := p.newSession(ctx, func() (json.RawMessage, error) {
			return call("session/new", inFolders(map[string]any{
				"cwd":        req.Cwd,
				"mcpServers": mcpList,
			}))
		})
		if err != nil {
			err = exitError(err)
			stop()
			return result, err
		}
		var newResp struct {
			SessionID string `json:"sessionId"`
		}
		_ = jsonv2.Unmarshal(raw, &newResp, jsonv2Compat)
		providerSessionID = newResp.SessionID
		stateMu.Lock()
		state = parseACPSessionState(p.spec.ID, raw)
		stateMu.Unlock()
	}
	if providerSessionID != "" {
		result.Persistence = &protocol.SessionPersistenceHandle{Provider: p.spec.ID, ProviderSessionID: providerSessionID}
		if !acpCanReload(initRaw) {
			result.Persistence.Metadata = map[string]any{neverReopensKey: true}
		}
	}

	// Apply mode, model and thinking level through the session's own modes, models and config options.
	if providerSessionID != "" {
		apply := func(step acpCall) {
			raw, err := call(step.method, step.params)
			if err != nil {
				if !step.bestEffort {
					sink.OnNotice("warning", fmt.Sprintf("%s: %s", p.spec.Label, err.Error()))
				}
				return
			}
			if step.method == "session/set_config_option" {
				stateMu.Lock()
				state.applyConfigOptions(raw)
				stateMu.Unlock()
			}
		}
		snapshot, err := p.settledModels(ctx, req.Launch, req.Model, conn.Drained(), func() acpSessionState {
			stateMu.Lock()
			defer stateMu.Unlock()
			return state
		})
		if err != nil {
			stop()
			return result, err
		}
		selection := req
		if opt := snapshot.selectOption("model"); opt != nil && p.chooseModel != nil {
			switch {
			case req.Model == "" || req.Model == "default":
				selection.Model = p.chooseModel(req.Launch, opt)
			case !opt.hasValue(req.Model):
				sink.OnNotice("warning", fmt.Sprintf("%s does not offer the model %s and uses %s", p.spec.Label, req.Model, opt.CurrentValue))
			}
		}
		for _, step := range acpSelectionCalls(&snapshot, providerSessionID, selection) {
			apply(step)
		}
		// Each model has levels of its own and starts with one of them, so the level comes after the model.
		stateMu.Lock()
		step, refused := acpThinkingCall(&state, p.spec.Label, providerSessionID, req.ThinkingOption)
		stateMu.Unlock()
		if step != nil {
			apply(*step)
		}
		tellRefusals(sink, req.Resume, result.Persistence, refused)
	}

	// 3. Send prompt turn with system prompt & attachments
	if swarm {
		select {
		case <-ready:
		case <-ctx.Done():
			stop()
			return result, ctx.Err()
		case <-time.After(8 * time.Second):
			stop()
			return result, errors.New("Antigravity did not advertise /swarm. Check agy version and account access")
		}
	}
	promptReq := req
	if swarm && req.SystemPrompt != "" {
		// AGY parses slash commands at the start of the first text block.
		promptReq.Prompt = "/swarm " + acpSystemInstructions(req.SystemPrompt) + "\n" + strings.TrimPrefix(req.Prompt, "/swarm ")
		promptReq.SystemPrompt = ""
	}
	promptBlocks := buildACPPromptBlocks(promptReq)
	promptParams := map[string]any{
		"sessionId": providerSessionID,
		"prompt":    promptBlocks,
	}
	if err := ctx.Err(); err != nil {
		stop()
		return result, err
	}
	// A stopped turn is canceled over the protocol: the agent ends what it runs and then answers the prompt, or it is killed.
	stopCancel := context.AfterFunc(ctx, func() {
		_ = conn.Notify("session/cancel", map[string]any{"sessionId": providerSessionID})
	})
	promptRaw, promptErr := conn.Call(context.WithoutCancel(ctx), "session/prompt", promptParams)
	stopCancel()
	if promptErr == nil {
		if u := parseACPPromptUsage(promptRaw); u != nil {
			stateMu.Lock()
			usage.InputTokens, usage.OutputTokens, usage.CachedInputTokens = u.InputTokens, u.OutputTokens, u.CachedInputTokens
			merged := usage
			stateMu.Unlock()
			result.Usage = &merged
			sink.OnUsage(merged)
		}
	}
	if ctx.Err() != nil {
		promptErr = ctx.Err()
	} else if promptErr == nil {
		promptErr = acpStopError(p.spec.Label, promptRaw)
	}
	if promptErr == nil && req.Background != nil && !req.TextOnly {
		terminals.leave(&p.left, req.SessionID, req.Background)
	}
	promptErr = exitError(promptErr)
	_ = conn.Close()
	// The turn is over: an agent or a command it left behind that keeps the output open must not hold it up.
	lingered := time.AfterFunc(harnessExitGrace, end)
	<-conn.Drained()
	result.LastText = lastText.String()
	waitErr := waitHarness(cmd)
	if promptErr != nil {
		return result, promptErr
	}
	if lingered.Stop() && waitErr != nil && ctx.Err() == nil {
		if msg := strings.TrimSpace(stderrBuf.String()); msg != "" {
			return result, errors.New(msg)
		}
		return result, waitErr
	}
	return result, nil
}

// writeBuilderString2x appends s to b using 2x capacity growth instead of Go's 1.25x slice growth curve,
// cutting reallocations and copied bytes by ~2x for long streaming replies.
func writeBuilderString2x(b *strings.Builder, s string) {
	if b.Cap()-b.Len() < len(s) {
		if b.Cap() == 0 {
			b.Grow(max(len(s), 512))
		} else {
			b.Grow(len(s))
		}
	}
	b.WriteString(s)
}

type acpContentText struct {
	Text string
}

func (c *acpContentText) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || b[0] != '{' {
		return nil
	}
	var obj struct {
		Text string `json:"text"`
	}
	if err := jsonv2.Unmarshal(b, &obj, jsonv2Compat); err != nil {
		return err
	}
	c.Text = obj.Text
	return nil
}

type acpNotificationUpdate struct {
	SessionUpdate string          `json:"sessionUpdate"`
	Content       json.RawMessage `json:"content"`
	CurrentModeID string          `json:"currentModeId"`
	Title         *string         `json:"title"`
	Used          float64         `json:"used"`
	Size          float64         `json:"size"`
	ToolCallID    string          `json:"toolCallId"`
	Name          string          `json:"name"`
	Kind          string          `json:"kind"`
	Status        string          `json:"status"`
	RawInput      json.RawMessage `json:"rawInput"`
	RawOutput     json.RawMessage `json:"rawOutput"`
	Locations     []struct {
		Path string `json:"path"`
	} `json:"locations"`
	Entries []struct {
		Content string `json:"content"`
		Status  string `json:"status"`
	} `json:"entries"`
}

// decodeACPJSONValue decodes raw JSON into Go values using go-json-experiment/json.
func decodeACPJSONValue(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if jsonv2.Unmarshal(raw, &v, jsonv2Compat) != nil {
		return nil
	}
	return v
}

var (
	acpUsageUpdBytes  = []byte(`"usage_update"`)
	acpAvailCmdsBytes = []byte(`"available_commands_update"`)
	acpCurModeBytes   = []byte(`"current_mode_update"`)
	acpConfigOptBytes = []byte(`"config_option_update"`)
	acpSessInfoBytes  = []byte(`"session_info_update"`)
)

// handleACPSessionNotification parses a session/update notification via gjson for
// high-frequency streaming frames and go-json-experiment/json for structured updates.
func (p *ACPProvider) handleACPSessionNotification(
	raw json.RawMessage,
	sink EventSink,
	lastText *strings.Builder,
	seenTools map[string]bool,
	toolCalls map[string]*ACPToolCall,
	mcpNames []string,
	pictures PictureStore,
	stateMu *sync.Mutex,
	st *acpSessionState,
	usage *protocol.SessionUsage,
	replaying bool,
	onCommands func([]protocol.SlashCommand),
) {
	if replaying &&
		!bytes.Contains(raw, acpUsageUpdBytes) &&
		!bytes.Contains(raw, acpAvailCmdsBytes) &&
		!bytes.Contains(raw, acpCurModeBytes) &&
		!bytes.Contains(raw, acpConfigOptBytes) &&
		!bytes.Contains(raw, acpSessInfoBytes) &&
		!bytes.Contains(raw, unicodeEscapeBytes) {
		return
	}
	upd := gjson.GetBytes(raw, "update")
	if !upd.IsObject() || len(upd.Raw) < 2 || upd.Raw[len(upd.Raw)-1] != '}' {
		return
	}
	var (
		sessionUpdate string
		contentRes    gjson.Result
		usedVal       float64
		sizeVal       float64
	)
	upd.ForEach(func(k, v gjson.Result) bool {
		switch k.Str {
		case "sessionUpdate":
			sessionUpdate = v.Str
		case "content":
			contentRes = v
			if sessionUpdate == "agent_message_chunk" || sessionUpdate == "agent_thought_chunk" {
				return false
			}
		case "used":
			if v.Type == gjson.Number {
				usedVal = v.Num
			}
		case "size":
			if v.Type == gjson.Number {
				sizeVal = v.Num
			}
		}
		return true
	})

	switch sessionUpdate {
	case "agent_message_chunk":
		if replaying || !contentRes.IsObject() {
			return
		}
		if t := contentRes.Get("text"); t.Type == gjson.String && t.Str != "" {
			txt := detachSmallString(t.Str, len(upd.Raw))
			sink.OnAssistantDelta(txt)
			writeBuilderString2x(lastText, txt)
		}
		return
	case "agent_thought_chunk":
		if replaying || !contentRes.IsObject() {
			return
		}
		if t := contentRes.Get("text"); t.Type == gjson.String && t.Str != "" {
			sink.OnReasoningDelta(detachSmallString(t.Str, len(upd.Raw)))
		}
		return
	case "usage_update":
		if sizeVal <= 0 || usedVal < 0 {
			return
		}
		stateMu.Lock()
		usage.ContextWindowMaxTokens = int(sizeVal)
		usage.ContextWindowUsed = int(usedVal)
		snapshot := *usage
		stateMu.Unlock()
		sink.OnUsage(snapshot)
		return
	case "tool_call", "tool_call_update":
		if replaying {
			return
		}
		var u acpNotificationUpdate
		if jsonv2.Unmarshal([]byte(upd.Raw), &u, jsonv2Compat) != nil {
			return
		}
		p.handleACPTypedToolCall(&u, sink, seenTools, toolCalls, mcpNames, pictures)
		return
	case "plan":
		if replaying {
			return
		}
		var u acpNotificationUpdate
		if jsonv2.Unmarshal([]byte(upd.Raw), &u, jsonv2Compat) != nil || len(u.Entries) == 0 {
			return
		}
		todos := make([]protocol.TodoItem, 0, len(u.Entries))
		for idx, entry := range u.Entries {
			status := entry.Status
			if status == "" {
				status = "pending"
			}
			todos = append(todos, protocol.TodoItem{
				ID:      "acp-plan-" + strconv.Itoa(idx),
				Content: entry.Content,
				Status:  status,
			})
		}
		if len(todos) > 0 {
			sink.OnTodos(todos)
		}
	case "available_commands_update":
		cmds := parseACPCommands(raw)
		if onCommands != nil {
			onCommands(cmds)
		}
		p.SetCommands(cmds)
		if s, ok := sink.(CommandsSink); ok {
			s.OnCommands(cmds)
		}
	case "current_mode_update":
		modeID := upd.Get("currentModeId").Str
		if modeID == "" {
			return
		}
		ownedMode := strings.Clone(modeID)
		stateMu.Lock()
		st.CurrentModeID = ownedMode
		stateMu.Unlock()
		reportSessionInfo(sink, SessionInfo{ModeID: ownedMode})
	case "config_option_update":
		if len(upd.Raw) > 0 {
			stateMu.Lock()
			st.applyConfigOptions(json.RawMessage(upd.Raw))
			stateMu.Unlock()
		}
	case "session_info_update":
		if title := upd.Get("title"); title.Type == gjson.String {
			if trimmed := strings.TrimSpace(title.Str); trimmed != "" {
				reportSessionInfo(sink, SessionInfo{Title: strings.Clone(trimmed)})
			}
		}
	}
}

func (p *ACPProvider) handleACPTypedToolCall(
	u *acpNotificationUpdate,
	sink EventSink,
	seenTools map[string]bool,
	toolCalls map[string]*ACPToolCall,
	mcpNames []string,
	pictures PictureStore,
) {
	var rawInputMap map[string]any
	var rawInputVal any
	hasRawInput := len(u.RawInput) > 0
	if hasRawInput {
		rawInputVal = decodeACPJSONValue(u.RawInput)
		rawInputMap, _ = rawInputVal.(map[string]any)
	}
	var rawOutputVal any
	hasRawOutput := len(u.RawOutput) > 0
	if hasRawOutput {
		rawOutputVal = decodeACPJSONValue(u.RawOutput)
	}
	title := ""
	if u.Title != nil {
		title = *u.Title
	}
	p.dispatchACPToolCall(u, title, rawInputMap, rawInputVal, rawOutputVal, hasRawInput, hasRawOutput, sink, seenTools, toolCalls, mcpNames, pictures)
}

func (p *ACPProvider) dispatchACPToolCall(
	u *acpNotificationUpdate,
	title string,
	rawInputMap map[string]any,
	rawInputVal any,
	rawOutputVal any,
	hasRawInput bool,
	hasRawOutput bool,
	sink EventSink,
	seenTools map[string]bool,
	toolCalls map[string]*ACPToolCall,
	mcpNames []string,
	pictures PictureStore,
) {
	callID := u.ToolCallID
	if callID == "" {
		callID = acpCallID(title)
	}

	// An update only names what changed, so the row is made from everything known about the call.
	prev := toolCalls[callID]
	var call ACPToolCall
	if prev != nil {
		call = *prev
	}
	call.merge(u, title, rawInputVal, hasRawInput, rawOutputVal, hasRawOutput)
	call.MCPServers = mcpNames
	name := title
	var detail *protocol.ToolCallDetail
	if p.vendor.toolCall != nil {
		if n, d := p.vendor.toolCall(call, prev); d != nil {
			detail = d
			if n != "" {
				name = n
			}
		}
	}
	if detail == nil {
		detail = acpToolDetail(call)
	}
	if u.Status == "completed" || u.Status == "failed" {
		detail.Pictures = pictures.keep(call.Content)
	}
	if prev != nil {
		*prev = call
	} else {
		toolCalls[callID] = &call
	}
	if !seenTools[callID] {
		seenTools[callID] = true
		sink.OnToolCallStart(callID, name, detail)
	}
	switch u.Status {
	case "completed":
		sink.OnToolCallUpdate(callID, protocol.ToolCallCompleted, detail)
	case "failed":
		sink.OnToolCallUpdate(callID, protocol.ToolCallFailed, detail)
	}
}

// acpCallID stands for the ID an agent left out. Clients see it, so it does not repeat the title, which can be a command with a secret in it.
func acpCallID(title string) string {
	if title == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(title))
	return "call-" + hex.EncodeToString(sum[:8])
}

// acpResumeMethods lists the calls that reopen a session, in order: session/resume when the agent advertises it, since it does not replay the history, then session/load.
func acpResumeMethods(initResult json.RawMessage) []string {
	var init struct {
		AgentCapabilities struct {
			SessionCapabilities struct {
				Resume json.RawMessage `json:"resume"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	_ = jsonv2.Unmarshal(initResult, &init, jsonv2Compat)
	if r := string(init.AgentCapabilities.SessionCapabilities.Resume); r != "" && r != "null" && r != "false" {
		return []string{"session/resume", "session/load"}
	}
	return []string{"session/load"}
}

func (p *ACPProvider) handleACPReadTextFile(r *stdiorpc.Request, cwd string, extra ...string) {
	var params struct {
		Path  string `json:"path"`
		Line  int    `json:"line,omitempty"`
		Limit int    `json:"limit,omitempty"`
	}
	_ = jsonv2.Unmarshal(r.Params, &params, jsonv2Compat)
	folder, name, err := openACPFile(cwd, params.Path, extra...)
	if err != nil {
		_ = r.Reply(nil, stdiorpc.InvalidParams(err.Error()))
		return
	}
	defer folder.Close()
	data, err := folder.ReadFile(name)
	if err != nil {
		_ = r.Reply(nil, err)
		return
	}
	content := string(data)
	if params.Line > 1 || params.Limit > 0 {
		lines := strings.Split(content, "\n")
		start := 0
		if params.Line > 1 {
			start = params.Line - 1
		}
		if start > len(lines) {
			start = len(lines)
		}
		end := len(lines)
		if params.Limit > 0 && start+params.Limit < end {
			end = start + params.Limit
		}
		content = strings.Join(lines[start:end], "\n")
	}
	_ = r.Reply(map[string]any{"content": content}, nil)
}

func (p *ACPProvider) handleACPWriteTextFile(r *stdiorpc.Request, cwd string, extra ...string) {
	var params struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	_ = jsonv2.Unmarshal(r.Params, &params, jsonv2Compat)
	folder, name, err := openACPFile(cwd, params.Path, extra...)
	if err != nil {
		_ = r.Reply(nil, stdiorpc.InvalidParams(err.Error()))
		return
	}
	defer folder.Close()
	if err := folder.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		_ = r.Reply(nil, err)
		return
	}
	if err := folder.WriteFile(name, []byte(params.Content), 0o644); err != nil {
		_ = r.Reply(nil, err)
		return
	}
	_ = r.Reply(map[string]any{}, nil)
}

func buildACPMcpServers(servers map[string]protocol.McpServerConfig) []any {
	if len(servers) == 0 {
		return []any{}
	}
	out := make([]any, 0, len(servers))
	for name, cfg := range servers {
		if cfg.URL != "" {
			typ := cfg.Type
			if typ == "" {
				typ = "http"
			}
			// Agents that check the types refuse the session when one of these lists is null.
			headers := []map[string]string{}
			for k, v := range cfg.Headers {
				headers = append(headers, map[string]string{"name": k, "value": v})
			}
			out = append(out, map[string]any{
				"type":    typ,
				"name":    name,
				"url":     cfg.URL,
				"headers": headers,
			})
		} else if cfg.Command != "" {
			envList := []map[string]string{}
			for k, v := range cfg.Env {
				envList = append(envList, map[string]string{"name": k, "value": v})
			}
			out = append(out, map[string]any{
				"name":    name,
				"command": cfg.Command,
				"args":    append([]string{}, cfg.Args...),
				"env":     envList,
			})
		}
	}
	return out
}

// acpStopError is why an answered prompt was not finished, nil when it was. "cancelled" is no failure: the turn was stopped, or the agent ended it after a refused permission.
func acpStopError(label string, result json.RawMessage) error {
	var res struct {
		StopReason string `json:"stopReason"`
	}
	_ = jsonv2.Unmarshal(result, &res, jsonv2Compat)
	switch res.StopReason {
	case "refusal":
		return fmt.Errorf("%s refused to go on with this request", label)
	case "max_tokens":
		return fmt.Errorf("%s stopped before it was done: the reply reached the most output tokens the model allows", label)
	case "max_turn_requests":
		return fmt.Errorf("%s stopped before it was done: the turn reached the most model requests the agent allows", label)
	}
	return nil
}

func acpSystemInstructions(text string) string {
	return "<system-instructions>\n" + text + "\n</system-instructions>"
}

func buildACPPromptBlocks(req TurnRequest) []map[string]any {
	var blocks []map[string]any
	if req.SystemPrompt != "" {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": acpSystemInstructions(req.SystemPrompt),
		})
	}
	// Models refuse an empty text block, so attachments sent alone go without one.
	if req.Prompt != "" || len(req.Attachments) == 0 {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": req.Prompt,
		})
	}
	for _, a := range req.Attachments {
		if a.Type == protocol.AttachmentPRContext {
			// PR comments, threads and checks carry their text inline; their Path is a dedupe key, not a file to link.
			if text := strings.TrimSpace(a.Data); text != "" {
				blocks = append(blocks, map[string]any{
					"type": "text",
					"text": fmt.Sprintf("<context name=%q>\n%s\n</context>", a.Name, text),
				})
			}
			continue
		}
		if protocol.IsForgeAttachment(a) {
			blocks = append(blocks, map[string]any{"type": "text", "text": protocol.RenderForgeAttachment(a)})
			continue
		}
		if protocol.IsContextAttachment(a) {
			blocks = append(blocks, map[string]any{"type": "text", "text": protocol.RenderContextAttachment(a)})
			continue
		}
		if parts, ok := openPictures(req.Cwd, a); ok {
			if note := withPartsNote("", a, len(parts)); note != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": note})
			}
			for _, pic := range parts {
				blocks = append(blocks, map[string]any{"type": "image", "mimeType": pic.MimeType, "data": pic.base64()})
			}
			continue
		}
		if a.Path != "" {
			blocks = append(blocks, map[string]any{
				"type":     "resource_link",
				"name":     a.Name,
				"uri":      fileURI(attachedFile(req.Cwd, a.Path)),
				"mimeType": a.MimeType,
			})
		}
	}
	return blocks
}

// errReadOnlyTurn refuses what an agent asks Kaji to change during a turn held to reading.
var errReadOnlyTurn = errors.New("this side chat only reads: files cannot be written and commands cannot be run")

const (
	// acpShellTool names every shell request of an ACP agent, which has one shell.
	acpShellTool = "Shell"
	// acpReadTool names every request to read a file.
	acpReadTool = "Read"
)

// acpPermissionRequest reads a permission request. The title of a call is free text, and for a shell call mostly the command itself, so a shell request gets the name of the tool and the command apart from it: "always allow" remembers the name, and one made of the command would never cover the next command. A request to read one file gets the name of the tool and the path. A tool of an MCP server gets its full name where the agent tells it, and every other request keeps its title. known are the calls the turn has reported, which fill in what the request leaves out.
func (p *ACPProvider) acpPermissionRequest(raw json.RawMessage, known map[string]*ACPToolCall, mcpNames []string) (protocol.SessionPermissionRequest, []acpPermissionOption) {
	var params struct {
		ToolCall map[string]any        `json:"toolCall"`
		Options  []acpPermissionOption `json:"options"`
	}
	_ = jsonv2.Unmarshal(raw, &params, jsonv2Compat)
	id, _ := params.ToolCall["toolCallId"].(string)
	prev := known[id]
	call := mergeACPToolCall(params.ToolCall, prev)
	call.MCPServers = mcpNames
	req := protocol.SessionPermissionRequest{ToolName: call.Title, Description: call.Title, Input: inputMap(call.Input)}
	switch call.Kind {
	case "edit", "delete", "move":
		req.ToolKind = "edit"
	}
	if cmd := p.acpShellCommand(call, prev); cmd != "" {
		req.ToolName, req.Command = acpShellTool, cmd
	} else if path := p.acpReadPath(call, prev); path != "" {
		req.ToolName, req.FilePath = acpReadTool, path
	}
	if p.vendor.mcpCall != nil {
		// Named as Claude Code names it, by which Kaji knows its own tools. A server that the turn did not configure is none of Kaji's.
		if server, tool, args := p.vendor.mcpCall(call); tool != "" && slices.Contains(mcpNames, server) {
			req.ToolName, req.Input = "mcp__"+server+"__"+tool, args
		}
	}
	allowed, _ := chooseACPPermissionOption(params.Options, protocol.PermissionAllowOnce)
	// Only a command in the agent's shell is known here. The inputs of other calls differ from agent to agent, and some hold less than the call does.
	req.Whole = req.ToolName == acpShellTool && wholeCall(acpShellTool, req.Input) && len(acpEditParts(call.Content)) == 0 &&
		slices.ContainsFunc(params.Options, func(o acpPermissionOption) bool {
			return o.OptionID == allowed && (o.Kind == "allow_once" || o.OptionID == "allow_once")
		}) && slices.ContainsFunc(slices.Collect(maps.Values(req.Input)), func(v any) bool {
		said, ok := v.(string)
		return ok && strings.TrimSpace(said) == req.Command
	})
	return req, params.Options
}

// acpShellCommand is the command of a call that runs one in the agent's shell, "" for any other call. A tool of an MCP server may take a command too, but what it does with it is up to the server.
func (p *ACPProvider) acpShellCommand(call ACPToolCall, prev *ACPToolCall) string {
	if call.Kind != "execute" || acpCallsMCP(call) {
		return ""
	}
	var detail *protocol.ToolCallDetail
	if p.vendor.toolCall != nil {
		_, detail = p.vendor.toolCall(call, prev)
	}
	if detail == nil {
		detail = acpToolDetail(call)
	}
	if detail.Type != protocol.ToolDetailShell {
		return ""
	}
	return strings.TrimSpace(detail.Command)
}

// acpReadPath is the file of a call that only reads that file, "" for any other call. The protocol also calls it a read when a tool of a server fetches data, so the file has to be in the call's locations or be told by the vendor. A call with several files keeps its title, as a request has room for one and the others would go unseen.
func (p *ACPProvider) acpReadPath(call ACPToolCall, prev *ACPToolCall) string {
	if call.Kind != "read" || acpCallsMCP(call) || len(call.Locations) > 1 || len(acpEditParts(call.Content)) > 0 {
		return ""
	}
	if p.vendor.toolCall != nil {
		if _, detail := p.vendor.toolCall(call, prev); detail != nil {
			if detail.Type != protocol.ToolDetailRead {
				return ""
			}
			return detail.FilePath
		}
	}
	if len(call.Locations) == 0 {
		return ""
	}
	return call.Locations[0]
}

// acpCallsMCP reports a call to a tool of an MCP server by the names that agents give those.
func acpCallsMCP(call ACPToolCall) bool {
	return strings.HasPrefix(call.Name, "mcp_") || strings.HasPrefix(call.Title, "mcp_")
}

func (p *ACPProvider) handleACPPermission(ctx context.Context, r *stdiorpc.Request, ask protocol.SessionPermissionRequest, options []acpPermissionOption, req TurnRequest, sink EventSink) {
	fullAccess := IsFullAccessMode(req.heldMode())
	decision := protocol.PermissionAllowOnce
	// Not every agent has a mode of its own that skips approvals, so full access is also kept here.
	if req.AskPermission != nil && !fullAccess {
		d, err := req.AskPermission(ctx, ask)
		if err == nil {
			decision = d
		} else {
			decision = protocol.PermissionDeny
		}
	} else if res := req.runToolHooks(ctx, sink, protocol.ToolHookBefore, toolhooks.Call{Provider: p.ID(), Tool: ask.ToolName, Input: ask.Input, Command: ask.Command, Path: ask.FilePath, Kind: toolaction.Kind(ask.ToolKind)}); res.Blocked {
		// With full access nobody is asked, so the caller cannot run the commands.
		decision = protocol.PermissionDeny
		sink.OnNotice("info", ToolRefusal(res))
	}
	outcome := map[string]any{"outcome": "cancelled"}
	id, ok := chooseACPPermissionOption(options, decision)
	if !ok && fullAccess && decision != protocol.PermissionDeny {
		// Prefer allow_once/session grants above; only fall back to allow_always when the agent offers nothing narrower so full-access never cancels a tool or MCP call.
		id, ok = chooseACPPermissionOption(options, protocol.PermissionAllowAlways)
	}
	if ok {
		outcome = map[string]any{"outcome": "selected", "optionId": id}
	} else if decision != protocol.PermissionDeny {
		sink.OnNotice("warning", "The agent offered no option that grants only what was allowed, so the request was cancelled")
	}
	_ = r.Reply(map[string]any{"outcome": outcome}, nil)
}

// acpPermissionOption is one answer an agent offers for a permission request.
type acpPermissionOption struct {
	OptionID string `json:"optionId"`
	Kind     string `json:"kind"`
}

// acpSessionAllowOptions are the ids of grants that end with the agent's session. ACP has no kind for them, so agents send them as allow_always, next to grants they save for good.
var acpSessionAllowOptions = map[string]bool{"allow_for_session": true, "allow_session": true, "allow_permissions_session": true}

// chooseACPPermissionOption picks the agent's option for a decision; ok is false when none of them fits. Agents save an allow_always for the project or the user, and several list it first, so both approvals take the single grant: Kaji itself remembers "always" for the session. A grant for the agent's session comes next, and allow_always is left to the user who chose "always" and to agents that offer nothing narrower. A denial never becomes a saved rejection.
// CodeBuddy Code sends the bare kinds "allow" and "reject", which stand for this one request.
func chooseACPPermissionOption(options []acpPermissionOption, d protocol.PermissionDecision) (id string, ok bool) {
	find := func(match func(acpPermissionOption) bool) bool {
		for _, o := range options {
			if o.OptionID != "" && match(o) {
				id, ok = o.OptionID, true
				return true
			}
		}
		return false
	}
	if d != protocol.PermissionAllowOnce && d != protocol.PermissionAllowAlways {
		find(func(o acpPermissionOption) bool { return o.Kind == "reject_once" || o.Kind == "reject" })
		return id, ok
	}
	if find(func(o acpPermissionOption) bool {
		return (o.Kind == "allow_once" || o.Kind == "allow") && !acpSessionAllowOptions[o.OptionID]
	}) {
		return id, ok
	}
	if find(func(o acpPermissionOption) bool {
		return (o.Kind == "allow_always" || o.Kind == "allow") && acpSessionAllowOptions[o.OptionID]
	}) {
		return id, ok
	}
	if d == protocol.PermissionAllowAlways {
		find(func(o acpPermissionOption) bool { return o.Kind == "allow_always" })
	}
	return id, ok
}

func (p *ACPProvider) runStreamingCLITurn(ctx context.Context, bin string, args, env []string, req TurnRequest, sink EventSink) (TurnResult, error) {
	args = append(append([]string(nil), args...), appendAttachmentsToPrompt(req.Prompt, req.Attachments))

	cmd := oneShotCommand(ctx, bin, args...)
	cmd.Dir = req.Cwd
	cmd.Env = env
	applyTurnEnv(cmd, req.Env)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, err
	}
	var stderrBuf lockedBuffer
	cmd.Stderr = &stderrBuf
	applyLaunch(cmd, req)
	if err := cmd.Start(); err != nil {
		return TurnResult{}, err
	}
	trackHarness(cmd, req.SessionID)
	defer untrackHarness(cmd)

	var result TurnResult
	var lastText strings.Builder
	lines := stdiorpc.NewLineReader(stdout)
	for raw := range lines.Lines() {
		if gjson.ValidBytes(raw) {
			root := gjson.ParseBytes(raw)
			if root.IsObject() {
				if t := root.Get("text"); t.Type == gjson.String && t.Str != "" {
					txt := strings.Clone(t.Str)
					sink.OnAssistantDelta(txt)
					lastText.WriteString(txt)
					continue
				}
				if d := root.Get("delta"); d.Type == gjson.String && d.Str != "" {
					txt := strings.Clone(d.Str)
					sink.OnAssistantDelta(txt)
					lastText.WriteString(txt)
					continue
				}
			}
		}
		line := string(raw)
		if strings.TrimSpace(line) != "" {
			sink.OnAssistantDelta(line + "\n")
			lastText.WriteString(line)
			lastText.WriteByte('\n')
		}
	}
	result.LastText = lastText.String()
	if readErr := lines.Err(); readErr != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return result, fmt.Errorf("reading %s output: %w", p.spec.Label, readErr)
	}
	if err := waitHarness(cmd); err != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return result, errors.New(msg)
	}
	return result, nil
}

func (p *ACPProvider) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
