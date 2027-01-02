//go:build !js

package providers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// acpConfigChoice is one value of an ACP select config option.
type acpConfigChoice struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// acpConfigOption is an ACP session config option (category "model", "mode", "thought_level", ...). Options may be flat or grouped; grouped entries are flattened on parse.
type acpConfigOption struct {
	ID           string
	Name         string
	Category     string
	Type         string
	CurrentValue string
	Options      []acpConfigChoice
}

func (o *acpConfigOption) UnmarshalJSON(b []byte) error {
	var raw struct {
		ID           string            `json:"id"`
		Name         string            `json:"name"`
		Category     string            `json:"category"`
		Type         string            `json:"type"`
		CurrentValue any               `json:"currentValue"`
		Options      []json.RawMessage `json:"options"`
	}
	if err := jsonv2.Unmarshal(b, &raw, jsonv2Compat); err != nil {
		return err
	}
	o.ID, o.Name, o.Category, o.Type = raw.ID, raw.Name, raw.Category, raw.Type
	if s, ok := raw.CurrentValue.(string); ok {
		o.CurrentValue = s
	}
	o.Options = nil
	for _, rawOpt := range raw.Options {
		var group struct {
			Options []acpConfigChoice `json:"options"`
		}
		if jsonv2.Unmarshal(rawOpt, &group, jsonv2Compat) == nil && len(group.Options) > 0 {
			o.Options = append(o.Options, group.Options...)
			continue
		}
		var choice acpConfigChoice
		if jsonv2.Unmarshal(rawOpt, &choice, jsonv2Compat) == nil && choice.Value != "" {
			o.Options = append(o.Options, choice)
		}
	}
	return nil
}

// acpSessionState is what an ACP agent reports about a session in session/new, session/load and later updates.
type acpSessionState struct {
	Modes          []protocol.SessionMode
	CurrentModeID  string
	Models         []protocol.AgentModelDefinition
	CurrentModelID string
	ConfigOptions  []acpConfigOption
	// ModelsFromSession is true when Models came from the session's model list (selected with session/set_model) rather than a model config option.
	ModelsFromSession bool
}

func parseACPSessionState(providerID string, raw json.RawMessage) acpSessionState {
	var resp struct {
		Modes *struct {
			CurrentModeID  string `json:"currentModeId"`
			AvailableModes []struct {
				ID          string `json:"id"`
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"availableModes"`
		} `json:"modes"`
		Models *struct {
			CurrentModelID  string `json:"currentModelId"`
			AvailableModels []struct {
				ModelID     string         `json:"modelId"`
				Name        string         `json:"name"`
				Description string         `json:"description"`
				Meta        map[string]any `json:"_meta"`
			} `json:"availableModels"`
		} `json:"models"`
		ConfigOptions []acpConfigOption `json:"configOptions"`
	}
	var st acpSessionState
	if jsonv2.Unmarshal(raw, &resp, jsonv2Compat) != nil {
		return st
	}
	st.ConfigOptions = resp.ConfigOptions
	if resp.Modes != nil && len(resp.Modes.AvailableModes) > 0 {
		st.CurrentModeID = resp.Modes.CurrentModeID
		for _, m := range resp.Modes.AvailableModes {
			st.Modes = append(st.Modes, protocol.SessionMode{ID: m.ID, Label: m.Name, Description: m.Description})
		}
	} else if opt := st.selectOption("mode"); opt != nil {
		st.CurrentModeID = opt.CurrentValue
		for _, c := range opt.Options {
			st.Modes = append(st.Modes, protocol.SessionMode{ID: c.Value, Label: c.Name, Description: c.Description})
		}
	}
	thinking, thinkingDefault := st.sessionThinking()
	if resp.Models != nil && len(resp.Models.AvailableModels) > 0 {
		st.CurrentModelID = resp.Models.CurrentModelID
		st.ModelsFromSession = true
		for _, m := range resp.Models.AvailableModels {
			label := m.Name
			if label == "" {
				label = m.ModelID
			}
			md := protocol.AgentModelDefinition{Provider: providerID, ID: m.ModelID, Label: label, Description: m.Description, IsSelectable: true, IsDefault: m.ModelID == resp.Models.CurrentModelID}
			md.ThinkingOptions, md.DefaultThinkingOptionID = acpModelThinking(m.Meta, md.IsDefault, thinking, thinkingDefault)
			st.Models = append(st.Models, md)
		}
	} else if opt := st.selectOption("model"); opt != nil {
		st.CurrentModelID = opt.CurrentValue
		for _, c := range opt.Options {
			md := protocol.AgentModelDefinition{Provider: providerID, ID: c.Value, Label: c.Name, Description: c.Description, IsSelectable: true, IsDefault: c.Value == opt.CurrentValue}
			md.ThinkingOptions, md.DefaultThinkingOptionID = thinking, thinkingDefault
			st.Models = append(st.Models, md)
		}
	}
	return st
}

func (st *acpSessionState) selectOption(category string) *acpConfigOption {
	for i := range st.ConfigOptions {
		o := &st.ConfigOptions[i]
		if (o.Type == "" || o.Type == "select") && o.Category == category {
			return o
		}
	}
	return nil
}

func (st *acpSessionState) sessionThinking() ([]protocol.AgentSelectOption, string) {
	opt := st.selectOption("thought_level")
	if opt == nil || len(opt.Options) == 0 {
		return nil, ""
	}
	out := make([]protocol.AgentSelectOption, 0, len(opt.Options))
	for _, c := range opt.Options {
		out = append(out, protocol.AgentSelectOption{ID: c.Value, Label: c.Name, Description: c.Description, IsDefault: c.Value == opt.CurrentValue})
	}
	return out, opt.CurrentValue
}

// acpModelThinking reads per-model reasoning levels from a model's `_meta` (supportsReasoningEffort / reasoningEfforts), falling back to the session's thought_level options.
func acpModelThinking(meta map[string]any, isDefault bool, session []protocol.AgentSelectOption, sessionDefault string) ([]protocol.AgentSelectOption, string) {
	if meta == nil {
		return session, sessionDefault
	}
	if supports, ok := meta["supportsReasoningEffort"].(bool); ok && !supports {
		return nil, ""
	}
	efforts, ok := meta["reasoningEfforts"].([]any)
	if !ok {
		return session, sessionDefault
	}
	if len(efforts) == 0 {
		return nil, ""
	}
	var out []protocol.AgentSelectOption
	marked := ""
	for _, raw := range efforts {
		e, _ := raw.(map[string]any)
		id, _ := e["value"].(string)
		if id == "" {
			id, _ = e["id"].(string)
		}
		label, _ := e["label"].(string)
		desc, _ := e["description"].(string)
		if id == "" {
			return session, sessionDefault
		}
		if d, _ := e["default"].(bool); d {
			marked = id
		}
		out = append(out, protocol.AgentSelectOption{ID: id, Label: label, Description: desc})
	}
	def := ""
	candidates := []string{marked}
	if r, _ := meta["reasoningEffort"].(string); r != "" {
		candidates = append([]string{r}, candidates...)
	}
	if isDefault {
		candidates = append([]string{sessionDefault}, candidates...)
	}
	for _, c := range candidates {
		for _, o := range out {
			if c != "" && o.ID == c {
				def = c
				break
			}
		}
		if def != "" {
			break
		}
	}
	for i := range out {
		out[i].IsDefault = out[i].ID == def
	}
	return out, def
}

// applyConfigOptions replaces the cached config options after a config_option_update or set_config_option response.
func (st *acpSessionState) applyConfigOptions(raw json.RawMessage) {
	var payload struct {
		ConfigOptions []acpConfigOption `json:"configOptions"`
	}
	if jsonv2.Unmarshal(raw, &payload, jsonv2Compat) == nil && payload.ConfigOptions != nil {
		st.ConfigOptions = payload.ConfigOptions
		if opt := st.selectOption("model"); opt != nil && !st.ModelsFromSession {
			st.CurrentModelID = opt.CurrentValue
		}
	}
}

const (
	// acpModelsWait bounds the wait for a chosen model that an agent sends after it opened the session. Another one runs without it.
	acpModelsWait = 10 * time.Second
	acpModelsPoll = 20 * time.Millisecond
	// acpReadyWait bounds how long session/new is tried again while the agent starts up.
	acpReadyWait = time.Minute
)

// newSession opens a session with open, again while the agent says that it is not ready yet.
func (p *ACPProvider) newSession(ctx context.Context, open func() (json.RawMessage, error)) (json.RawMessage, error) {
	for deadline := time.Now().Add(acpReadyWait); ; {
		raw, err := open()
		if err == nil || p.notReady == nil || !p.notReady(err) || time.Now().After(deadline) {
			return raw, err
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return nil, err
		}
	}
}

// settledModels returns the state of a session once its models are those of the launch. ended is closed when the agent is gone.
// Note: see .agents/notes/implemented/bug-fix/2026-12-30-opencode-waits-for-the-models-of-everyapi.md.
func (p *ACPProvider) settledModels(ctx context.Context, launch LaunchOverride, model string, ended <-chan struct{}, current func() acpSessionState) (acpSessionState, error) {
	st := current()
	if p.awaitModels == nil {
		return st, nil
	}
	began := time.Now()
	tick := time.NewTicker(acpModelsPoll)
	defer tick.Stop()
	for waited := time.Duration(0); ; {
		// An agent without a list of models has nothing to wait for.
		opt := st.selectOption("model")
		if opt == nil {
			return st, nil
		}
		if ready, err := p.awaitModels(launch, model, opt, waited); ready || err != nil || waited == math.MaxInt64 {
			return st, err
		}
		select {
		case <-tick.C:
			waited = time.Since(began)
		case <-ended:
			waited = math.MaxInt64
		case <-ctx.Done():
			return st, ctx.Err()
		}
		st = current()
	}
}

func (st *acpSessionState) hasMode(id string) bool {
	for _, m := range st.Modes {
		if m.ID == id {
			return true
		}
	}
	return false
}

func (st *acpSessionState) hasModel(id string) bool {
	for _, m := range st.Models {
		if m.ID == id {
			return true
		}
	}
	return false
}

func (opt *acpConfigOption) hasValue(v string) bool {
	for _, c := range opt.Options {
		if c.Value == v {
			return true
		}
	}
	return false
}

// acpModeAlias maps Kaji's generic mode ids onto an agent's own mode ids when the agent does not offer the generic id (e.g. "full-access" -> "bypassPermissions" / "yolo").
func acpModeAlias(st *acpSessionState, mode string) string {
	if mode == "" || (mode != protocol.SessionModeAuto && st.hasMode(mode)) {
		return mode
	}
	candidates := protocol.SessionModeAliases(mode)
	if mode == protocol.SessionModeAuto {
		// Auto runs on the agent's ask-before-acting mode, never on a native "auto" that may approve tools itself, so every permission request reaches Kaji's review. Only an agent without a default-like mode keeps its native auto, which withAutoMode then offers in place of Kaji's.
		candidates = append(candidates, protocol.SessionModeAuto)
	}
	for _, c := range candidates {
		for _, m := range st.Modes {
			if strings.EqualFold(m.ID, c) {
				return m.ID
			}
		}
	}
	return ""
}

func parseACPCommands(raw json.RawMessage) []protocol.SlashCommand {
	var payload struct {
		Update struct {
			AvailableCommands []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Input       *struct {
					Hint string `json:"hint"`
				} `json:"input"`
			} `json:"availableCommands"`
		} `json:"update"`
	}
	if jsonv2.Unmarshal(raw, &payload, jsonv2Compat) != nil {
		return nil
	}
	out := make([]protocol.SlashCommand, 0, len(payload.Update.AvailableCommands))
	for _, c := range payload.Update.AvailableCommands {
		name := c.Name
		if !strings.HasPrefix(name, "/") {
			name = "/" + name
		}
		cmd := protocol.SlashCommand{Name: name, Description: c.Description, Source: "provider"}
		if c.Input != nil {
			cmd.ArgsHint = c.Input.Hint
		}
		out = append(out, cmd)
	}
	return out
}

// acpClientCapabilities advertises filesystem and terminal support; providers.<id>.options.clientCapabilities overrides it (e.g. terminal: false for agents that run their own shell in a container).
func acpClientCapabilities(opts map[string]any) map[string]any {
	caps := map[string]any{
		"fs":       map[string]any{"readTextFile": true, "writeTextFile": true},
		"terminal": true,
	}
	if override, ok := opts["clientCapabilities"].(map[string]any); ok {
		caps = MergeProviderOptions(caps, override)
	}
	return caps
}

type acpCall struct {
	method     string
	params     map[string]any
	bestEffort bool
}

// acpSelectionCalls returns the requests that put the session on the requested mode and model, using session/set_mode and session/set_model when the agent lists modes and models, and session/set_config_option for config-option based agents.
func acpSelectionCalls(st *acpSessionState, providerSessionID string, req TurnRequest) []acpCall {
	var calls []acpCall
	if mode := req.heldMode(); mode != "" {
		target := acpModeAlias(st, mode)
		if target == "" && (req.ReadOnly || IsFullAccessMode(mode)) {
			// Without a mode for reading only, or for full access, the one that asks lets Kaji answer: it refuses what changes something, or allows everything.
			target = acpModeAlias(st, protocol.SessionModeDefault)
		}
		modeOpt := st.selectOption("mode")
		switch {
		case target != "" && target == st.CurrentModeID:
		case target != "" && modeOpt != nil && modeOpt.hasValue(target):
			calls = append(calls, acpCall{method: "session/set_config_option", params: map[string]any{"sessionId": providerSessionID, "configId": modeOpt.ID, "value": target}})
		case target != "" && st.hasMode(target):
			calls = append(calls, acpCall{method: "session/set_mode", params: map[string]any{"sessionId": providerSessionID, "modeId": target}})
		case len(st.Modes) == 0 && mode != "default" && mode != protocol.SessionModeAuto:
			calls = append(calls, acpCall{method: "session/set_mode", params: map[string]any{"sessionId": providerSessionID, "modeId": mode}, bestEffort: true})
		}
	}
	if req.Model != "" && req.Model != "default" && req.Model != st.CurrentModelID {
		modelOpt := st.selectOption("model")
		switch {
		case st.ModelsFromSession && st.hasModel(req.Model):
			calls = append(calls, acpCall{method: "session/set_model", params: map[string]any{"sessionId": providerSessionID, "modelId": req.Model}})
		case modelOpt != nil && modelOpt.hasValue(req.Model):
			calls = append(calls, acpCall{method: "session/set_config_option", params: map[string]any{"sessionId": providerSessionID, "configId": modelOpt.ID, "value": req.Model}})
		case len(st.Models) == 0:
			calls = append(calls, acpCall{method: "session/set_model", params: map[string]any{"sessionId": providerSessionID, "modelId": req.Model}, bestEffort: true})
		}
	}
	return calls
}

// acpThinkingCall returns the request that puts the session on a thinking level, nil when it has that one. refused says that the model does not have the level.
func acpThinkingCall(st *acpSessionState, label, providerSessionID, level string) (step *acpCall, refused []string) {
	opt := st.selectOption("thought_level")
	if level == "" || opt == nil || opt.CurrentValue == level {
		return nil, nil
	}
	if !opt.hasValue(level) {
		return nil, []string{fmt.Sprintf("%s has no thinking level %s for this model and uses %s", label, level, opt.CurrentValue)}
	}
	return &acpCall{method: "session/set_config_option", params: map[string]any{"sessionId": providerSessionID, "configId": opt.ID, "value": level}}, nil
}

// acpSessionTitle is a title that an agent gave its session, "" for one that only repeats the instructions Kaji puts before the first prompt, as Grok's does until it has a summary.
func acpSessionTitle(title string) string {
	title = strings.TrimSpace(title)
	if strings.HasPrefix(title, "<system-instructions>") {
		return ""
	}
	return title
}

// parseACPPromptUsage reads the token counts in the answer to a prompt. The protocol counts cached input within inputTokens, so that inputTokens and outputTokens add up to totalTokens, as Gemini CLI does; OpenCode and older adapters send it beside them and add it to the total.
func parseACPPromptUsage(raw json.RawMessage) *protocol.SessionUsage {
	type counts struct {
		TotalTokens       int `json:"totalTokens"`
		InputTokens       int `json:"inputTokens"`
		OutputTokens      int `json:"outputTokens"`
		CachedReadTokens  int `json:"cachedReadTokens"`
		CachedWriteTokens int `json:"cachedWriteTokens"`
	}
	var resp struct {
		Usage *counts `json:"usage"`
		// Grok sends the sum of the prompt's requests here.
		Meta struct {
			Usage *counts `json:"usage"`
		} `json:"_meta"`
	}
	if jsonv2.Unmarshal(raw, &resp, jsonv2Compat) != nil {
		return nil
	}
	u := cmp.Or(resp.Usage, resp.Meta.Usage)
	if u == nil {
		return nil
	}
	usage := &protocol.SessionUsage{InputTokens: u.InputTokens + u.CachedWriteTokens, OutputTokens: u.OutputTokens, CachedInputTokens: u.CachedReadTokens}
	if cached := u.CachedReadTokens + u.CachedWriteTokens; cached <= u.InputTokens && (u.TotalTokens == 0 || u.TotalTokens == u.InputTokens+u.OutputTokens) {
		usage.InputTokens = u.InputTokens - u.CachedReadTokens
	}
	return usage
}

// handleACPSessionUpdate handles the session-level updates: available commands, current mode, config options, context usage and session info.
func (p *ACPProvider) handleACPSessionUpdate(raw json.RawMessage, sink EventSink, mu *sync.Mutex, st *acpSessionState, usage *protocol.SessionUsage) {
	var params struct {
		Update json.RawMessage `json:"update"`
	}
	if jsonv2.Unmarshal(raw, &params, jsonv2Compat) != nil || len(params.Update) == 0 {
		return
	}
	var u struct {
		SessionUpdate string  `json:"sessionUpdate"`
		CurrentModeID string  `json:"currentModeId"`
		Title         *string `json:"title"`
		Used          float64 `json:"used"`
		Size          float64 `json:"size"`
	}
	if jsonv2.Unmarshal(params.Update, &u, jsonv2Compat) != nil {
		return
	}
	switch u.SessionUpdate {
	case "available_commands_update":
		cmds := parseACPCommands(raw)
		p.SetCommands(cmds)
		if s, ok := sink.(CommandsSink); ok {
			s.OnCommands(cmds)
		}
	case "current_mode_update":
		if u.CurrentModeID == "" {
			return
		}
		mu.Lock()
		st.CurrentModeID = u.CurrentModeID
		mu.Unlock()
		reportSessionInfo(sink, SessionInfo{ModeID: u.CurrentModeID})
	case "config_option_update":
		mu.Lock()
		st.applyConfigOptions(params.Update)
		mu.Unlock()
	case "usage_update":
		if u.Size <= 0 || u.Used < 0 {
			return
		}
		mu.Lock()
		usage.ContextWindowMaxTokens = int(u.Size)
		usage.ContextWindowUsed = int(u.Used)
		snapshot := *usage
		mu.Unlock()
		sink.OnUsage(snapshot)
	case "session_info_update":
		if u.Title != nil {
			if title := acpSessionTitle(*u.Title); title != "" {
				reportSessionInfo(sink, SessionInfo{Title: title})
			}
		}
	}
}

// SetCommands implements CommandsKeeper.
func (p *ACPProvider) SetCommands(cmds []protocol.SlashCommand) {
	p.cmdMu.Lock()
	p.lastCommands = cmds
	p.cmdMu.Unlock()
}

// ListCommands returns the commands the agent advertised in its most recent session (available_commands_update).
func (p *ACPProvider) ListCommands(_ context.Context, _ string, _ LaunchOverride) ([]protocol.SlashCommand, error) {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()
	return append([]protocol.SlashCommand(nil), p.lastCommands...), nil
}

// FetchCatalog reads the catalog of a session in the home directory.
func (p *ACPProvider) FetchCatalog(ctx context.Context, launch LaunchOverride) (ProviderCatalog, error) {
	return p.FetchCatalogIn(ctx, launch, probeDir())
}

// FetchCatalogIn runs a short ACP handshake (initialize + session/new in dir) to read the agent's models, modes, thinking levels and advertised commands.
func (p *ACPProvider) FetchCatalogIn(ctx context.Context, launch LaunchOverride, dir string) (ProviderCatalog, error) {
	bin, args, env, ok := p.launch(launch)
	if !ok {
		return ProviderCatalog{}, errNotInstalled
	}
	if !p.usesJSONRPC(args, launch) {
		return ProviderCatalog{}, fmt.Errorf("%s does not run in ACP mode", p.spec.Label)
	}
	for k, v := range probeEnv {
		env = append(env, k+"="+v)
	}
	var cmdMu sync.Mutex
	var cmds []protocol.SlashCommand
	var updated json.RawMessage // the last config_option_update
	gotCommands := make(chan struct{}, 1)
	rpc, err := startStdioRPC(ctx, bin, args, dir, env, func(method string, params json.RawMessage) {
		if method != "session/update" {
			return
		}
		var head struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
			} `json:"update"`
		}
		if jsonv2.Unmarshal(params, &head, jsonv2Compat) != nil {
			return
		}
		if head.Update.SessionUpdate == "config_option_update" {
			var update struct {
				Update json.RawMessage `json:"update"`
			}
			if jsonv2.Unmarshal(params, &update, jsonv2Compat) == nil {
				cmdMu.Lock()
				updated = bytes.Clone(update.Update)
				cmdMu.Unlock()
			}
			return
		}
		if head.Update.SessionUpdate != "available_commands_update" {
			return
		}
		cmdMu.Lock()
		cmds = parseACPCommands(params)
		cmdMu.Unlock()
		select {
		case gotCommands <- struct{}{}:
		default:
		}
	})
	if err != nil {
		return ProviderCatalog{}, err
	}
	defer rpc.Close()
	if _, err := rpc.Call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false},
		"clientInfo":         map[string]any{"name": "kaji", "version": "0.1.0"},
	}); err != nil {
		return ProviderCatalog{}, err
	}
	if p.spec.AuthMethod != "" {
		if _, err := rpc.Call(ctx, "authenticate", map[string]any{"methodId": p.spec.AuthMethod}); err != nil {
			return ProviderCatalog{}, err
		}
	}
	raw, err := p.newSession(ctx, func() (json.RawMessage, error) {
		return rpc.Call(ctx, "session/new", map[string]any{"cwd": dir, "mcpServers": []any{}})
	})
	if err != nil {
		return ProviderCatalog{}, err
	}
	opened := parseACPSessionState(p.spec.ID, raw)
	st, err := p.settledModels(ctx, launch, "", nil, func() acpSessionState {
		cmdMu.Lock()
		defer cmdMu.Unlock()
		st := opened
		if now := parseACPSessionState(p.spec.ID, updated); len(now.Models) > 0 && !st.ModelsFromSession {
			st.Models, st.CurrentModelID, st.ConfigOptions = now.Models, now.CurrentModelID, now.ConfigOptions
		}
		return st
	})
	if err != nil {
		return ProviderCatalog{}, err
	}
	if opt := st.selectOption("model"); opt != nil && p.chooseModel != nil {
		if id := p.chooseModel(launch, opt); id != "" {
			st.Models = slices.Clone(st.Models)
			for i := range st.Models {
				st.Models[i].IsDefault = st.Models[i].ID == id
			}
		}
	}
	// Commands usually follow session/new as a notification; wait briefly for them.
	select {
	case <-gotCommands:
	case <-time.After(1500 * time.Millisecond):
	case <-ctx.Done():
	}
	cmdMu.Lock()
	defer cmdMu.Unlock()
	if len(cmds) > 0 {
		p.SetCommands(cmds)
	}
	// acpSelectionCalls leaves a session that lists models on its own model when asked for one it does not list.
	return ProviderCatalog{Models: st.Models, ModelsComplete: len(st.Models) > 0, Modes: withAutoMode(st.Modes), Commands: cmds}, nil
}
