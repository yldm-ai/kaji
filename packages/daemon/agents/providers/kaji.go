//go:build !js

package providers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/nsgo-dev/nsgo-agio/agent"
	"github.com/nsgo-dev/nsgo-agio/agent/builtin"
	"github.com/yldm-ai/kaji/packages/daemon/agents/toolhooks"
	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// kajiAbortTimeout bounds how long a canceled turn waits for its command to stop.
	kajiAbortTimeout = 5 * time.Second
	// kajiModelListLimit bounds how much of a service's model list is read.
	kajiModelListLimit = 8 << 20
)

// kajiModelListClient does not follow redirects, which would carry the x-api-key header to another host.
var kajiModelListClient = &http.Client{
	Timeout:       20 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var errKajiNotConfigured = errors.New("the Kaji agent has no model service yet: add an API key or a service URL in Settings > Providers")

func init() {
	agent.Client = agent.ClientInfo{Name: "kaji", Title: "Kaji", Version: "1"}
}

// KajiProvider is Kaji's own coding agent. It runs in this process with a model service the user configures, so it needs no program on the host.
type KajiProvider struct {
	conf protocol.ProviderUserConf
	// home is the daemon's data directory, which keeps the sessions.
	home string
}

// NewKajiProvider returns the built-in agent keeping its sessions under home, or under the default data directory when home is empty.
func NewKajiProvider(conf protocol.ProviderUserConf, home string) *KajiProvider {
	return &KajiProvider{conf: conf, home: home}
}

func (p *KajiProvider) ID() string { return protocol.KajiAgentProviderID }

func (p *KajiProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
	}
}

// SupportsSteering reports that a running turn takes further messages.
func (p *KajiProvider) SupportsSteering() bool { return true }

// KeepsSessionCost reports that the session's cost goes on over turns, as RunTurn adds to TurnRequest.CostSoFar.
func (p *KajiProvider) KeepsSessionCost() bool { return true }

// TellsUnknownCost reports that a turn says when the price of its model is not known.
func (p *KajiProvider) TellsUnknownCost() bool { return true }

var kajiModes = []protocol.SessionMode{
	{ID: "default", Label: "Default", Description: "Ask before every command and tool"},
	autoMode,
	{ID: "full-access", Label: "Full access", Description: "Run commands and tools without asking"},
}

func (p *KajiProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	status := protocol.ProviderStatusUnavailable
	if newKajiService(p.conf.Env, p.conf.Options).configured() {
		status = protocol.ProviderStatusReady
	}
	return protocol.ProviderSnapshotEntry{
		Provider:      p.ID(),
		Label:         "Kaji",
		Description:   "Built-in agent for any OpenAI or Anthropic compatible model service, nothing to install",
		Source:        "builtin",
		Status:        status,
		Enabled:       true,
		FetchedAt:     nowISO(),
		DefaultModeID: autoMode.ID,
		// There is no plan mode: with a shell as its only tool, read-only could not be kept.
		Modes: kajiModes,
	}
}

// ListSessions lists nothing: every conversation of this agent belongs to a session Kaji already shows, so there is none to import.
func (p *KajiProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}

// kajiService is the model service the agent talks to.
type kajiService struct {
	api     builtin.API
	baseURL string
	apiKey  string
	headers map[string]string
	// badHeaders says what is wrong with the headers.
	badHeaders error
}

func newKajiService(env map[string]string, options map[string]any) kajiService {
	s := kajiService{
		api:     builtin.API(optionString(options, protocol.KajiAgentOptionAPI)),
		baseURL: strings.TrimRight(optionString(options, protocol.KajiAgentOptionBaseURL), "/"),
		apiKey:  strings.TrimSpace(env[protocol.KajiAgentAPIKeyEnv]),
	}
	if s.api == "" {
		s.api = builtin.APIChat
	}
	s.headers, s.badHeaders = protocol.ParseHeaderLines(env[protocol.KajiAgentHeadersEnv])
	return s
}

// configured reports whether the user set the service up. A local service such as Ollama needs a URL but no key.
func (s kajiService) configured() bool { return s.apiKey != "" || s.baseURL != "" }

func (s kajiService) check() error {
	if !s.configured() {
		return errKajiNotConfigured
	}
	switch s.api {
	case builtin.APIChat, builtin.APIResponses, builtin.APIAnthropic, builtin.APIGateway:
	default:
		return fmt.Errorf("unknown model API %q", s.api)
	}
	if s.baseURL != "" {
		if u, err := url.Parse(s.baseURL); err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
			return errors.New("the service URL must start with http:// or https://")
		}
	}
	return s.badHeaders
}

func (s kajiService) model(id string) builtin.ModelConfig {
	return builtin.ModelConfig{ID: id, Model: id, API: s.api, BaseURL: s.baseURL, APIKey: s.apiKey, Headers: s.headers, Images: true}
}

// DescribeModel returns what is known of a model from its name alone, for one that the service does not list.
func (*KajiProvider) DescribeModel(id string) (protocol.AgentModelDefinition, bool) {
	def := protocol.AgentModelDefinition{Provider: protocol.KajiAgentProviderID, ID: id, Label: id, IsSelectable: true, DefaultThinkingOptionID: "medium"}
	if spec, ok := builtin.LookupModelSpec("", id); ok {
		def.ContextWindowMaxTokens = int(spec.ContextWindow)
		if spec.Pricing != (builtin.ModelPricing{}) {
			def.Price = kajiModelPrice(spec.Pricing)
		}
	}
	for _, e := range append([]string{"off"}, builtin.DefaultEfforts...) {
		def.ThinkingOptions = append(def.ThinkingOptions, protocol.AgentSelectOption{ID: e, Label: strings.ToUpper(e[:1]) + e[1:], IsDefault: e == "medium"})
	}
	return def, true
}

func (p *KajiProvider) FetchCatalog(ctx context.Context, launch LaunchOverride) (ProviderCatalog, error) {
	models, err := newKajiService(launch.Env, p.conf.Options).models(ctx)
	return ProviderCatalog{Models: models}, err
}

// chooseModel returns the model a turn runs: the one asked for, else the configured default, else the first the service lists.
func (p *KajiProvider) chooseModel(ctx context.Context, svc kajiService, asked string) (string, error) {
	if asked != "" && asked != "default" {
		return asked, nil
	}
	if p.conf.DefaultModel != "" {
		return p.conf.DefaultModel, nil
	}
	own := append(slices.Clone(p.conf.Models), p.conf.AdditionalModels...)
	for _, m := range own {
		if m.IsDefault {
			return m.ID, nil
		}
	}
	if len(p.conf.Models) > 0 {
		return p.conf.Models[0].ID, nil
	}
	listed, err := svc.models(ctx)
	if err != nil {
		return "", err
	}
	if len(listed) > 0 {
		return listed[0].ID, nil
	}
	if len(own) > 0 {
		return own[0].ID, nil
	}
	return "", errors.New("the model service lists no models: choose one for this session")
}

// sessionsDir is where the agent's conversations are kept.
func (p *KajiProvider) sessionsDir() (string, error) {
	home := p.home
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(user, ".kaji")
	}
	return filepath.Join(home, "agent-sessions"), nil
}

// kajiAgentEnds is what the agent is told about ending a task. A capable model otherwise goes on checking and improving after the work is done.
const kajiAgentEnds = "Size the work to the request: a small question takes a few steps. Stop once what was asked for is done and checked. Do not go on to improve, explore or verify what nobody asked about; mention it in the final reply instead."

func (p *KajiProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	svc := newKajiService(req.Launch.Env, req.Options)
	if err := svc.check(); err != nil {
		return TurnResult{}, err
	}
	model, err := p.chooseModel(ctx, svc, req.Model)
	if err != nil {
		return TurnResult{}, err
	}
	dir, err := p.sessionsDir()
	if err != nil {
		return TurnResult{}, err
	}
	// A turn without a session, such as one that names a branch, leaves no conversation behind.
	if req.Background == nil && req.Resume == nil {
		if dir, err = os.MkdirTemp("", "kaji-agent-"); err != nil {
			return TurnResult{}, err
		}
		defer os.RemoveAll(dir)
	}
	// The sessions hold everything the agent read, so they are only for this user. The library creates their folders with wider permissions below this one.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return TurnResult{}, err
	}
	cursor := ""
	if req.Resume != nil && req.Resume.ProviderSessionID != "" {
		cursor = req.Resume.ProviderSessionID
		if !filepath.IsLocal(cursor) || filepath.Base(cursor) != cursor {
			return TurnResult{}, fmt.Errorf("invalid session %q", cursor)
		}
		if _, err := os.Stat(filepath.Join(dir, cursor)); errors.Is(err, os.ErrNotExist) {
			return TurnResult{}, &SessionLostError{Message: "The earlier conversation is no longer on this host."}
		}
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	turn := &kajiTurn{req: req, model: model, sink: sink, stop: cancel, tools: make(map[string]*protocol.ToolCallDetail), calls: make(map[string]toolhooks.Call), settled: make(chan bool, 1)}

	// Variables the user or Kaji set for this agent reach its commands; secrets the daemon happened to inherit do not.
	given := make(map[string]string)
	for k, v := range req.Launch.Env {
		if k != protocol.KajiAgentAPIKeyEnv && k != protocol.KajiAgentHeadersEnv && k != protocol.KajiAgentSearchKeyEnv {
			given[k] = expandHome(v)
		}
	}
	maps.Copy(given, req.Env)
	maps.Copy(given, req.LaunchEnv)
	config := svc.model(model)
	ollama, err := ollamaFor(ctx, svc, model)
	if err != nil {
		return TurnResult{}, err
	}
	if ollama.is {
		// It is told how much to think in one way for all models, and not in the way of the service that made the model.
		config.Provider = "ollama"
	}
	// Known, the agent sums the conversation up before it is full.
	config.ContextWindow = ollama.window
	pictures := slices.ContainsFunc(req.Attachments, isPictureAttachment)
	p.knownModel(ctx, svc, &config, ollama, pictures)
	driver := &builtin.Driver{
		Models:         func() []builtin.ModelConfig { return []builtin.ModelConfig{config} },
		SessionsDir:    dir,
		Env:            childenv.Environ(),
		ShellEnvPolicy: &builtin.ShellEnvPolicy{Set: given},
		// Kaji alone offers dozens of tools, whose descriptions would fill a small model's context.
		MCPDiscovery: "lazy",
		ApproveTool:  turn.approve,
		// What the user set, not what a session was started with: another agent can start one.
		Tools: turn.hostTools(newKajiWeb(req.Launch.Env, p.conf.Options)),
	}
	if ollama.turn != nil {
		driver.Client = &http.Client{Transport: ollama.turn}
	}
	var skills []string
	moreSkills := ""
	// A turn that only names a branch has no work a skill could cover.
	if req.Background != nil || req.Resume != nil {
		home, _ := os.UserHomeDir()
		skills, moreSkills = kajiSkills(req.Cwd, home, ollama.window, req.DisabledSkills)
	}
	sess, info, err := driver.Start(agent.StartOptions{
		Dir:          req.Cwd,
		Cursor:       cursor,
		SystemPrompt: joinPrompt(kajiAgentEnds, projectRules(req.Cwd), moreSkills, req.SystemPrompt),
		Skills:       skills,
		MCPServers:   kajiMcpServers(req.McpServers, sink),
		Env:          given,
		Settings:     agent.Settings{Model: model, Effort: req.ThinkingOption},
	}, turn.event, nil)
	if err != nil {
		return TurnResult{}, err
	}
	defer sess.Close(kajiAbortTimeout)
	turn.window = int(info.ContextWindow)
	turn.ran = func(call toolhooks.Call) {
		res := req.runToolHooks(ctx, sink, protocol.ToolHookAfter, call)
		if steerer, ok := sess.(agent.Steerer); ok && res.Message != "" {
			// The model reads it together with the result of the tool, which waits until this returns.
			_ = steerer.Steer(ctx, agent.Prompt{Text: toolhooks.AfterText(call.Tool, res.Message)})
		}
	}
	if req.Resume != nil {
		turn.heard = req.Resume.Metadata[refusedKey] == "off"
	}

	var prompt agent.Prompt
	if pictures && !config.Images {
		prompt = turn.promptWithoutPictures(ctx, p)
	} else {
		prompt = kajiPrompt(req.Cwd, req.Prompt, req.Attachments)
	}
	for {
		if err := sess.Prompt(ctx, prompt); err != nil {
			return turn.result(info.Cursor), err
		}
		turn.undelivered = nil
		late, err := turn.wait(ctx, sess)
		if err != nil {
			return turn.result(info.Cursor), err
		}
		if len(late) == 0 {
			return turn.result(info.Cursor), nil
		}
		turn.undelivered = late
		// The message arrived as the agent was finishing, so it gets an answer of its own.
		// The run is over but may not have let go of the session yet; Abort returns once it has.
		if err := sess.Abort(ctx); err != nil {
			return turn.result(info.Cursor), err
		}
		prompt = agent.Prompt{Text: strings.Join(late, "\n\n")}
	}
}

// kajiTurn carries one turn's events from the agent to Kaji.
type kajiTurn struct {
	req     TurnRequest
	model   string
	sink    EventSink
	stop    context.CancelFunc
	settled chan bool // whether the run was aborted
	// undelivered are the messages sent during the turn that the agent did not get.
	undelivered []string
	// ran runs the owner's commands for a tool that has run.
	ran func(toolhooks.Call)

	mu       sync.Mutex
	tools    map[string]*protocol.ToolCallDetail
	calls    map[string]toolhooks.Call // the calls that were allowed and have not ended
	segment  string                    // the text segment being written
	text     strings.Builder
	lastText string
	failure  string
	changed  string // the tool and input an answer asked for in place of a call, allowed once without asking again
	usage    protocol.SessionUsage
	cost     float64 // what the turn cost so far, in USD
	window   int
	// thought says that the model thought although the session has its thinking off, and heard that the turn before told so.
	thought, heard bool
}

// wait returns once the agent settles. late holds messages that came too late for the run.
func (t *kajiTurn) wait(ctx context.Context, sess agent.Session) (late []string, err error) {
	steerer, _ := sess.(agent.Steerer)
	steer := t.req.SteerCh
	var missed []string
	defer func() {
		if err != nil {
			t.undelivered = missed
		}
	}()
	for {
		select {
		case text, ok := <-steer:
			if !ok {
				steer = nil
				continue
			}
			if text = strings.TrimSpace(text); text == "" {
				continue
			}
			if steerer == nil || steerer.Steer(ctx, agent.Prompt{Text: text}) != nil {
				missed = append(missed, text)
			}
		case <-ctx.Done():
			actx, cancel := context.WithTimeout(context.Background(), kajiAbortTimeout)
			defer cancel()
			_ = sess.Abort(actx)
			return nil, ctx.Err()
		case <-t.settled:
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			t.mu.Lock()
			failure := t.failure
			t.mu.Unlock()
			if failure != "" {
				return nil, errors.New(failure)
			}
			return missed, nil
		}
	}
}

func (t *kajiTurn) result(cursor string) TurnResult {
	t.mu.Lock()
	defer t.mu.Unlock()
	usage := t.usage
	handle := &protocol.SessionPersistenceHandle{Provider: protocol.KajiAgentProviderID, ProviderSessionID: cursor}
	if t.thought {
		handle.Metadata = map[string]any{refusedKey: "off"}
	}
	return TurnResult{
		Persistence: handle,
		Usage:       &usage,
		LastText:    t.lastText,
		Model:       t.model,
		Undelivered: t.undelivered,
	}
}

func (t *kajiTurn) event(ev agent.Event) {
	switch ev.Type {
	case agent.TextDelta:
		t.mu.Lock()
		if t.segment != ev.Segment {
			t.segment = ev.Segment
			t.text.Reset()
		}
		t.text.WriteString(ev.Text)
		t.lastText = t.text.String()
		t.mu.Unlock()
		t.sink.OnAssistantDelta(ev.Text)
	case agent.ThinkingDelta:
		t.mu.Lock()
		tell := t.req.ThinkingOption == "off" && !t.thought && !t.heard
		t.thought = t.thought || t.req.ThinkingOption == "off"
		t.mu.Unlock()
		if tell {
			t.sink.OnNotice("warning", fmt.Sprintf("Kaji: %s thinks although its thinking is off: the model or its service does not turn it off", t.model))
		}
		t.sink.OnReasoningDelta(ev.Text)
	case agent.ToolStart:
		detail := normalizeToolDetail(ev.Tool, nil)
		detail.Description = ev.Preview
		t.sink.OnToolCallStart(ev.Segment, kajiToolName(ev.Tool), t.keep(ev.Segment, detail))
	case agent.ToolOutput:
		t.sink.OnToolCallUpdate(ev.Segment, protocol.ToolCallRunning, t.output(ev.Segment, ev.Text))
	case agent.ToolEnd:
		status := protocol.ToolCallCompleted
		if ev.Failed {
			status = protocol.ToolCallFailed
		}
		t.sink.OnToolCallUpdate(ev.Segment, status, t.output(ev.Segment, ev.Text))
		t.mu.Lock()
		call, allowed := t.calls[ev.Segment]
		delete(t.calls, ev.Segment)
		t.mu.Unlock()
		if allowed {
			call.Output, call.Failed = ev.Text, ev.Failed
			t.ran(call)
		}
	case agent.Usage:
		t.mu.Lock()
		t.usage.InputTokens += int(ev.Input - ev.Cached)
		t.usage.CachedInputTokens += int(ev.Cached)
		t.usage.OutputTokens += int(ev.Output)
		t.usage.ContextWindowUsed = int(ev.Tokens)
		t.usage.ContextWindowMaxTokens = t.window
		t.cost += ev.Cost
		t.usage.TotalCostUSD = t.req.CostSoFar + t.cost
		t.usage.CostUnknown = t.usage.CostUnknown || ev.Unpriced
		usage := t.usage
		t.mu.Unlock()
		t.sink.OnUsage(usage)
	case agent.Error:
		t.mu.Lock()
		t.failure = ev.Text
		t.mu.Unlock()
	case agent.Settled:
		t.settled <- ev.Aborted
	}
}

// keep remembers a call's detail and returns a copy for the sink, which may hold on to it.
func (t *kajiTurn) keep(id string, detail *protocol.ToolCallDetail) *protocol.ToolCallDetail {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.tools[id] = detail
	c := *detail
	return &c
}

func (t *kajiTurn) output(id, text string) *protocol.ToolCallDetail {
	t.mu.Lock()
	defer t.mu.Unlock()
	detail := t.tools[id]
	if detail == nil {
		detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown}
		t.tools[id] = detail
	}
	detail.Output = text
	c := *detail
	return &c
}

// approve shows what a call will do and, unless the agent has full access, asks whether it may. Without anyone to ask, nothing runs.
func (t *kajiTurn) approve(ctx context.Context, call builtin.ToolCall) (err error) {
	var input map[string]any
	if err := jsonv2.Unmarshal(call.Input, &input, jsonv2Compat); err != nil {
		return fmt.Errorf("the input is not a JSON object: %w", err)
	}
	tool := kajiToolName(call.Tool)
	detail := &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: input, Description: call.Tool}
	switch call.Tool {
	case "bash":
		detail = normalizeToolDetail(call.Tool, input)
		detail.Cwd = t.req.Cwd
	case kajiFetchTool, kajiSearchTool:
		detail = normalizeToolDetail(tool, input)
		detail.Description = cmp.Or(detail.URL, detail.Query)
	}
	t.sink.OnToolCallUpdate(call.ID, protocol.ToolCallRunning, t.keep(call.ID, detail))
	if slices.Contains(t.req.Launch.DisallowedTools, tool) {
		return errors.New("this tool is turned off in Kaji's settings")
	}
	hooked := toolhooks.Call{Provider: protocol.KajiAgentProviderID, CallID: call.ID, Tool: tool, Input: input}
	defer func() {
		if err == nil {
			t.mu.Lock()
			t.calls[call.ID] = hooked
			t.mu.Unlock()
		}
	}()
	if res := t.req.runToolHooks(ctx, t.sink, protocol.ToolHookBefore, hooked); res.Blocked {
		return errors.New(ToolRefusal(res))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if IsFullAccessMode(t.req.heldMode()) && !t.req.ReadOnly {
		return nil
	}
	if t.takeChangedCall(tool, input) {
		return nil
	}
	if t.req.AskPermission == nil && t.req.AskPermissionResponse == nil {
		return errors.New("nobody can approve it here")
	}
	resp, err := t.req.AskPermissionDetailed(ctx, protocol.SessionPermissionRequest{
		SessionID:   t.req.SessionID,
		ToolName:    tool,
		Title:       tool,
		Description: detail.Description,
		Command:     detail.Command,
		Input:       input,
		Whole:       tool == "Bash" && wholeCall(tool, input),
	})
	if err != nil {
		return err
	}
	if resp.Decision == protocol.PermissionDeny {
		if resp.Interrupt {
			t.stop()
			// The run ends a moment later. Until then a refusal would go to the model, which would answer it.
			<-ctx.Done()
			return ctx.Err()
		}
		if reason := strings.TrimSpace(resp.Message); reason != "" {
			return errors.New(reason)
		}
		return errors.New("the user denied it")
	}
	if len(resp.UpdatedInput) == 0 {
		return nil
	}
	updatedKey := kajiCallKey(tool, resp.UpdatedInput)
	if updatedKey == kajiCallKey(tool, input) {
		return nil
	}
	// The agent cannot run another input than its own, and running the original would ignore the change.
	changed, err := jsonv2.Marshal(resp.UpdatedInput, kajiJSONDeterministicOpts)
	if err != nil {
		return err
	}
	t.mu.Lock()
	t.changed = updatedKey
	t.mu.Unlock()
	return fmt.Errorf("the input was changed; call the tool again with exactly this one: %s", changed)
}

// takeChangedCall reports whether (tool, input) is the one the last changed input asked for, avoiding kajiCallKey work when no changed input is pending.
func (t *kajiTurn) takeChangedCall(tool string, input map[string]any) bool {
	t.mu.Lock()
	pending := t.changed
	t.mu.Unlock()
	if pending == "" {
		return false
	}
	return t.takeChanged(kajiCallKey(tool, input))
}

// takeChanged reports whether call is the one the last changed input asked for, which has its answer already.
func (t *kajiTurn) takeChanged(call string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if call == "" || t.changed != call {
		return false
	}
	t.changed = ""
	return true
}

// kajiCallKey identifies a tool call by what it does. The description of a command only explains it.
func kajiCallKey(tool string, input map[string]any) string {
	if tool == "Bash" {
		if _, hasDesc := input["description"]; hasDesc {
			input = maps.Clone(input)
			delete(input, "description")
		}
	}
	key, err := jsonv2.Marshal(input, kajiJSONDeterministicOpts)
	if err != nil {
		return ""
	}
	return tool + " " + string(key)
}

// kajiToolName names a tool as Kaji's other agents do: mcp__server__tool for MCP tools.
func kajiToolName(tool string) string {
	if server, name, ok := strings.Cut(tool, "/"); ok {
		return "mcp__" + server + "__" + name
	}
	switch tool {
	case "bash":
		return "Bash"
	case kajiFetchTool:
		return "WebFetch"
	case kajiSearchTool:
		return "WebSearch"
	case kajiAskTool:
		return "AskUserQuestion"
	}
	return tool
}

func kajiMcpServers(servers map[string]protocol.McpServerConfig, sink EventSink) []agent.MCPServer {
	var out []agent.MCPServer
	for _, name := range slices.Sorted(maps.Keys(servers)) {
		c := servers[name]
		srv := agent.MCPServer{Name: name}
		if c.URL != "" {
			srv.URL, srv.Headers = c.URL, c.Headers
		} else {
			srv.Command, srv.Args, srv.Env = c.Command, c.Args, c.Env
		}
		err := srv.Check()
		if err == nil && c.Type == "sse" {
			err = errors.New("the SSE transport is not supported")
		}
		if err != nil {
			sink.OnNotice("warning", fmt.Sprintf("Kaji: MCP server %s was left out: %v", name, err))
			continue
		}
		out = append(out, srv)
	}
	return out
}

func kajiPrompt(cwd, text string, attachments []protocol.SessionAttachment) agent.Prompt {
	var p agent.Prompt
	var rest []protocol.SessionAttachment
	for _, a := range attachments {
		if parts, ok := openPictures(cwd, a); ok {
			for _, pic := range parts {
				p.Images = append(p.Images, agent.Image{Path: a.Path, MimeType: pic.MimeType, Data: pic.base64()})
			}
			text = withPartsNote(text, a, len(parts))
			continue
		}
		rest = append(rest, a)
	}
	p.Text = appendAttachmentsToPrompt(text, rest)
	return p
}

func joinPrompt(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return strings.TrimSpace(s) == "" }), "\n\n")
}
