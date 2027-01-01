//go:build !js

package providers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CodexProvider wraps OpenAI's Codex CLI using the bidirectional `codex app-server`
// JSON-RPC 2.0 protocol (with interactive command/file approvals and user input
// questions) and falls back cleanly to `codex exec --json` when needed.
type CodexProvider struct {
	conf protocol.ProviderUserConf
}

func NewCodexProvider(conf protocol.ProviderUserConf) *CodexProvider {
	return &CodexProvider{conf: conf}
}

func (c *CodexProvider) ID() string { return "codex" }

// CloseSession ends what the session left running.
func (c *CodexProvider) CloseSession(sessionID string) {
	if sessionID != "" {
		closeCodexSession(sessionID)
	}
}

// StopBackgroundWork ends one command that the session left running.
func (c *CodexProvider) StopBackgroundWork(ctx context.Context, sessionID, itemID string) error {
	return codexLeft.stop(ctx, sessionID, itemID)
}

func (c *CodexProvider) stopHelpers(force bool) {
	if force {
		closeCodexSession("")
	}
}

func (c *CodexProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsSessionListing:     true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
		SupportsRewindConversation: true,
		SupportsRewindBoth:         true,
		SupportsCompaction:         true,
	}
}

var defaultCodexEffortOptions = []protocol.AgentSelectOption{
	{ID: "low", Label: "Low"},
	{ID: "medium", Label: "Medium", IsDefault: true},
	{ID: "high", Label: "High"},
}

var defaultCodexModels = []protocol.AgentModelDefinition{
	{Provider: "codex", ID: "gpt-6.3-astra", Label: "GPT-6.3-Astra", IsDefault: true, IsSelectable: true, ThinkingOptions: defaultCodexEffortOptions, DefaultThinkingOptionID: "medium"},
	{Provider: "codex", ID: "gpt-6-luna", Label: "GPT-6-Luna", IsSelectable: true, ThinkingOptions: defaultCodexEffortOptions, DefaultThinkingOptionID: "medium"},
}

func (c *CodexProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	bin, ok := lookupBinary(c.conf.BinaryPath, "codex")
	status, version, problem := installed(ctx, bin, ok, expandHome(c.conf.Env["PATH"]))
	return protocol.ProviderSnapshotEntry{
		Provider:       "codex",
		Label:          "Codex",
		Description:    "OpenAI Codex CLI coding agent",
		DocsURL:        "https://github.com/openai/codex",
		InstallCommand: "npm install -g @openai/codex",
		Source:         "builtin",
		Status:         status,
		Enabled:        true,
		BinaryPath:     bin,
		Version:        version,
		Error:          problem,
		FetchedAt:      nowISO(),
		DefaultModeID:  "default",
		Modes:          defaultModes(),
		Models:         defaultCodexModels,
		Controls:       codexControls(nil, true),
	}
}

func (c *CodexProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	bin, prefix, ok := req.Launch.resolve(c.conf.BinaryPath, "codex")
	if !ok {
		return TurnResult{}, errors.New("codex CLI not found on PATH; install Codex or choose another provider")
	}

	endCodexAppUnlessFits(ctx, codexAppKey(bin, prefix, req), req)
	// Commands that still run are in the conversation of the app-server that the turn gets, which can read and write to them.
	req.Prompt = codexLeft.noteEnded(req.SessionID) + req.Prompt
	// Prefer the interactive `codex app-server` JSON-RPC transport unless explicitly disabled.
	if strings.ToLower(strings.TrimSpace(os.Getenv("KAJI_CODEX_TRANSPORT"))) != "exec" {
		res, fallback, err := c.runListedModel(ctx, bin, prefix, req, sink, nil)
		// EveryAPI's launcher failing (signed out, no route) would only fail the same way again; report what it said.
		if !fallback || everyAPITool(req.Launch.Command) != "" {
			return res, err
		}
	}
	if err := req.ToolHooks.Missing(sink, "Codex runs without its app server"); err != nil {
		return TurnResult{}, err
	}
	return c.runExecTurn(ctx, bin, prefix, req, sink)
}

type codexRPCMessage struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// codexStartLimit and codexRoutedStartLimit bound how long Codex may take to answer its first request, without and with EveryAPI in front. A busy build computer needs most of a minute.
var (
	codexStartLimit       = 45 * time.Second
	codexRoutedStartLimit = 2 * time.Minute
)

// runAppServerTurn drives `codex app-server` over bidirectional stdio JSON-RPC 2.0, supporting interactive command/file approval dialogs and request_user_input forms. A non-nil compact compacts the resumed thread with thread/compact/start instead of starting a turn. Returns fallback=true only if startup/initialize failed before any turn work began.
// pick turns a model named by its family into one that Codex lists.
func (c *CodexProvider) runAppServerTurn(ctx context.Context, bin string, prefix []string, req TurnRequest, sink EventSink, compact *CompactRequest, pick *codexModelPick) (TurnResult, bool, error) {
	app := takeCodexApp(ctx, req)
	reused := app != nil
	if !reused {
		var fallback bool
		var err error
		if app, fallback, err = startCodexApp(ctx, bin, prefix, req, sink, compact != nil); err != nil {
			return TurnResult{}, fallback, err
		}
	}
	defer func() {
		if !app.leave(ctx, req) {
			// Codex ends the commands of a stopped turn only when it exits by itself at the end of its input: they go on after turn/interrupt, and after a kill nobody can find them.
			app.finish(ctx.Err() == nil)
		}
	}()
	conn := app.conn

	// nextID numbers the item ids Kaji makes up for requests that carry none.
	var nextID atomic.Int64
	callRPC := func(callCtx context.Context, method string, params any) (json.RawMessage, error) {
		res, err := conn.Call(callCtx, method, params)
		// An error answer keeps its code, so a compaction can tell an app-server that lacks thread/compact/start (codexCompactThread).
		var rpcErr *stdiorpc.Error
		if errors.As(err, &rpcErr) {
			return nil, &codexRPCError{method: method, code: int(rpcErr.Code), message: rpcErr.Message}
		}
		return res, err
	}

	var result TurnResult
	var lastText strings.Builder
	var resMu sync.Mutex
	var threadID string
	var turnID string
	var tokens codexTurnTokens
	seenTools := make(map[string]bool)
	// The app-server can report one compaction by its item and by thread/compacted; the way the first one came in counts.
	compactedBy := ""
	ownCompaction := func(by string) {
		compactedBy = cmp.Or(compactedBy, by)
		if by == compactedBy {
			reportCompaction(sink, &protocol.CompactionDetail{})
		}
	}
	// fileChanges holds the files of the file changes that may still ask for approval, by item.
	fileChanges := make(map[string][]string)
	// streamed is set once the message being written has sent text; only the read loop uses it.
	streamed := false
	turnDone := make(chan error, 1)
	signalDone := func(err error) {
		select {
		case turnDone <- err:
		default:
		}
	}

	handleServerRequest := func(msg *stdiorpc.Request) {
		reply := func(res any) {
			_ = msg.Reply(res, nil)
		}
		var params map[string]any
		_ = jsonv2.Unmarshal(msg.Params, &params, jsonv2Compat)

		switch msg.Method {
		case "item/commandExecution/requestApproval":
			itemID := firstString(params, "approvalId", "itemId")
			if itemID == "" {
				itemID = fmt.Sprintf("codex-cmd-%d", nextID.Add(1))
			}
			cmdStr := codexScript(firstString(params, "command"))
			reason := firstString(params, "reason")
			title := "Run command"
			if cmdStr != "" {
				title = "Run command: " + cmdStr
			}
			permReq := protocol.SessionPermissionRequest{
				ID:          "permission-" + itemID,
				SessionID:   req.SessionID,
				ToolName:    "CodexBash",
				Title:       title,
				Description: reason,
				Command:     cmdStr,
				Input:       params,
				CreatedAt:   time.Now().UTC(),
				Whole:       wholeCall("CodexBash", params),
			}
			var decision protocol.PermissionDecision = protocol.PermissionAllowOnce
			if req.AskPermission != nil && !IsFullAccessMode(req.heldMode()) {
				if d, err := req.AskPermission(ctx, permReq); err == nil {
					decision = d
				} else {
					decision = protocol.PermissionDeny
				}
			}
			reply(map[string]any{"decision": codexPermissionDecision(decision)})

		case "item/fileChange/requestApproval":
			itemID := firstString(params, "itemId")
			if itemID == "" {
				itemID = fmt.Sprintf("codex-file-%d", nextID.Add(1))
			}
			// The request itself does not say which files it is about.
			resMu.Lock()
			files := fileChanges[itemID]
			resMu.Unlock()
			filePath := ""
			if len(files) > 0 {
				filePath = files[0]
				changes := make([]any, len(files))
				for i, f := range files {
					changes[i] = map[string]any{"path": f}
				}
				params["changes"] = changes
			}
			permReq := protocol.SessionPermissionRequest{
				ID:          "permission-" + itemID,
				SessionID:   req.SessionID,
				ToolName:    "CodexFileChange",
				Title:       "Apply file changes",
				Description: firstString(params, "reason"),
				FilePath:    filePath,
				Input:       params,
				CreatedAt:   time.Now().UTC(),
			}
			var decision protocol.PermissionDecision = protocol.PermissionAllowOnce
			if req.AskPermission != nil && !IsFullAccessMode(req.heldMode()) {
				if d, err := req.AskPermission(ctx, permReq); err == nil {
					decision = d
				} else {
					decision = protocol.PermissionDeny
				}
			}
			reply(map[string]any{"decision": codexPermissionDecision(decision)})

		case "item/tool/requestUserInput", "tool/requestUserInput":
			itemID := firstString(params, "itemId")
			if itemID == "" {
				itemID = fmt.Sprintf("codex-q-%d", nextID.Add(1))
			}
			qReq := protocol.SessionQuestionRequest{
				ID:        "question-" + itemID,
				SessionID: req.SessionID,
				Kind:      "question",
				Title:     "Question from Codex",
				CreatedAt: time.Now().UTC(),
				Open:      true,
			}
			var qIDs []string
			if rawQs, ok := params["questions"].([]any); ok {
				for idx, rawQ := range rawQs {
					qm, ok := rawQ.(map[string]any)
					if !ok {
						continue
					}
					qid := firstString(qm, "id")
					if qid == "" {
						qid = fmt.Sprintf("q-%d", idx+1)
					}
					qIDs = append(qIDs, qid)
					// Codex asks for leave to call the tool of a server this way, also for the whole session.
					qReq.Open = qReq.Open && !isCodexApprovalQuestionID(qid)
					field := protocol.SessionQuestionItem{
						Header:   firstString(qm, "header"),
						Question: firstString(qm, "question"),
						Secret:   boolField(qm, "isSecret"),
					}
					if field.Header == "" {
						field.Header = qid
					}
					if opts, ok := qm["options"].([]any); ok {
						for _, rawOpt := range opts {
							if om, ok := rawOpt.(map[string]any); ok {
								field.Options = append(field.Options, protocol.SessionQuestionOption{
									Label:       firstString(om, "label"),
									Description: firstString(om, "description"),
								})
							}
						}
					}
					qReq.Questions = append(qReq.Questions, field)
				}
			}
			if IsFullAccessMode(req.heldMode()) {
				if answers, ok := codexAutoApproveMCPQuestions(qIDs, qReq.Questions); ok {
					reply(map[string]any{"answers": answers})
					return
				}
			}
			if req.AskQuestion == nil {
				reply(map[string]any{"answers": map[string]any{}})
				return
			}
			qReq.Questions = answeredApart(qReq.Questions)
			ans, err := req.AskQuestion(ctx, qReq)
			if err == nil && ans.Declined() && len(qIDs) > 0 {
				reply(map[string]any{"answers": map[string]any{qIDs[0]: map[string]any{"answers": []string{declinedAnswer(ans)}}}})
				return
			}
			if err != nil || !ans.Approved {
				reply(map[string]any{"answers": map[string]any{}})
				return
			}
			mapped := make(map[string]any, len(qReq.Questions))
			note := questionNote(qReq.Questions, ans.Answers)
			noted := note == ""
			for idx, f := range qReq.Questions {
				qid := qIDs[idx]
				val := ans.Answers[qid]
				if val == "" {
					val = ans.Answers[f.Header]
				}
				if val == "" {
					val = ans.Answers[f.Question]
				}
				if val == "" {
					val = ans.Feedback
				}
				if val == "" {
					val, noted = note, true
				}
				said := []string{val}
				if !noted && idx == len(qReq.Questions)-1 {
					said = append(said, note)
				}
				if val != "" {
					mapped[qid] = map[string]any{"answers": said}
				}
			}
			reply(map[string]any{"answers": mapped})

		case "mcpServer/elicitation/request":
			serverName := firstString(params, "serverName")
			if codexAutoAcceptElicitation(req) {
				reply(map[string]any{"action": "accept", "content": map[string]any{}, "_meta": nil})
				return
			}
			permReq := protocol.SessionPermissionRequest{
				ID:          fmt.Sprintf("codex-mcp-%d", nextID.Add(1)),
				SessionID:   req.SessionID,
				ToolName:    codexElicitationTool(serverName, params),
				Title:       "MCP request: " + serverName,
				Description: firstString(params, "message"),
				Input:       params,
				CreatedAt:   time.Now().UTC(),
			}
			var decision protocol.PermissionDecision = protocol.PermissionAllowOnce
			if req.AskPermission != nil {
				if d, err := req.AskPermission(ctx, permReq); err == nil {
					decision = d
				} else {
					decision = protocol.PermissionDeny
				}
			}
			if decision == protocol.PermissionAllowOnce || decision == protocol.PermissionAllowAlways {
				reply(map[string]any{"action": "accept", "content": map[string]any{}, "_meta": nil})
			} else {
				reply(map[string]any{"action": "decline", "content": nil, "_meta": nil})
			}

		case "item/permissions/requestApproval":
			// Kaji has no question for wider sandbox rights, so it grants none of them.
			reply(map[string]any{"permissions": map[string]any{}, "scope": "turn"})

		default:
			reply(map[string]any{})
		}
	}

	handleNotification := func(msg *stdiorpc.Request) {
		switch msg.Method {
		case "thread/tokenUsage/updated":
			resMu.Lock()
			u, ok := tokens.observe(msg.Params, threadID, turnID)
			if ok {
				result.Usage = &u
			}
			resMu.Unlock()
			if ok {
				sink.OnUsage(u)
			}
			return
		case "item/agentMessage/delta":
			if !codexNotifOwned(msg.Params, &resMu, &threadID) {
				return
			}
			if delta, ok := extractCodexDelta(msg.Params); ok {
				if delta != "" {
					streamed = true
					sink.OnAssistantDelta(delta)
					resMu.Lock()
					lastText.WriteString(delta)
					resMu.Unlock()
				}
				return
			}
			var params map[string]any
			_ = jsonv2.Unmarshal(msg.Params, &params, jsonv2Compat)
			if delta := firstString(params, "delta", "text"); delta != "" {
				streamed = true
				sink.OnAssistantDelta(delta)
				resMu.Lock()
				lastText.WriteString(delta)
				resMu.Unlock()
			}
			return
		case "item/reasoning/summaryTextDelta":
			if !codexNotifOwned(msg.Params, &resMu, &threadID) {
				return
			}
			if delta, ok := extractCodexDelta(msg.Params); ok {
				if delta != "" {
					sink.OnReasoningDelta(delta)
				}
				return
			}
			var params map[string]any
			_ = jsonv2.Unmarshal(msg.Params, &params, jsonv2Compat)
			if delta := firstString(params, "delta", "text"); delta != "" {
				sink.OnReasoningDelta(delta)
			}
			return
		case "thread/compacted":
			if !codexNotifOwned(msg.Params, &resMu, &threadID) {
				return
			}
			if compact != nil {
				signalDone(nil)
			} else {
				ownCompaction(msg.Method)
			}
			return
		case "thread/started":
			if !codexNotifOwned(msg.Params, &resMu, &threadID) {
				return
			}
			if tid := gjson.GetBytes(msg.Params, "thread.id"); tid.Type == gjson.String && tid.Str != "" {
				resMu.Lock()
				if threadID == "" {
					threadID = strings.Clone(tid.Str)
					result.Persistence = &protocol.SessionPersistenceHandle{Provider: "codex", ProviderSessionID: threadID}
				}
				resMu.Unlock()
			}
			return
		case "turn/started":
			if !codexNotifOwned(msg.Params, &resMu, &threadID) {
				return
			}
			if id := gjson.GetBytes(msg.Params, "turn.id"); id.Type == gjson.String && id.Str != "" {
				resMu.Lock()
				turnID = strings.Clone(id.Str)
				resMu.Unlock()
			}
			return
		case "mcpServer/startupStatus/updated":
			if !codexNotifOwned(msg.Params, &resMu, &threadID) {
				return
			}
			if st := gjson.GetBytes(msg.Params, "status"); st.Type == gjson.String && st.Str == "failed" {
				name := gjson.GetBytes(msg.Params, "name")
				errStr := gjson.GetBytes(msg.Params, "error")
				var n, e string
				if name.Type == gjson.String {
					n = strings.Clone(name.Str)
				}
				if errStr.Type == gjson.String {
					e = strings.Clone(errStr.Str)
				}
				reportMcpFailure(sink, req, n, e)
			}
			return
		case "item/started", "item/completed", "turn/plan/updated", "account/rateLimits/updated", "hook/completed", "turn/completed", "error":
			// Handled below after checking thread ownership and decoding params.
		default:
			// Ignore high-frequency unhandled notifications (e.g. commandExecution/outputDelta,
			// fileChange/outputDelta, rawResponseItem/completed) without JSON unmarshaling.
			return
		}

		own := codexNotifOwned(msg.Params, &resMu, &threadID)
		if !own && msg.Method != "item/started" {
			return
		}
		var params map[string]any
		_ = jsonv2.Unmarshal(msg.Params, &params, jsonv2Compat)
		switch msg.Method {
		case "item/started", "item/completed":
			item, _ := params["item"].(map[string]any)
			if item == nil {
				return
			}
			itype := strings.ToLower(firstString(item, "type"))
			id := firstString(item, "id")
			if id == "" {
				id = fmt.Sprintf("codex-item-%d", nextID.Add(1))
			}
			if itype == "filechange" {
				resMu.Lock()
				if msg.Method == "item/started" {
					fileChanges[id] = codexChangedFiles(item)
				} else {
					delete(fileChanges, id)
				}
				resMu.Unlock()
			}
			if !own {
				return
			}
			if name, status, detail, ok := codexToolItem(item); ok {
				if msg.Method == "item/completed" {
					detail.Pictures = req.Pictures.keepCodex(item)
				}
				if !seenTools[id] {
					seenTools[id] = true
					sink.OnToolCallStart(id, name, detail)
				}
				if msg.Method == "item/completed" {
					sink.OnToolCallUpdate(id, status, detail)
				}
				return
			}
			switch itype {
			case "contextcompaction":
				// A compaction settles when its item completes; some Codex builds report it only through thread/compacted.
				if msg.Method == "item/completed" {
					if compact != nil {
						signalDone(nil)
					} else {
						ownCompaction(itype)
					}
				}
			case "agentmessage", "agent_message":
				if msg.Method == "item/completed" {
					if txt := firstString(item, "text"); txt != "" && !streamed {
						resMu.Lock()
						lastText.WriteString(txt)
						resMu.Unlock()
						sink.OnAssistantDelta(txt)
					}
				}
				streamed = false
			}
		case "turn/plan/updated":
			if planItems, ok := params["plan"].([]any); ok {
				var todos []protocol.TodoItem
				for idx, raw := range planItems {
					if m, ok := raw.(map[string]any); ok {
						status := firstString(m, "status")
						if status == "inProgress" {
							status = "in_progress"
						}
						todos = append(todos, protocol.TodoItem{
							ID:      fmt.Sprintf("plan-%d", idx+1),
							Content: firstString(m, "step", "text", "content"),
							Status:  status,
						})
					}
				}
				if len(todos) > 0 {
					sink.OnTodos(todos)
				}
			}
		case "account/rateLimits/updated":
			if obs, ok := readCodexRateLimitUsage(params["rateLimits"]); ok {
				observeUsage(sink, obs)
			}
		case "hook/completed":
			for _, p := range codexHookProblems(params) {
				sink.OnNotice("warning", p)
			}
		case "turn/completed":
			if tn, ok := params["turn"].(map[string]any); ok {
				if st := firstString(tn, "status"); st == "failed" {
					if err := codexTurnError(tn["error"]); err != nil {
						signalDone(err)
						return
					}
				}
			}
			signalDone(nil)
		case "error":
			if willRetry, _ := params["willRetry"].(bool); willRetry {
				// Codex retries this request itself; the turn has not failed.
				break
			}
			if em := firstString(params, "message"); em != "" {
				signalDone(errors.New(em))
			} else if err := codexTurnError(params["error"]); err != nil {
				signalDone(err)
			}
		}
	}

	// Notifications are handled in order on the read goroutine; server requests wait on the user, so each replies from its own goroutine.
	app.beginTurn(func(r *stdiorpc.Request) {
		if r.Notif {
			handleNotification(r)
			return
		}
		go handleServerRequest(r)
	})
	turnOver := make(chan struct{})
	defer close(turnOver)
	go func() {
		select {
		case <-conn.Drained():
		case <-turnOver:
			return
		}
		if err := conn.Err(); err != nil {
			signalDone(err)
			return
		}
		signalDone(io.EOF)
	}()
	exitError := func(err error) error {
		return harnessExitReason(ctx, "codex app-server", err, app.cmd, app.wait, conn.Drained(), &app.stderr)
	}

	// 1. Handshake (`initialize` + `initialized`). If this fails, fall back cleanly to `codex exec`. An app-server that stayed has done it.
	if !reused {
		initTimeout := codexStartLimit
		routed := everyAPITool(req.Launch.Command) != ""
		if routed {
			// EveryAPI fetches its model catalog before it starts Codex.
			initTimeout = codexRoutedStartLimit
		}
		initCtx, cancelInit := context.WithTimeout(ctx, initTimeout)
		defer cancelInit()
		if _, err := callRPC(initCtx, "initialize", map[string]any{
			"clientInfo": map[string]any{"name": codexClientName, "version": "0.1.0"},
		}); err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				// It runs, but a loaded computer has not got round to it. `codex exec` would start no faster and could not ask for approval. IsPassingError knows the wording, so the turn is tried again.
				return TurnResult{}, false, fmt.Errorf("Codex did not start: the first request timed out after %s, and this computer may be overloaded", initTimeout)
			}
			return TurnResult{}, true, exitError(err)
		}
		_ = conn.Notify("initialized", nil)
	}
	req.Model = pick.resolve(ctx, callRPC, req.Model)
	resMu.Lock()
	result.Model = pick.picked
	resMu.Unlock()

	// 2. Start or resume thread. Auto keeps default's on-request approvals in the workspace-write sandbox, so approval requests reach Kaji's auto review.
	approvalPolicy := "on-request"
	sandbox := "workspace-write"
	switch mode := req.heldMode(); {
	case mode == "plan":
		sandbox = "read-only"
	case IsFullAccessMode(mode):
		approvalPolicy = "never"
		sandbox = "danger-full-access"
	}

	openThread := func() error {
		threadConfig := codexThreadConfig(req)
		// Kaji MCP servers share the thread "config" object with the profile/provider overrides, so merge them instead of letting one replace the other.
		if mcpConfig := codexMcpConfig(req.McpServers); mcpConfig != nil {
			if threadConfig == nil {
				threadConfig = map[string]any{}
			}
			for k, v := range mcpConfig {
				threadConfig[k] = v
			}
		}
		if len(app.hooks) > 0 {
			if threadConfig == nil {
				threadConfig = map[string]any{}
			}
			if err := trustCodexHooks(ctx, callRPC, req.Cwd, app.hooks, threadConfig); err != nil {
				if err := req.ToolHooks.Missing(sink, "Codex does not call them: "+err.Error()); err != nil {
					return err
				}
			}
		}
		instructions := codexDeveloperInstructions(ctx, callRPC, req)
		var threadRaw json.RawMessage
		var err error
		if req.Resume != nil && req.Resume.ProviderSessionID != "" {
			resumeParams := map[string]any{
				"threadId":       codexThreadID(req.Resume.ProviderSessionID),
				"cwd":            req.Cwd,
				"approvalPolicy": approvalPolicy,
				"sandbox":        sandbox,
			}
			if req.Model != "" {
				resumeParams["model"] = req.Model
			}
			if threadConfig != nil {
				resumeParams["config"] = threadConfig
			}
			if instructions != "" {
				resumeParams["developerInstructions"] = instructions
			}
			if threadRaw, err = callRPC(ctx, "thread/resume", resumeParams); codexLostThread(err) {
				err = &SessionLostError{Message: err.Error()}
			}
		} else {
			params := map[string]any{
				"cwd":            req.Cwd,
				"approvalPolicy": approvalPolicy,
				"sandbox":        sandbox,
			}
			if threadConfig != nil {
				params["config"] = threadConfig
			}
			if req.Model != "" {
				params["model"] = req.Model
			}
			if instructions != "" {
				params["developerInstructions"] = instructions
			}
			if req.TextOnly {
				params["ephemeral"] = true // Codex saves no record of the thread.
			}
			threadRaw, err = callRPC(ctx, "thread/start", params)
		}
		if err != nil {
			return exitError(err)
		}
		var threadResp struct {
			Thread struct {
				ID string `json:"id"`
			} `json:"thread"`
			ThreadID string `json:"threadId"`
		}
		_ = jsonv2.Unmarshal(threadRaw, &threadResp, jsonv2Compat)
		tid := threadResp.Thread.ID
		if tid == "" {
			tid = threadResp.ThreadID
		}
		if tid != "" {
			resMu.Lock()
			threadID = tid
			result.Persistence = &protocol.SessionPersistenceHandle{Provider: "codex", ProviderSessionID: tid}
			resMu.Unlock()
			app.openedThread(tid)
		}
		return nil
	}
	if reused {
		// It has the thread open, with the settings that the turn wants.
		resMu.Lock()
		threadID = app.threadID
		result.Persistence = &protocol.SessionPersistenceHandle{Provider: "codex", ProviderSessionID: threadID}
		resMu.Unlock()
	} else if err := openThread(); err != nil {
		return TurnResult{}, false, err
	}

	if compact != nil {
		res, fallback, err := codexCompactThread(ctx, callRPC, threadID, turnDone, &result, &resMu)
		return res, fallback, exitError(err)
	}

	// 3. Build turn input (text + localImage attachments) and start turn.
	input, removePictures := codexTurnInput(req)
	defer removePictures()
	turnParams := map[string]any{
		"threadId": threadID,
		"input":    input,
	}
	if reused && req.Model != "" {
		turnParams["model"] = req.Model
	}
	if req.ThinkingOption != "" {
		turnParams["effort"] = req.ThinkingOption
	}
	if tier := optionString(req.Options, "service_tier"); tier != "" {
		turnParams["serviceTier"] = tier
	}
	if planMode, set := optionBool(req.Options, "plan_mode"); set {
		if modesRaw, err := callRPC(ctx, "collaborationMode/list", map[string]any{}); err == nil {
			if mode := codexCollaborationMode(modesRaw, planMode, req); mode != nil {
				turnParams["collaborationMode"] = mode
			}
		}
	}
	turnRaw, err := callRPC(ctx, "turn/start", turnParams)
	if err != nil {
		if ctx.Err() != nil {
			// The turn may have begun, and nobody knows its ID to stop it.
			app.close()
		}
		return result, false, exitError(err)
	}
	var turnResp struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	_ = jsonv2.Unmarshal(turnRaw, &turnResp, jsonv2Compat)
	if turnResp.Turn.ID != "" {
		resMu.Lock()
		turnID = turnResp.Turn.ID
		resMu.Unlock()
	}

	// 3b. Forward mid-turn steer messages over JSON-RPC `turn/steer` while the turn is running.
	steerStop, steerDone := make(chan struct{}), make(chan struct{})
	// endSteering returns once no message is on its way any more, so the result names every one that did not arrive.
	endSteering := func() {
		close(steerStop)
		<-steerDone
	}
	undelivered := func(text string) {
		resMu.Lock()
		result.Undelivered = append(result.Undelivered, text)
		resMu.Unlock()
	}
	if req.SteerCh == nil {
		close(steerDone)
	} else {
		go func() {
			defer close(steerDone)
			for {
				select {
				case <-steerStop:
					return
				case <-ctx.Done():
					return
				case steerText, ok := <-req.SteerCh:
					if !ok {
						return
					}
					steerText = strings.TrimSpace(steerText)
					if steerText == "" {
						continue
					}
					resMu.Lock()
					tidCopy, turnCopy := threadID, turnID
					resMu.Unlock()
					if tidCopy == "" {
						undelivered(steerText)
						continue
					}
					steerParams := map[string]any{
						"threadId": tidCopy,
						"input":    []map[string]any{{"type": "text", "text": steerText}},
					}
					if turnCopy != "" {
						steerParams["expectedTurnId"] = turnCopy
					}
					sctx, scancel := context.WithTimeout(ctx, 5*time.Second)
					_, err := callRPC(sctx, "turn/steer", steerParams)
					scancel()
					if err != nil {
						undelivered(steerText)
					}
				}
			}
		}()
	}

	// 4. Wait for turn completion or context cancellation (sending turn/interrupt).
	select {
	case err := <-turnDone:
		endSteering()
		resMu.Lock()
		result.LastText = lastText.String()
		out := result
		resMu.Unlock()
		// A turn that completed was signaled before the output ended, so an app-server that is gone here left its turn unfinished, even one that had begun to answer.
		return out, false, pick.explain(ctx, callRPC, req.Model, exitError(err))
	case <-ctx.Done():
		endSteering()
		resMu.Lock()
		tidCopy, turnCopy := threadID, turnID
		resMu.Unlock()
		if tidCopy != "" && turnCopy != "" {
			intCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_, err := callRPC(intCtx, "turn/interrupt", map[string]any{
				"threadId": tidCopy,
				"turnId":   turnCopy,
			})
			cancel()
			if err != nil {
				// Its turn may go on, so no other one can run in it.
				app.close()
			}
		}
		// The answer comes after everything Codex said before it stopped, so the result is taken only now.
		resMu.Lock()
		result.LastText = lastText.String()
		out := result
		resMu.Unlock()
		return out, false, ctx.Err()
	}
}

// codexTurnInput is the input of a turn: the prompt with the files it names, then its pictures. Pictures sent alone go without a text item, as models refuse an empty one. Call remove once the turn is over: Codex reads the pictures from their files.
func codexTurnInput(req TurnRequest) (input []map[string]any, remove func()) {
	files, prompt, rest, remove := pictureFiles(req.Cwd, req.Prompt, req.Attachments)
	if text := appendAttachmentsToPrompt(prompt, rest); text != "" || len(files) == 0 {
		input = append(input, map[string]any{"type": "text", "text": text})
	}
	for _, f := range files {
		input = append(input, map[string]any{"type": "localImage", "path": f})
	}
	return input, remove
}

// codexDeveloperInstructions returns what a thread is told besides Codex's own instructions, or "" to leave the thread as configured. Kaji's instructions go here and not into baseInstructions, which would replace the ones Codex works by. The parameter replaces developer_instructions from the user's config.toml, so those come first. A resumed thread needs them too: Codex writes them into the conversation again after it compacts it.
func codexDeveloperInstructions(ctx context.Context, call func(context.Context, string, any) (json.RawMessage, error), req TurnRequest) string {
	if strings.TrimSpace(req.SystemPrompt) == "" {
		return ""
	}
	var resp struct {
		Config struct {
			DeveloperInstructions string `json:"developer_instructions"`
		} `json:"config"`
	}
	// An app-server that cannot read its configuration still gets Kaji's instructions.
	if raw, err := call(ctx, "config/read", map[string]any{"cwd": req.Cwd, "includeLayers": false}); err == nil {
		_ = jsonv2.Unmarshal(raw, &resp, jsonv2Compat)
	}
	return strings.TrimSpace(resp.Config.DeveloperInstructions + "\n\n" + req.SystemPrompt)
}

func codexNotifOwned(params json.RawMessage, mu *sync.Mutex, threadID *string) bool {
	r := gjson.GetBytes(params, "threadId")
	if r.Type != gjson.String || r.Str == "" {
		return true
	}
	mu.Lock()
	tid := *threadID
	mu.Unlock()
	return tid == "" || r.Str == tid
}

// extractCodexDelta extracts the "delta" (preferred) or "text" string field from a
// Codex app-server delta notification JSON object via gjson.GetBytes without copying raw.
func extractCodexDelta(raw []byte) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '{' || trimmed[len(trimmed)-1] != '}' {
		return "", false
	}
	if r := gjson.GetBytes(trimmed, "delta"); r.Type == gjson.String && r.Str != "" {
		return r.Str, true
	}
	if r := gjson.GetBytes(trimmed, "text"); r.Type == gjson.String && r.Str != "" {
		return r.Str, true
	}
	return "", gjson.ValidBytes(trimmed)
}

// codexPermissionDecision is Codex's word for a decision. "Always" is sent as a single approval, since Kaji itself remembers it for the session and the user can take it back there.
func codexPermissionDecision(decision protocol.PermissionDecision) string {
	switch decision {
	case protocol.PermissionAllowOnce, protocol.PermissionAllowAlways:
		return "accept"
	default:
		return "decline"
	}
}

func (c *CodexProvider) runExecTurn(ctx context.Context, bin string, prefix []string, req TurnRequest, sink EventSink) (TurnResult, error) {
	args := append(prefix, "exec", "--json")
	args = append(args, codexExecConfigArgs(req)...)
	if req.Model != "" {
		args = append(args, "-m", req.Model)
	}
	if req.ThinkingOption != "" {
		args = append(args, "-c", fmt.Sprintf("model_reasoning_effort=%q", req.ThinkingOption))
	}
	mcpArgs, mcpEnv := codexMcpConfigArgs(req.McpServers)
	args = append(args, mcpArgs...)
	switch mode := req.heldMode(); {
	case mode == "plan":
		args = append(args, "--sandbox", "read-only")
	case IsFullAccessMode(mode):
		args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	}
	files, prompt, nonImageAttachments, removePictures := pictureFiles(req.Cwd, req.Prompt, req.Attachments)
	defer removePictures()
	for _, f := range files {
		args = append(args, "-i", f)
	}
	prompt = appendAttachmentsToPrompt(prompt, nonImageAttachments)
	if prompt == "" {
		// The CLI always sends its prompt argument as text, so pictures sent alone are named in it.
		prompt = appendAttachmentsToPrompt("", req.Attachments)
	}
	if req.SystemPrompt != "" {
		prompt = "<system-instructions>\n" + req.SystemPrompt + "\n</system-instructions>\n\n" + prompt
	}
	if req.Resume != nil && req.Resume.ProviderSessionID != "" {
		args = append(args, "resume", codexThreadID(req.Resume.ProviderSessionID), prompt)
	} else {
		args = append(args, prompt)
	}

	cmd := oneShotCommand(ctx, bin, args...)
	cmd.Dir = req.Cwd
	req.Launch.apply(cmd)
	applyTurnEnv(cmd, req.Env)
	applyTurnEnv(cmd, mcpEnv)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, err
	}
	var stderrBuf lockedBuffer
	cmd.Stderr = &stderrBuf
	applyLaunch(cmd, req)
	if err := cmd.Start(); err != nil {
		return TurnResult{}, fmt.Errorf("start codex: %w", err)
	}
	trackHarness(cmd, req.SessionID)
	defer untrackHarness(cmd)

	var result TurnResult
	seenTools := make(map[string]bool)
	lines := stdiorpc.NewLineReader(stdout)
	var lastText strings.Builder
	// EveryAPI prints a banner on stdout before Codex starts.
	banner := everyAPITool(req.Launch.Command) != ""
	// failure is why the turn failed. lastError only explains an exit: Codex also reports a lost connection that it opens again.
	failure, lastError := "", ""
	for raw := range lines.Lines() {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			continue
		}
		handleCodexExecLine(trimmed, &banner, &result, &lastText, &failure, &lastError, seenTools, req.Pictures, sink)
	}
	result.LastText = lastText.String()
	if readErr := lines.Err(); readErr != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return result, fmt.Errorf("reading codex output: %w", readErr)
	}
	waitErr := waitHarness(cmd)
	if failure != "" && ctx.Err() == nil {
		return result, errors.New(failure)
	}
	if waitErr != nil {
		msg := cmp.Or(lastError, strings.TrimSpace(stderrBuf.String()), waitErr.Error())
		return result, fmt.Errorf("codex exited with error: %s", msg)
	}
	return result, nil
}

func handleCodexExecLine(
	trimmed []byte,
	banner *bool,
	result *TurnResult,
	lastText *strings.Builder,
	failure *string,
	lastError *string,
	seenTools map[string]bool,
	pictures PictureStore,
	sink EventSink,
) {
	if len(trimmed) == 0 || !gjson.ValidBytes(trimmed) || (trimmed[0] != '{' && !bytes.Equal(trimmed, []byte("null"))) {
		if *banner {
			return
		}
		*banner = false
		line := string(trimmed)
		sink.OnAssistantDelta(line + "\n")
		lastText.WriteString(line)
		lastText.WriteByte('\n')
		return
	}
	*banner = false
	if trimmed[0] != '{' {
		return
	}
	if tid := gjson.GetBytes(trimmed, "thread_id"); tid.Type == gjson.String && tid.Str != "" {
		result.Persistence = &protocol.SessionPersistenceHandle{Provider: "codex", ProviderSessionID: strings.Clone(tid.Str)}
	}
	typRes := gjson.GetBytes(trimmed, "type")
	if typRes.Type != gjson.String {
		return
	}
	typ := typRes.Str
	switch typ {
	case "item.completed", "item.updated", "item.started":
		itemRes := gjson.GetBytes(trimmed, "item")
		if !itemRes.IsObject() {
			return
		}
		itypeRes := itemRes.Get("type")
		var itype string
		if itypeRes.Type == gjson.String {
			itype = itypeRes.Str
		}
		switch itype {
		case "reasoning":
			if typ == "item.completed" {
				if txt := itemRes.Get("text"); txt.Type == gjson.String && txt.Str != "" {
					sink.OnReasoningDelta(strings.Clone(txt.Str))
				}
			}
			return
		case "agent_message":
			if typ == "item.completed" {
				if txt := itemRes.Get("text"); txt.Type == gjson.String && txt.Str != "" {
					s := strings.Clone(txt.Str)
					sink.OnAssistantDelta(s)
					lastText.Reset()
					lastText.WriteString(s)
				}
			}
			return
		case "todo_list":
			if items := itemRes.Get("items"); items.IsArray() {
				var todos []protocol.TodoItem
				idx := 0
				items.ForEach(func(_, rawItem gjson.Result) bool {
					if rawItem.IsObject() {
						var txt string
						if t := rawItem.Get("text"); t.Type == gjson.String {
							txt = strings.Clone(t.Str)
						}
						st := "pending"
						if rawItem.Get("completed").Type == gjson.True {
							st = "completed"
						}
						todos = append(todos, protocol.TodoItem{ID: fmt.Sprintf("todo-%d", idx), Content: txt, Status: st})
					}
					idx++
					return true
				})
				if len(todos) > 0 {
					sink.OnTodos(todos)
				}
			}
			return
		}
		var item map[string]any
		if jsonv2.Unmarshal([]byte(itemRes.Raw), &item, jsonv2Compat) != nil || item == nil {
			return
		}
		id, _ := item["id"].(string)
		if name, status, detail, ok := codexToolItem(item); ok {
			if typ == "item.completed" {
				detail.Pictures = pictures.keepCodex(item)
			}
			if !seenTools[id] {
				seenTools[id] = true
				sink.OnToolCallStart(id, name, detail)
			}
			if typ == "item.completed" {
				sink.OnToolCallUpdate(id, status, detail)
			}
		}
	case "error":
		if msg := gjson.GetBytes(trimmed, "message"); msg.Type == gjson.String {
			*lastError = strings.Clone(msg.Str)
		}
	case "turn.failed":
		var causeMsg string
		if msg := gjson.GetBytes(trimmed, "error.message"); msg.Type == gjson.String {
			causeMsg = strings.Clone(msg.Str)
		}
		*failure = cmp.Or(causeMsg, *lastError, "Codex could not finish the turn")
	case "turn.completed":
		if u := gjson.GetBytes(trimmed, "usage"); u.IsObject() {
			var usage protocol.SessionUsage
			var cached float64
			var inputVal float64
			var hasInput bool
			u.ForEach(func(k, v gjson.Result) bool {
				if v.Type != gjson.Number {
					return true
				}
				switch k.Str {
				case "cached_input_tokens":
					cached = v.Num
				case "input_tokens":
					inputVal = v.Num
					hasInput = true
				case "output_tokens":
					usage.OutputTokens = int(v.Num)
				}
				return true
			})
			usage.CachedInputTokens = int(cached)
			if hasInput {
				usage.InputTokens = max(0, int(inputVal-cached))
			}
			result.Usage = &usage
			sink.OnUsage(usage)
		}
	}
}

// codexClientName is how Kaji introduces itself to Codex, which notes it in the files of the threads it starts.
const codexClientName = "kaji"

func (c *CodexProvider) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	root, err := codexSessionsDir(c.conf.Env)
	if err != nil {
		return nil, err
	}
	var files []pastSessionFile
	seen := map[string]bool{}
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		// While Codex packs or unpacks a file, both can be there.
		name, ok := codexRolloutName(d.Name())
		if !ok || seen[name] {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		seen[name] = true
		files = append(files, pastSessionFile{path, codexThreadID(name), info.ModTime()})
		return nil
	})
	return newestPastSessions(files, func(f pastSessionFile) (protocol.ProviderSessionSummary, bool) {
		dir, title, byKaji := readCodexSessionMeta(f.path)
		if byKaji || dir != "" && !sameFolder(dir, cwd) {
			return protocol.ProviderSessionSummary{}, false
		}
		return protocol.ProviderSessionSummary{Provider: "codex", Cwd: dir, Title: cmp.Or(title, "Codex "+f.id[:min(14, len(f.id))])}, true
	}), nil
}

// withoutExtendedPrefix drops the prefix \\?\ with which Codex can write a folder on Windows, so that it is the same folder as the workspace's.
func withoutExtendedPrefix(dir string) string {
	if share, ok := strings.CutPrefix(dir, `\\?\UNC\`); ok {
		return `\\` + share
	}
	return strings.TrimPrefix(dir, `\\?\`)
}

// codexAutoAcceptElicitation reports whether Codex may accept an MCP server elicitation without prompting the user. Kaji's own server is no exception: its tools reach terminals, other sessions and pull requests, so the session manager decides about each by its name.
func codexAutoAcceptElicitation(req TurnRequest) bool {
	return !req.ReadOnly && IsFullAccessMode(req.heldMode())
}

// codexToolQuestion is how Codex asks whether an MCP server may run a tool. The tool has no field of its own there.
var codexToolQuestion = regexp.MustCompile(`^Allow the .+ MCP server to run tool "([A-Za-z0-9_-]+)"\?$`)

// codexElicitationTool names what an MCP server asks for. A tool of the server "kaji" gets the name it has with other agents, which the rules for Kaji's own tools go by; they check that the server really is the daemon's.
func codexElicitationTool(serverName string, params map[string]any) string {
	meta, _ := params["_meta"].(map[string]any)
	if serverName == "kaji" && firstString(meta, "codex_approval_kind") == "mcp_tool_call" {
		if m := codexToolQuestion.FindStringSubmatch(firstString(params, "message")); m != nil {
			return "mcp__kaji__" + m[1]
		}
	}
	return "CodexMcpElicitation"
}

// isCodexApprovalQuestionID reports whether a Codex requestUserInput question ID is an MCP or tool call approval prompt rather than a normal user question.
func isCodexApprovalQuestionID(qid string) bool {
	low := strings.ToLower(strings.TrimSpace(qid))
	return strings.HasPrefix(low, "mcp_tool_call_approval") ||
		(strings.Contains(low, "approval") && (strings.Contains(low, "mcp") || strings.Contains(low, "tool")))
}

// codexAutoApproveMCPQuestions auto-approves Codex's MCP and tool approval prompts in full-access mode.
// Returns false if any question is not an approval prompt or lacks an affirmative approval option.
func codexAutoApproveMCPQuestions(qIDs []string, questions []protocol.SessionQuestionItem) (map[string]any, bool) {
	if len(qIDs) == 0 || len(qIDs) != len(questions) {
		return nil, false
	}
	answers := make(map[string]any, len(qIDs))
	for i, qid := range qIDs {
		if !isCodexApprovalQuestionID(qid) {
			return nil, false
		}
		chosen := pickCodexApprovalOption(questions[i].Options)
		if chosen == "" {
			return nil, false
		}
		answers[qid] = map[string]any{"answers": []string{chosen}}
	}
	return answers, true
}

func pickCodexApprovalOption(options []protocol.SessionQuestionOption) string {
	tokenize := func(label string) []string {
		low := strings.NewReplacer("\u2019", "'", "\u2018", "'").Replace(strings.ToLower(strings.TrimSpace(label)))
		return strings.FieldsFunc(low, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\''
		})
	}
	isNegative := func(tokens []string) bool {
		for _, tok := range tokens {
			if strings.HasSuffix(tok, "n't") {
				return true
			}
			switch tok {
			case "no", "not", "never", "dont", "cant", "wont",
				"deny", "denied", "cancel", "canceled", "cancelled",
				"reject", "rejected", "decline", "declined",
				"abort", "aborted", "refuse", "refused",
				"block", "blocked", "skip", "skipped",
				"stop", "dismiss", "disallow", "disallowed",
				"forbid", "forbidden", "disable", "disabled",
				"prohibit", "prohibited", "unapproved":
				return true
			}
		}
		return false
	}
	isAffirmative := func(tokens []string) bool {
		if len(tokens) == 0 || isNegative(tokens) {
			return false
		}
		for _, tok := range tokens {
			switch tok {
			case "approve", "approved", "allow", "allowed",
				"accept", "accepted", "yes", "always",
				"permit", "permitted", "once", "run",
				"continue", "proceed":
				return true
			}
		}
		return false
	}
	fallback := ""
	for _, opt := range options {
		tokens := tokenize(opt.Label)
		if !isAffirmative(tokens) {
			continue
		}
		if slices.Contains(tokens, "once") || slices.Contains(tokens, "session") || slices.Contains(tokens, "this") {
			return opt.Label
		}
		if fallback == "" {
			fallback = opt.Label
		}
	}
	return fallback
}
