//go:build !js

package providers

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/daemon/agents/usage"
	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const claudeDeprecatedAdvisorEnv = "CLAUDE_CODE_ENABLE_DEPRECATED_ADVISOR"

// ClaudeProvider invokes the local `claude` CLI in stream-json mode and scans ~/.claude/projects sessions.
type ClaudeProvider struct {
	conf     protocol.ProviderUserConf
	sessions claudeSessionStore
}

func NewClaudeProvider(conf protocol.ProviderUserConf) *ClaudeProvider {
	return &ClaudeProvider{conf: conf}
}

func (c *ClaudeProvider) ID() string { return "claude" }

func (c *ClaudeProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsSessionListing:     true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
		SupportsRewindConversation: true,
		SupportsCompaction:         true,
	}
}

func (c *ClaudeProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	bin, ok := lookupBinary(c.conf.BinaryPath, "claude")
	status, version, problem := installed(ctx, bin, ok, expandHome(c.conf.Env["PATH"]))
	return protocol.ProviderSnapshotEntry{
		Provider:       "claude",
		Label:          "Claude Code",
		Description:    "Anthropic Claude Code CLI agent",
		DocsURL:        "https://docs.anthropic.com/en/docs/claude-code",
		InstallCommand: "npm install -g @anthropic-ai/claude-code",
		Source:         "builtin",
		Status:         status,
		Enabled:        true,
		BinaryPath:     bin,
		Version:        version,
		Error:          problem,
		FetchedAt:      nowISO(),
		DefaultModeID:  "default",
		Modes:          defaultModes(),
		Models:         claudeAliasModels(),
		Controls:       claudeControls(),
	}
}

func (c *ClaudeProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	bin, prefix, ok := req.Launch.resolve(c.conf.BinaryPath, "claude")
	if !ok {
		return TurnResult{}, errors.New("claude CLI not found on PATH; install Claude Code or choose another provider")
	}

	if req.AskPermission != nil || req.AskQuestion != nil {
		// Interactive turns run on a long-lived per-agent process so background shells and backgrounded subagents survive the turn.
		// A session can exit or idle out between acquire and the turn starting; acquire a fresh one once in that case.
		for attempt := 0; ; attempt++ {
			sess, err := c.acquireSession(bin, prefix, req)
			if err != nil {
				return TurnResult{}, err
			}
			if !strings.HasPrefix(req.Prompt, "/") {
				// A command has to stand first, so the turn after it is told.
				req.Prompt = EndedWorkNote(c.sessions.takeEnded(req.SessionID)) + req.Prompt
			}
			res, err := sess.runTurn(ctx, req, sink)
			if errors.Is(err, errClaudeSessionGone) && attempt == 0 {
				continue
			}
			return res, err
		}
	}
	return c.runOneShotStreamJSON(ctx, bin, prefix, req, sink)
}

func (c *ClaudeProvider) runOneShotStreamJSON(ctx context.Context, bin string, prefix []string, req TurnRequest, sink EventSink) (TurnResult, error) {
	prompt := appendAttachmentsToPrompt(req.Prompt, req.Attachments)
	args := append(prefix, "-p", prompt, "--output-format", "stream-json", "--verbose")
	args = append(args, claudeOptionArgs(req)...)
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if req.ThinkingOption != "" {
		args = append(args, "--effort", req.ThinkingOption)
	}
	if req.SystemPrompt != "" {
		args = append(args, "--append-system-prompt", req.SystemPrompt)
	}
	args = append(args, addDirArgs(req.ExtraDirs)...)
	if req.Resume != nil && req.Resume.ProviderSessionID != "" {
		args = append(args, "--resume", req.Resume.ProviderSessionID)
	}
	if len(req.McpServers) > 0 {
		if tmpFile, err := writeTempMCPConfig(req.McpServers); err == nil {
			defer os.Remove(tmpFile)
			args = append(args, "--mcp-config", tmpFile)
		}
	}
	args = append(args, claudeModeArgs(req)...)

	cmd := oneShotCommand(ctx, bin, args...)
	cmd.Dir = req.Cwd
	applyClaudeDeprecatedAdvisorDefault(cmd)
	req.Launch.apply(cmd)
	applyTurnEnv(cmd, req.Env)
	applyClaudeText(cmd, req)
	applyLaunch(cmd, req)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, err
	}
	var stderrBuf lockedBuffer
	cmd.Stderr = &stderrBuf

	counter := newClaudeCost(req)
	if err := cmd.Start(); err != nil {
		return TurnResult{}, fmt.Errorf("start claude: %w", err)
	}
	trackHarness(cmd, req.SessionID)
	defer untrackHarness(cmd)

	var result TurnResult
	var lastText strings.Builder
	// failure is what an error result says; Claude Code then exits without a word on stderr.
	failure, failed := "", false
	for raw := range stdiorpc.NewLineReader(stdout).Lines() {
		line := bytes.TrimSpace(raw)
		if len(line) == 0 {
			continue
		}
		var ev map[string]any
		if err := jsonv2.Unmarshal(line, &ev, jsonv2Compat); err != nil {
			continue
		}
		if sid, _ := ev["session_id"].(string); sid != "" {
			result.Persistence = &protocol.SessionPersistenceHandle{Provider: "claude", ProviderSessionID: sid}
		}
		typ, _ := ev["type"].(string)
		switch typ {
		case "rate_limit_event":
			// Claude Code reports account utilization once per query after its first API response; it is the only usage a turn reports without spending the usage endpoint's rate limit.
			observeUsage(sink, usage.Observation{Provider: "claude", Windows: readClaudeRateLimitUsage(ev["rate_limit_info"])})
		case "assistant":
			msg, _ := ev["message"].(map[string]any)
			content, _ := msg["content"].([]any)
			for _, blockAny := range content {
				block, _ := blockAny.(map[string]any)
				btype, _ := block["type"].(string)
				switch btype {
				case "thinking":
					if t, _ := block["thinking"].(string); t != "" {
						sink.OnReasoningDelta(t)
					}
				case "text":
					if t, _ := block["text"].(string); t != "" {
						sink.OnAssistantDelta(t)
						lastText.WriteString(t)
					}
				case "tool_use":
					id, _ := block["id"].(string)
					name, _ := block["name"].(string)
					input, _ := block["input"].(map[string]any)
					sink.OnToolCallStart(id, name, normalizeToolDetail(name, input))
				}
			}
		case "user":
			msg, _ := ev["message"].(map[string]any)
			content, _ := msg["content"].([]any)
			for _, blockAny := range content {
				block, _ := blockAny.(map[string]any)
				if block["type"] == "tool_result" {
					callID, _ := block["tool_use_id"].(string)
					isErr, _ := block["is_error"].(bool)
					outText := stringifyToolContent(block["content"])
					status := protocol.ToolCallCompleted
					if isErr {
						status = protocol.ToolCallFailed
					}
					sink.OnToolCallUpdate(callID, status, &protocol.ToolCallDetail{
						Type:     protocol.ToolDetailPlainText,
						Output:   outText,
						Pictures: req.Pictures.keep(block["content"]),
					})
				}
			}
		case "result":
			if failed, _ = ev["is_error"].(bool); failed {
				failure, _ = ev["result"].(string)
			}
			if cost, ok := ev["total_cost_usd"].(float64); ok {
				u := protocol.SessionUsage{TotalCostUSD: counter.total(cost)}
				claudeResultUsage(ev, &u)
				result.Usage = &u
				sink.OnUsage(u)
			}
		}
	}

	result.LastText = lastText.String()
	if err := waitHarness(cmd); err != nil {
		msg := cmp.Or(strings.TrimSpace(stderrBuf.String()), strings.TrimSpace(failure), err.Error())
		return result, claudeExitError(msg)
	}
	if failed {
		return result, errors.New(cmp.Or(strings.TrimSpace(failure), "Claude Code did not finish the turn"))
	}
	return result, nil
}

// applyClaudeDeprecatedAdvisorDefault keeps the advisor working that Claude Code has turned off by default since 2.1.353. Older releases do not know the variable, so their version need not be asked for: that starts the whole program once more before each turn. It runs before the environments of the profile and the turn are applied, so explicit values win.
func applyClaudeDeprecatedAdvisorDefault(cmd *exec.Cmd) {
	if _, present := os.LookupEnv(claudeDeprecatedAdvisorEnv); present {
		return
	}
	if cmd.Env == nil {
		cmd.Env = childenv.Environ()
	}
	cmd.Env = append(cmd.Env, claudeDeprecatedAdvisorEnv+"=1")
}

// claudeRootHint names the ways past Claude Code's refusal to skip permissions as root. Kaji does not set IS_SANDBOX itself: only the user knows whether the machine is disposable.
const claudeRootHint = "Run the daemon as a non-root user or, in a disposable VM only, set IS_SANDBOX=1: `kaji run --env IS_SANDBOX=1` for one session, or `env` under `providers.claude` in config.yaml and `kaji daemon reload` for all."

// claudeEUID is the user that Claude Code will run as; tests replace it.
var claudeEUID = os.Geteuid

// claudeRefusesFullAccess reports whether Claude Code would refuse to skip permissions in this turn, as it does for root outside a sandbox. The last environment that names IS_SANDBOX counts, in the order in which they are applied to the process.
func claudeRefusesFullAccess(req TurnRequest) bool {
	if claudeEUID() != 0 {
		return false
	}
	sandbox := os.Getenv("IS_SANDBOX")
	for _, env := range []map[string]string{req.Launch.Env, req.Env, req.LaunchEnv} {
		if v, ok := env["IS_SANDBOX"]; ok {
			sandbox = v
		}
	}
	return sandbox == ""
}

// claudeExitError reports a Claude process that ended with msg, adding what to do when it refused full access because it runs as root. A refused --resume is a SessionLostError.
func claudeExitError(msg string) error {
	if strings.Contains(msg, claudeSessionMissing) {
		return &SessionLostError{Message: msg}
	}
	if strings.Contains(msg, "--dangerously-skip-permissions") && strings.Contains(msg, "root") {
		return fmt.Errorf("claude exited with error: %s. %s", strings.TrimRight(msg, "."), claudeRootHint)
	}
	return fmt.Errorf("claude exited with error: %s", msg)
}

// claudeAnswers returns the answers to a form as Claude Code looks them up: by the text of the question, while Kaji names a question by its header when it has one. Anything it finds nothing for reads as not answered. Text beside the form goes to the first question.
func claudeAnswers(items []protocol.SessionQuestionItem, given map[string]string) (answers map[string]string, annotations map[string]any) {
	answers = map[string]string{}
	for _, q := range items {
		if text, ok := given[cmp.Or(q.Header, q.Question)]; ok {
			answers[q.Question] = text
		} else if text, ok := given[q.Question]; ok {
			answers[q.Question] = text
		}
	}
	note := questionNote(items, given)
	if note == "" || len(items) == 0 {
		return answers, nil
	}
	first := items[0].Question
	if answers[first] == "" {
		answers[first] = note
		return answers, nil
	}
	return answers, map[string]any{first: map[string]any{"notes": note}}
}

// handleClaudeControlTool answers Claude Code's bidirectional stream-json control protocol (--permission-prompt-tool stdio): live permission approval, AskUserQuestion forms, and ExitPlanMode plan approval cards.
func (c *ClaudeProvider) handleClaudeControlTool(
	ctx context.Context,
	reqID, toolName string,
	input map[string]any,
	req TurnRequest,
	writeLine func(any),
) {
	replyAllow := func(updatedInput map[string]any) {
		if updatedInput == nil {
			updatedInput = input
		}
		writeLine(map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": reqID,
				"response": map[string]any{
					"behavior":     "allow",
					"updatedInput": updatedInput,
				},
			},
		})
	}
	replyDenyWith := func(reason string, interrupt bool) {
		resp := map[string]any{
			"behavior": "deny",
			"message":  reason,
		}
		if interrupt {
			resp["interrupt"] = true
		}
		writeLine(map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": reqID,
				"response":   resp,
			},
		})
	}
	replyDeny := func(reason string) { replyDenyWith(reason, false) }

	// Structured AskUserQuestion -> QuestionFormCard
	if toolName == "AskUserQuestion" && req.AskQuestion != nil {
		var items []protocol.SessionQuestionItem
		if rawQs, ok := input["questions"].([]any); ok {
			for _, rq := range rawQs {
				m, _ := rq.(map[string]any)
				qi := protocol.SessionQuestionItem{
					Header:      firstString(m, "header"),
					Question:    firstString(m, "question"),
					MultiSelect: boolField(m, "multiSelect"),
				}
				if opts, ok := m["options"].([]any); ok {
					for _, ro := range opts {
						om, _ := ro.(map[string]any)
						qi.Options = append(qi.Options, protocol.SessionQuestionOption{
							Label:       firstString(om, "label"),
							Description: firstString(om, "description"),
						})
					}
				}
				items = append(items, qi)
			}
		}
		ans, err := req.AskQuestion(ctx, protocol.SessionQuestionRequest{
			SessionID: req.SessionID,
			Kind:      "question",
			Title:     "Claude needs your input",
			Open:      true,
			Questions: answeredApart(items),
		})
		if err != nil {
			replyDeny("User canceled question")
			return
		}
		if ans.Declined() {
			replyDeny(declinedAnswer(ans))
			return
		}
		updated := make(map[string]any, len(input)+1)
		for k, v := range input {
			updated[k] = v
		}
		answers, notes := claudeAnswers(items, ans.Answers)
		updated["answers"] = answers
		if notes != nil {
			updated["annotations"] = notes
		}
		replyAllow(updated)
		return
	}

	// ExitPlanMode -> PlanApprovalCard
	if toolName == "ExitPlanMode" && req.AskQuestion != nil {
		planText := firstString(input, "plan", "summary")
		ans, err := req.AskQuestion(ctx, protocol.SessionQuestionRequest{
			SessionID: req.SessionID,
			Kind:      "plan",
			Title:     "Review & Approve Plan",
			PlanText:  planText,
		})
		if err != nil || !ans.Approved {
			fb := strings.TrimSpace(ans.Feedback)
			if fb == "" {
				fb = "User requested plan changes"
			}
			replyDeny(fb)
			return
		}
		replyAllow(input)
		return
	}

	// Standard tool permission check
	if !IsFullAccessMode(req.heldMode()) && (req.AskPermission != nil || req.AskPermissionResponse != nil) {
		resp, err := req.AskPermissionDetailed(ctx, protocol.SessionPermissionRequest{
			ID:          reqID,
			SessionID:   req.SessionID,
			ToolName:    toolName,
			Title:       toolName,
			Command:     firstString(input, "command"),
			FilePath:    firstString(input, "file_path", "path"),
			Description: firstString(input, "description", "command", "file_path"),
			Input:       input,
			Whole:       wholeCall(toolName, input),
		})
		if err != nil || resp.Decision == protocol.PermissionDeny {
			reason := strings.TrimSpace(resp.Message)
			if reason == "" {
				reason = "Permission denied by user"
			}
			replyDenyWith(reason, resp.Interrupt)
			return
		}
		if len(resp.UpdatedInput) > 0 {
			replyAllow(resp.UpdatedInput)
			return
		}
	}
	replyAllow(input)
}

func boolField(m map[string]any, key string) bool {
	v, _ := m[key].(bool)
	return v
}

func (c *ClaudeProvider) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	dir, err := configDir("claude", ".claude", c.conf.Env)
	if err != nil {
		return nil, err
	}
	root := filepath.Join(dir, "projects")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, nil
	}
	var files []pastSessionFile
	for _, dir := range entries {
		if !dir.IsDir() {
			continue
		}
		list, err := os.ReadDir(filepath.Join(root, dir.Name()))
		if err != nil {
			continue
		}
		for _, f := range list {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".jsonl") {
				continue
			}
			if info, err := f.Info(); err == nil {
				files = append(files, pastSessionFile{filepath.Join(root, dir.Name(), f.Name()), strings.TrimSuffix(f.Name(), ".jsonl"), info.ModTime()})
			}
		}
	}
	return newestPastSessions(files, func(f pastSessionFile) (protocol.ProviderSessionSummary, bool) {
		dir, title, notTheirs := readClaudeSessionMeta(f.path)
		if dir == "" {
			dir = strings.ReplaceAll(filepath.Base(filepath.Dir(f.path)), "-", string(filepath.Separator))
		}
		if notTheirs || !sameFolder(dir, cwd) {
			return protocol.ProviderSessionSummary{}, false
		}
		return protocol.ProviderSessionSummary{Provider: "claude", Cwd: dir, Title: cmp.Or(title, "Claude session "+f.id[:min(8, len(f.id))])}, true
	}), nil
}

// sessionTitle shortens the first prompt of a session to a title.
func sessionTitle(prompt string) string {
	if len(prompt) <= 72 {
		return prompt
	}
	count := 0
	for idx := range prompt {
		if count == 72 {
			return prompt[:idx] + "…"
		}
		count++
	}
	return prompt
}

// readClaudeSessionMeta reads where a transcript's session runs and what it is about: the name the user gave it or else what they asked first. notTheirs is set for a session run through the SDK or `claude -p`, as Kaji does, and for a file in which nobody said anything.
func readClaudeSessionMeta(path string) (cwd, title string, notTheirs bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", false
	}
	defer f.Close()
	lines, said := 0, false
	// A picture in the first message makes a line of megabytes.
	for line := range stdiorpc.NewLineReader(f).Lines() {
		if lines++; lines > pastSessionHeadLines {
			return cwd, title, false
		}
		if !gjson.ValidBytes(line) {
			continue
		}
		root := gjson.ParseBytes(line)
		if !root.IsObject() {
			continue
		}
		var (
			rowType, rowCwd, entrypoint, customTitle string
			isMeta, isSidechain, isCompactSummary    bool
			hasMsg                                   bool
			msgContent                               gjson.Result
		)
		root.ForEach(func(k, v gjson.Result) bool {
			switch k.Str {
			case "entrypoint":
				if v.Type == gjson.String {
					entrypoint = v.Str
				}
			case "cwd":
				if v.Type == gjson.String {
					rowCwd = v.Str
				}
			case "type":
				if v.Type == gjson.String {
					rowType = v.Str
				}
			case "customTitle":
				if v.Type == gjson.String {
					customTitle = v.Str
				}
			case "isMeta":
				isMeta = v.Type == gjson.True
			case "isSidechain":
				isSidechain = v.Type == gjson.True
			case "isCompactSummary":
				isCompactSummary = v.Type == gjson.True
			case "message":
				if v.IsObject() {
					hasMsg = true
					if title == "" {
						msgContent = v.Get("content")
					}
				}
			}
			return true
		})
		if strings.HasPrefix(entrypoint, "sdk-") {
			return "", "", true
		}
		if cwd == "" && rowCwd != "" {
			cwd = strings.Clone(rowCwd)
		}
		said = said || hasMsg && (rowType == "user" || rowType == "assistant")
		switch {
		case title != "":
		case rowType == "custom-title":
			title = strings.Clone(firstAsk(customTitle))
		case rowType == "user" && !isMeta && !isSidechain && !isCompactSummary && hasMsg:
			title = strings.Clone(firstAsk(extractTextBlocksResult(msgContent, false)))
		}
		if said && cwd != "" && title != "" {
			break
		}
	}
	return cwd, title, !said
}

func containsFoldASCII(s, lower string) bool {
	n := len(lower)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	first := lower[0]
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c == first && strings.EqualFold(s[i:i+n], lower) {
			return true
		}
	}
	return false
}

func normalizeToolDetail(name string, input map[string]any) *protocol.ToolCallDetail {
	d := &protocol.ToolCallDetail{RawInput: input}
	switch name {
	case "Task", "task", "Agent", "agent":
		d.Type = protocol.ToolDetailSubAgent
		d.Description = firstString(input, "description")
		d.Content = firstString(input, "prompt")
		return d
	case "Bash", "bash", "shell", "Shell":
		d.Type = protocol.ToolDetailShell
		d.Command, _ = input["command"].(string)
		d.Description, _ = input["description"].(string)
		return d
	case "Read", "read":
		d.Type = protocol.ToolDetailRead
		d.FilePath = firstString(input, "file_path", "path")
		return d
	case "Edit", "edit":
		d.Type = protocol.ToolDetailEdit
		d.FilePath = firstString(input, "file_path", "path")
		d.OldString, _ = input["old_string"].(string)
		d.NewString, _ = input["new_string"].(string)
		return d
	case "Write", "write":
		d.Type = protocol.ToolDetailWrite
		d.FilePath = firstString(input, "file_path", "path")
		d.Content, _ = input["content"].(string)
		return d
	case "Grep", "grep", "Glob", "glob", "WebSearch":
		d.Type = protocol.ToolDetailSearch
		d.Query = firstString(input, "pattern", "query")
		d.FilePath = firstString(input, "path")
		return d
	case "WebFetch":
		d.Type = protocol.ToolDetailFetch
		d.URL = firstString(input, "url", "query")
		return d
	}
	switch {
	case strings.EqualFold(name, "task") || strings.EqualFold(name, "agent"):
		// Claude's Task/Agent tool and OpenCode's task tool launch a provider subagent; the caller fills SubAgentID with the tool call id.
		d.Type = protocol.ToolDetailSubAgent
		d.Description = firstString(input, "description")
		d.Content = firstString(input, "prompt")
	case containsFoldASCII(name, "bash") || containsFoldASCII(name, "shell") || containsFoldASCII(name, "exec") || containsFoldASCII(name, "command"):
		d.Type = protocol.ToolDetailShell
		d.Command, _ = input["command"].(string)
		d.Description, _ = input["description"].(string)
	case containsFoldASCII(name, "read") || containsFoldASCII(name, "view"):
		d.Type = protocol.ToolDetailRead
		d.FilePath = firstString(input, "file_path", "path")
	case containsFoldASCII(name, "edit") || containsFoldASCII(name, "replace"):
		d.Type = protocol.ToolDetailEdit
		d.FilePath = firstString(input, "file_path", "path")
		d.OldString, _ = input["old_string"].(string)
		d.NewString, _ = input["new_string"].(string)
	case containsFoldASCII(name, "write") || containsFoldASCII(name, "create"):
		d.Type = protocol.ToolDetailWrite
		d.FilePath = firstString(input, "file_path", "path")
		d.Content, _ = input["content"].(string)
	case containsFoldASCII(name, "grep") || containsFoldASCII(name, "glob") || containsFoldASCII(name, "search"):
		d.Type = protocol.ToolDetailSearch
		d.Query = firstString(input, "pattern", "query")
		d.FilePath = firstString(input, "path")
	case containsFoldASCII(name, "fetch") || containsFoldASCII(name, "web"):
		d.Type = protocol.ToolDetailFetch
		d.URL = firstString(input, "url", "query")
	default:
		d.Type = protocol.ToolDetailUnknown
	}
	return d
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func stringifyToolContent(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var parts []string
		for _, item := range x {
			if m, ok := item.(map[string]any); ok {
				if t, ok := m["text"].(string); ok {
					parts = append(parts, t)
				}
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		// Pi wraps the blocks in a result with details of its own.
		if content, ok := x["content"].([]any); ok {
			return stringifyToolContent(content)
		}
		b, _ := jsonv2.Marshal(v, jsonv2Compat)
		return string(b)
	default:
		b, _ := jsonv2.Marshal(v, jsonv2Compat)
		return string(b)
	}
}

func writeTempMCPConfig(servers map[string]protocol.McpServerConfig) (string, error) {
	f, err := os.CreateTemp("", "kaji-mcp-*.json")
	if err != nil {
		return "", err
	}
	payload := map[string]any{"mcpServers": servers}
	b, err := jsonv2.Marshal(payload, jsonv2Compat)
	if err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return "", err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
