//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type toolRow struct {
	name   string
	status protocol.ToolCallStatus
	detail protocol.ToolCallDetail
}

// rowSink keeps what a turn's tool rows show.
type rowSink struct {
	*recordingSink
	rows map[string]toolRow
}

func newRowSink() *rowSink {
	return &rowSink{recordingSink: newRecordingSink(), rows: map[string]toolRow{}}
}

func (s *rowSink) OnToolCallStart(callID, name string, detail *protocol.ToolCallDetail) {
	s.rows[callID] = toolRow{name, protocol.ToolCallRunning, *detail}
}

func (s *rowSink) OnToolCallUpdate(callID string, status protocol.ToolCallStatus, detail *protocol.ToolCallDetail) {
	s.rows[callID] = toolRow{s.rows[callID].name, status, *detail}
}

// codexTurn runs a turn on a fake app-server that answers turn/start with events; each later element of replies follows an answer from Kaji.
func runCodexTurn(t *testing.T, sink EventSink, ask func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error), replies ...string) TurnResult {
	t.Helper()
	replies[0] = `{"jsonrpc":"2.0","id":"3","result":{"turn":{"id":"tu"}}}` + "\n" + replies[0]
	replies[len(replies)-1] += "\n" + `{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"tu","status":"completed"}}}`
	bin := exitAfter(t, append([]string{
		`{"jsonrpc":"2.0","id":"1","result":{}}`,
		`{"jsonrpc":"2.0","id":"2","result":{"thread":{"id":"th"}}}`,
	}, replies...), "", 0)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	res, err := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin}).RunTurn(ctx, TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi", AskPermission: ask}, sink)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// The app-server reports the threads of sub-agents on the same connection. They neither end the turn nor speak in it.
func TestCodexSubAgentLeavesTheTurnAlone(t *testing.T) {
	sink := newRowSink()
	res := runCodexTurn(t, sink, nil, `{"method":"thread/started","params":{"thread":{"id":"child","parentThreadId":"th"}}}
{"method":"turn/started","params":{"threadId":"child","turn":{"id":"ctu"}}}
{"method":"item/agentMessage/delta","params":{"threadId":"child","turnId":"ctu","itemId":"cm","delta":"child answer"}}
{"method":"item/completed","params":{"threadId":"child","turnId":"ctu","item":{"type":"commandExecution","id":"cc","command":"ls","status":"completed","exitCode":0}}}
{"method":"turn/completed","params":{"threadId":"child","turn":{"id":"ctu","status":"completed"}}}
{"method":"item/agentMessage/delta","params":{"threadId":"th","turnId":"tu","itemId":"m","delta":"parent answer"}}`)
	if res.LastText != "parent answer" || res.Persistence.ProviderSessionID != "th" || len(sink.rows) != 0 {
		t.Fatalf("text = %q, thread = %+v, rows = %+v", res.LastText, res.Persistence, sink.rows)
	}
}

func TestCodexToolRowsSayWhatHappened(t *testing.T) {
	sink := newRowSink()
	runCodexTurn(t, sink, nil, `{"method":"item/completed","params":{"threadId":"th","item":{"type":"fileChange","id":"edit","status":"completed","changes":[{"path":"/w/a.go","kind":{"type":"add"},"diff":"x"},{"path":"/w/b.go","kind":{"type":"update","move_path":"/w/c.go"},"diff":"x"}]}}}
{"method":"item/completed","params":{"threadId":"th","item":{"type":"fileChange","id":"refused","status":"declined","changes":[{"path":"/w/a.go","kind":{"type":"add"},"diff":"x"}]}}}
{"method":"item/completed","params":{"threadId":"th","item":{"type":"commandExecution","id":"denied","command":"rm x","status":"declined","exitCode":null}}}
{"method":"item/completed","params":{"threadId":"th","item":{"type":"mcpToolCall","id":"mcp","server":"docs","tool":"find","arguments":{"q":"go"},"status":"completed","result":{"content":[{"type":"text","text":"found"}]},"error":null}}}
{"method":"item/completed","params":{"threadId":"th","item":{"type":"mcpToolCall","id":"mcp-failed","server":"docs","tool":"find","arguments":{},"status":"failed","result":null,"error":{"message":"offline"}}}}
{"method":"item/completed","params":{"threadId":"th","item":{"type":"webSearch","id":"web","query":"golang"}}}
{"method":"item/completed","params":{"threadId":"th","item":{"type":"webSearch","id":"page","query":"https://go.dev/doc","action":{"type":"openPage","url":"https://go.dev/doc"}}}}`)
	for id, want := range map[string]toolRow{
		"edit":       {"edit", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "/w/a.go", Output: "/w/a.go\n/w/b.go\n/w/c.go"}},
		"refused":    {"edit", protocol.ToolCallFailed, protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "/w/a.go"}},
		"denied":     {"shell", protocol.ToolCallFailed, protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "rm x"}},
		"mcp":        {"mcp__docs__find", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, Output: "found"}},
		"mcp-failed": {"mcp__docs__find", protocol.ToolCallFailed, protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, Output: "offline"}},
		"web":        {"web_search", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailSearch, Query: "golang"}},
		"page":       {"web_search", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailFetch, URL: "https://go.dev/doc"}},
	} {
		got := sink.rows[id]
		if got.name != want.name || got.status != want.status || got.detail.Type != want.detail.Type || got.detail.FilePath != want.detail.FilePath || got.detail.Command != want.detail.Command || got.detail.Query != want.detail.Query || got.detail.URL != want.detail.URL || got.detail.Output != want.detail.Output {
			t.Errorf("%s: got %+v, want %+v", id, got, want)
		}
	}
}

// Codex runs each command through the user's shell. The request is about the command, so that the policies for commands know it.
func TestCodexCommandApprovalNamesTheCommand(t *testing.T) {
	const wrapped = `"/bin/bash -lc \u0027git fetch origin\u0027"`
	var asked protocol.SessionPermissionRequest
	sink := newRowSink()
	runCodexTurn(t, sink, func(_ context.Context, r protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		asked = r
		return protocol.PermissionAllowOnce, nil
	}, `{"jsonrpc":"2.0","id":"ask","method":"item/commandExecution/requestApproval","params":{"threadId":"th","turnId":"tu","itemId":"cmd","command":`+wrapped+`}}`,
		`{"method":"item/completed","params":{"threadId":"th","item":{"type":"commandExecution","id":"cmd","command":`+wrapped+`,"status":"completed","exitCode":0}}}`)
	if asked.Command != "git fetch origin" || asked.Title != "Run command: git fetch origin" || firstString(asked.Input, "command") != "/bin/bash -lc 'git fetch origin'" {
		t.Errorf("asked about %q as %q with %v", asked.Command, asked.Title, asked.Input)
	}
	if got := sink.rows["cmd"].detail.Command; got != "git fetch origin" {
		t.Errorf("the conversation has %q", got)
	}
}

func TestCodexScript(t *testing.T) {
	for _, c := range []struct{ sent, want string }{
		{`/bin/bash -lc 'git fetch origin'`, "git fetch origin"},
		{`/usr/bin/zsh -lc "go test ./... | tail -n 3"`, "go test ./... | tail -n 3"},
		{`/bin/bash -lc 'echo '"'"'two words'"'"''`, "echo 'two words'"},
		{`/bin/bash -lc pwd`, "pwd"},
		{`/bin/bash -lc 'echo $(id) > out'`, "echo $(id) > out"},
		{"go test ./...", "go test ./..."},
		// Whatever else runs beside the script stays in sight.
		{`/bin/bash -lc 'git status'; rm -rf x`, ""},
		{`/bin/bash -lc 'git status' > /etc/hosts`, ""},
		{`/bin/bash -lc 'git status' &`, ""},
		{`A=b /bin/bash -lc 'git status'`, ""},
		{`/bin/bash -lc 'git status' extra`, ""},
		{`/bin/bash -lc "git status $(rm -rf x)"`, ""},
		{`/bin/bash -lc "$SCRIPT"`, ""},
		{`/bin/bash --rcfile 'git status'`, ""},
		{`/bin/bash -lc ''`, ""},
		// The agent can name a shell of its own.
		{`/w/bash -lc 'git status'`, ""},
		{`/bin/../w/bash -lc 'git status'`, ""},
		{`bash -lc 'git status'`, ""},
		{`./bash -lc 'git status'`, ""},
		{`/bin/dash -lc 'git status'`, ""},
	} {
		if c.want == "" {
			c.want = c.sent
		}
		if got := codexScript(c.sent); got != c.want {
			t.Errorf("%s = %q, want %q", c.sent, got, c.want)
		}
	}
}

// The approval request of a file change only names the item, whose files were announced before it.
func TestCodexFileApprovalNamesTheFiles(t *testing.T) {
	var asked protocol.SessionPermissionRequest
	runCodexTurn(t, newRowSink(), func(_ context.Context, r protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		asked = r
		return protocol.PermissionDeny, nil
	}, `{"method":"item/started","params":{"threadId":"th","item":{"type":"fileChange","id":"edit","status":"inProgress","changes":[{"path":"/w/a.go","kind":{"type":"update","move_path":"/elsewhere/a.go"},"diff":"x"}]}}}
{"jsonrpc":"2.0","id":"ask","method":"item/fileChange/requestApproval","params":{"threadId":"th","turnId":"tu","itemId":"edit","reason":null,"grantRoot":null}}`,
		`{"method":"item/completed","params":{"threadId":"th","item":{"type":"fileChange","id":"edit","status":"declined","changes":[]}}}`)
	if asked.Whole {
		t.Error("a chat can allow a change that it does not show")
	}
	var paths []string
	changes, _ := asked.Input["changes"].([]any)
	for _, c := range changes {
		m, _ := c.(map[string]any)
		paths = append(paths, firstString(m, "path"))
	}
	if asked.FilePath != "/w/a.go" || !slices.Equal(paths, []string{"/w/a.go", "/elsewhere/a.go"}) {
		t.Fatalf("path = %q, changes = %v", asked.FilePath, paths)
	}
}

// A model that does not stream sends its messages whole, each of them.
func TestCodexMessagesWithoutDeltas(t *testing.T) {
	res := runCodexTurn(t, newRowSink(), nil, `{"method":"item/started","params":{"threadId":"th","item":{"type":"agentMessage","id":"m1","text":""}}}
{"method":"item/agentMessage/delta","params":{"threadId":"th","itemId":"m1","delta":"one."}}
{"method":"item/completed","params":{"threadId":"th","item":{"type":"agentMessage","id":"m1","text":"one."}}}
{"method":"item/started","params":{"threadId":"th","item":{"type":"agentMessage","id":"m2","text":""}}}
{"method":"item/completed","params":{"threadId":"th","item":{"type":"agentMessage","id":"m2","text":"two."}}}`)
	if res.LastText != "one.two." {
		t.Fatalf("text = %q", res.LastText)
	}
}

func TestCodexPlanStatus(t *testing.T) {
	sink := newRowSink()
	runCodexTurn(t, sink, nil, `{"method":"turn/plan/updated","params":{"threadId":"th","turnId":"tu","plan":[{"step":"a","status":"completed"},{"step":"b","status":"inProgress"},{"step":"c","status":"pending"}]}}`)
	var got []string
	for _, td := range sink.todos {
		got = append(got, td.Status)
	}
	if !slices.Equal(got, []string{"completed", "in_progress", "pending"}) {
		t.Fatalf("statuses = %v", got)
	}
}

const codexTestThread = "01a2afeb-ee19-7832-b331-a9b946211d55"

func writeRollout(t *testing.T, body string) (path string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	dir := filepath.Join(home, "sessions", "2026", "12", "26")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(dir, "rollout-2026-12-26T10-00-00-"+codexTestThread+".jsonl")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// packRollout writes the packed form of the rollout file at path, as Codex does with one that was quiet for some days.
func packRollout(t *testing.T, path string) {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	if err := os.WriteFile(path+".zst", enc.EncodeAll(body, nil), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Codex packs the files of threads that were quiet for some days, and unpacks one that is resumed.
func TestCodexSessionsThatArePacked(t *testing.T) {
	long := strings.Repeat("a", 3<<20)
	path := writeRollout(t, `{"type":"session_meta","payload":{"id":"`+codexTestThread+`","cwd":"/w"}}
{"type":"event_msg","payload":{"type":"user_message","message":"hello"}}
{"type":"event_msg","payload":{"type":"agent_message","message":"`+long+`"}}
{"type":"event_msg","payload":{"type":"agent_message","message":"bye"}}
`)
	p := NewCodexProvider(protocol.ProviderUserConf{})
	check := func(state string) {
		t.Helper()
		list, err := p.ListProviderSessions(t.Context(), "/w")
		if err != nil || len(list) != 1 || list[0].ProviderSessionID != codexTestThread || list[0].Cwd != "/w" {
			t.Errorf("%s: sessions = %+v, err = %v", state, list, err)
		}
		if list, err := p.ListProviderSessions(t.Context(), "/elsewhere"); err != nil || len(list) != 0 {
			t.Errorf("%s: sessions of another folder = %+v, err = %v", state, list, err)
		}
		for _, id := range []string{codexTestThread, "rollout-2026-12-26T10-00-00-" + codexTestThread} {
			items, err := p.ReadSessionHistory(t.Context(), id, "/w")
			if err != nil || len(items) != 3 || items[0].Text != "hello" || items[1].Text != long || items[2].Text != "bye" {
				t.Errorf("%s: history of %s has %d items, err = %v", state, id, len(items), err)
			}
		}
	}
	packRollout(t, path)
	check("both forms")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check("packed")
	// The name found a moment ago may be the other one by now.
	if items, err := parseCodexJSONLFile(path); err != nil || len(items) != 3 {
		t.Errorf("%d items under the old name, err = %v", len(items), err)
	}
	if err := os.WriteFile(path+".zst", []byte("no zstd"), 0o600); err != nil {
		t.Fatal(err)
	}
	if items, err := p.ReadSessionHistory(t.Context(), codexTestThread, "/w"); err == nil {
		t.Errorf("a damaged file gave %d items and no error", len(items))
	}
}

// Codex can write a folder on Windows with the prefix \\?\, which is still the workspace's folder.
func TestCodexSessionsOfAWindowsFolder(t *testing.T) {
	for written, folder := range map[string]string{
		`\\\\?\\C:\\work\\demo`:           `C:\work\demo`,
		`\\\\?\\UNC\\server\\share\\demo`: `\\server\share\demo`,
		`C:\\work\\demo`:                  `C:\work\demo`,
		`/work/demo`:                      `/work/demo`,
	} {
		writeRollout(t, `{"type":"session_meta","payload":{"id":"`+codexTestThread+`","cwd":"`+written+`"}}`+"\n")
		list, err := NewCodexProvider(protocol.ProviderUserConf{}).ListProviderSessions(t.Context(), folder)
		if err != nil || len(list) != 1 || list[0].Cwd != folder {
			t.Errorf("sessions of %s: %+v, %v", folder, list, err)
		}
	}
}

// Codex knows a session by its thread id, which its file name only ends with.
func TestCodexSessionsAreListedByThread(t *testing.T) {
	writeRollout(t, `{"type":"session_meta","payload":{"id":"`+codexTestThread+`","cwd":"/w"}}
{"type":"event_msg","payload":{"type":"user_message","message":"hello"}}
`)
	p := NewCodexProvider(protocol.ProviderUserConf{})
	list, err := p.ListProviderSessions(t.Context(), "/w")
	if err != nil || len(list) != 1 || list[0].ProviderSessionID != codexTestThread {
		t.Fatalf("sessions = %+v, err = %v", list, err)
	}
	// Sessions imported by earlier versions kept the file name.
	for _, id := range []string{codexTestThread, "rollout-2026-12-26T10-00-00-" + codexTestThread} {
		items, err := p.ReadSessionHistory(t.Context(), id, "/w")
		if err != nil || len(items) != 1 || items[0].Text != "hello" {
			t.Errorf("history of %s = %+v, err = %v", id, items, err)
		}
	}
}

func TestCodexResumesSessionsStoredByFileName(t *testing.T) {
	log := filepath.Join(t.TempDir(), "resume")
	bin := filepath.Join(t.TempDir(), "agent")
	writeScript(t, bin, `#!/bin/sh
read -r line
echo '{"jsonrpc":"2.0","id":"1","result":{}}'
while read -r line; do case $line in *thread/resume*) break;; esac; done
printf '%s' "$line" > "$RESUME_LOG"
echo '{"jsonrpc":"2.0","id":"2","result":{"thread":{"id":"`+codexTestThread+`"}}}'
read -r line
echo '{"jsonrpc":"2.0","id":"3","result":{"turn":{"id":"tu"}}}'
echo '{"method":"turn/completed","params":{"turn":{"id":"tu","status":"completed"}}}'
read -r line
`)
	req := TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi", Env: map[string]string{"RESUME_LOG": log}, Resume: &protocol.SessionPersistenceHandle{Provider: "codex", ProviderSessionID: "rollout-2026-12-26T10-00-00-" + codexTestThread}}
	if _, err := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin}).RunTurn(t.Context(), req, newRowSink()); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(log)
	if err != nil || !strings.Contains(string(b), `"threadId":"`+codexTestThread+`"`) {
		t.Fatalf("resumed with %s, err = %v", b, err)
	}
}

// historyLines renders an imported conversation, one line per item.
func historyLines(items []protocol.TimelineItem) []string {
	var out []string
	for _, it := range items {
		switch it.Type {
		case protocol.TimelineToolCall:
			out = append(out, strings.TrimSpace(it.ToolName+" "+string(it.ToolStatus)+" "+it.Detail.Command+it.Detail.FilePath+" > "+strings.TrimSpace(it.Detail.Output)))
		default:
			out = append(out, string(it.Type)+": "+it.Text)
		}
	}
	return out
}

func TestCodexHistoryOfEveryFormat(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"items", `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>w</environment_context>"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"fix it"}]}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u","content":[{"type":"text","text":"fix it"}]}}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"Reasoning","id":"r","summary_text":["look first"],"raw_content":[]}}}
{"type":"response_item","payload":{"type":"function_call","call_id":"c1","name":"exec_command","arguments":"{\"cmd\":\"ls\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"a.go"}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"c1","command":["/bin/zsh","-lc","ls"],"aggregated_output":"a.go","exit_code":0,"status":"completed"}}}
{"type":"response_item","payload":{"type":"function_call","call_id":"c3","name":"spawn_agent","arguments":"{\"message\":\"look\"}"}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"c2","command":["/bin/zsh","-lc","false"],"aggregated_output":"","exit_code":1,"status":"failed"}}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"FileChange","id":"e","changes":{"/w/a.go":{"type":"update","unified_diff":"x","move_path":null}},"status":"completed","stdout":"","stderr":""}}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"McpToolCall","id":"m","server":"docs","tool":"find","arguments":{"q":"go"},"status":"completed","result":{"content":[{"type":"text","text":"found"}]}}}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"a","content":[{"type":"Text","text":"done"}]}}}
`, []string{"user_message: fix it", "reasoning: look first", "shell completed ls > a.go", "spawn_agent completed  >", "shell failed false >", "edit completed /w/a.go >", "mcp__docs__find completed  > found", "assistant_message: done"}},
		{"messages twice", `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions for /w"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"run tests"}]}}
{"type":"event_msg","payload":{"type":"user_message","message":"run tests"}}
{"type":"response_item","payload":{"type":"function_call","call_id":"c1","name":"shell","arguments":"{\"command\":[\"bash\",\"-lc\",\"go test\"]}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":[{"type":"input_text","text":"PASS"}]}}
{"type":"event_msg","payload":{"type":"agent_message","message":"all pass"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"all pass"}]}}
`, []string{"user_message: run tests", "shell completed go test > PASS", "assistant_message: all pass"}},
		// The tool event has no id, which says nothing about the messages: they have none either.
		{"tool event without an id", `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"look it up"}]}}
{"type":"response_item","payload":{"type":"reasoning","summary":[{"type":"summary_text","text":"search first"}]}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"WebSearch","query":"go 1.27"}}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"found it"}]}}
`, []string{"user_message: look it up", "reasoning: search first", "web_search completed  >", "assistant_message: found it"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeRollout(t, tc.body)
			items, err := NewCodexProvider(protocol.ProviderUserConf{}).ReadSessionHistory(t.Context(), "rollout-2026-12-26T10-00-00-"+codexTestThread, "")
			if got := historyLines(items); err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("err = %v\n got %s\nwant %s", err, strings.Join(got, "\n     "), strings.Join(tc.want, "\n     "))
			}
		})
	}
}

// A picture or a large tool result makes one very long line, which must not lose the rest of the conversation.
func TestHistoryWithAVeryLongLine(t *testing.T) {
	long := strings.Repeat("a", 9<<20)
	for name, tc := range map[string]struct {
		parse func(string) ([]protocol.TimelineItem, error)
		line  string
	}{
		"claude": {parseClaudeJSONLFile, `{"type":"user","message":{"role":"user","content":"%s"}}`},
		"codex":  {parseCodexJSONLFile, `{"type":"event_msg","payload":{"type":"user_message","message":"%s"}}`},
		"pi":     {parsePiJSONLFile, `{"type":"message","message":{"role":"user","content":"%s"}}`},
	} {
		path := filepath.Join(t.TempDir(), "s.jsonl")
		if err := os.WriteFile(path, []byte(strings.Replace(tc.line, "%s", long, 1)+"\n"+strings.Replace(tc.line, "%s", "next", 1)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if items, err := tc.parse(path); err != nil || len(items) != 2 || items[1].Text != "next" {
			t.Errorf("%s: %d items, err = %v", name, len(items), err)
		}
	}
}

// Claude Code keeps notes to itself, compaction summaries and what sub-agents said in the same transcript. Of a compaction the line stays, with its summary folded.
func TestClaudeHistoryLeavesOutWhatNobodySaid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	body := `{"type":"user","isMeta":true,"message":{"role":"user","content":"Caveat: local commands"}}
{"type":"user","message":{"role":"user","content":"hello"}}
{"type":"api-request-blob","message":{"role":"user","content":[{"type":"text","text":"<system-reminder>x</system-reminder>hello"}]}}
{"type":"assistant","isSidechain":true,"message":{"role":"assistant","content":[{"type":"text","text":"sub-agent"}]}}
{"type":"user","isCompactSummary":true,"message":{"role":"user","content":"This session is being continued"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"hi"}]}}
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	items, err := parseClaudeJSONLFile(path)
	if got := historyLines(items); err != nil || !slices.Equal(got, []string{"user_message: hello", "compaction: ", "assistant_message: hi"}) {
		t.Fatalf("history = %q, err = %v", got, err)
	}
}

// A title is cut between characters, not inside one.
func TestSessionTitlesStayReadable(t *testing.T) {
	prompt := strings.Repeat("日本語", 30)
	want := strings.Repeat("日本語", 24) + "…"
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"user","cwd":"/w","message":{"role":"user","content":"`+prompt+`"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, title, _ := readClaudeSessionMeta(path); title != want {
		t.Errorf("claude title = %q", title)
	}
	if _, title := readPiSessionMeta(path); title != want {
		t.Errorf("pi title = %q", title)
	}
}

type mcpSink struct {
	*recordingSink
	failed map[string]string
}

func (s *mcpSink) OnSessionInfo(info SessionInfo) { maps.Copy(s.failed, info.McpFailed) }

// Only the servers Kaji gave the agent count: what is wrong with the agent's own ones is the agent's to say.
func TestAgentsTellWhichMcpServersFailed(t *testing.T) {
	servers := map[string]protocol.McpServerConfig{"docs": {Type: "stdio", Command: "docs"}, "wiki": {Type: "http", URL: "https://example.com"}, "good": {Type: "stdio", Command: "good"}}
	codex := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: exitAfter(t, []string{
		`{"jsonrpc":"2.0","id":"1","result":{}}`,
		`{"method":"mcpServer/startupStatus/updated","params":{"name":"docs","status":"failed","error":"no such file"}}
{"method":"mcpServer/startupStatus/updated","params":{"threadId":"th","name":"good","status":"ready"}}
{"method":"mcpServer/startupStatus/updated","params":{"threadId":"th","name":"theirs","status":"failed","error":"offline"}}
{"jsonrpc":"2.0","id":"2","result":{"thread":{"id":"th"}}}`,
		`{"jsonrpc":"2.0","id":"3","result":{"turn":{"id":"tu"}}}
{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"tu","status":"completed"}}}`,
	}, "", 0)})
	sink := &mcpSink{newRecordingSink(), map[string]string{}}
	if _, err := codex.RunTurn(t.Context(), TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi", McpServers: servers}, sink); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(sink.failed, map[string]string{"docs": "no such file"}) {
		t.Errorf("Codex: %v", sink.failed)
	}

	sink = &mcpSink{newRecordingSink(), map[string]string{}}
	s := &claudeSession{}
	s.turn = &claudeTurn{sink: sink, req: TurnRequest{McpServers: servers}}
	var ev map[string]any
	if err := json.Unmarshal([]byte(`{"type":"system","subtype":"init","mcp_servers":[{"name":"docs","status":"failed"},{"name":"wiki","status":"needs-auth"},{"name":"good","status":"connected"},{"name":"theirs","status":"failed"}]}`), &ev); err != nil {
		t.Fatal(err)
	}
	s.handleSystem(ev)
	if len(sink.failed) != 2 || sink.failed["docs"] == "" || !strings.Contains(sink.failed["wiki"], "kaji mcp login") {
		t.Errorf("Claude Code: %v", sink.failed)
	}
}

func TestCodexAutoApprovesMCPToolCallApprovalInFullAccess(t *testing.T) {
	ans, ok := codexAutoApproveMCPQuestions(
		[]string{"mcp_tool_call_approval_call1"},
		[]protocol.SessionQuestionItem{{
			Header:   "Approve MCP tool?",
			Question: "Allow docs/search?",
			Options:  []protocol.SessionQuestionOption{{Label: "Cancel"}, {Label: "Approve Once"}, {Label: "Approve this session"}},
		}},
	)
	if !ok {
		t.Fatal("expected mcp_tool_call_approval to auto-approve")
	}
	entry, _ := ans["mcp_tool_call_approval_call1"].(map[string]any)
	vals, _ := entry["answers"].([]string)
	if len(vals) != 1 || vals[0] != "Approve Once" {
		t.Fatalf("answers = %#v, want Approve Once", ans)
	}

	// Broader MCP/tool approval question IDs and affirmative option labels (skipping negatives) also auto-approve.
	ans2, ok := codexAutoApproveMCPQuestions(
		[]string{"tool_approval_call2"},
		[]protocol.SessionQuestionItem{{
			Header:   "Approve tool?",
			Question: "Run kaji/list_sessions?",
			Options:  []protocol.SessionQuestionOption{{Label: "Never allow"}, {Label: "Always allow"}, {Label: "Yes, allow once"}},
		}},
	)
	if !ok {
		t.Fatal("expected tool_approval to auto-approve")
	}
	entry2, _ := ans2["tool_approval_call2"].(map[string]any)
	vals2, _ := entry2["answers"].([]string)
	if len(vals2) != 1 || vals2[0] != "Yes, allow once" {
		t.Fatalf("answers = %#v, want Yes, allow once", ans2)
	}

	// Regular user questions must never be auto-answered.
	if _, ok := codexAutoApproveMCPQuestions(
		[]string{"target"},
		[]protocol.SessionQuestionItem{{
			Header:  "Target",
			Options: []protocol.SessionQuestionOption{{Label: "Approve Once"}},
		}},
	); ok {
		t.Fatal("regular question must not auto-approve")
	}

	// Negative phrasings that contain affirmative or preference words must never be picked.
	negCases := []struct {
		name    string
		options []string
		want    string
	}{
		{
			name:    "never allow before always allow",
			options: []string{"Never allow", "Always allow"},
			want:    "Always allow",
		},
		{
			name:    "dont run this tool before run this tool",
			options: []string{"Don't run this tool", "Run this tool"},
			want:    "Run this tool",
		},
		{
			name:    "curly apostrophe and do not and disallow",
			options: []string{"Don\u2019t allow", "Do not allow", "Disallow", "Allow"},
			want:    "Allow",
		},
		{
			name:    "only negative options returns none",
			options: []string{"Never allow", "Don't run this tool", "Do not allow", "Cancel", "No"},
			want:    "",
		},
	}
	for _, tc := range negCases {
		opts := make([]protocol.SessionQuestionOption, len(tc.options))
		for i, lbl := range tc.options {
			opts[i] = protocol.SessionQuestionOption{Label: lbl}
		}
		got := pickCodexApprovalOption(opts)
		if got != tc.want {
			t.Errorf("%s: pickCodexApprovalOption(%v) = %q, want %q", tc.name, tc.options, got, tc.want)
		}
		ans, ok := codexAutoApproveMCPQuestions(
			[]string{"mcp_tool_call_approval_neg"},
			[]protocol.SessionQuestionItem{{Header: "Approve?", Options: opts}},
		)
		if tc.want == "" {
			if ok {
				t.Errorf("%s: expected ok=false when only negative options exist, got %#v", tc.name, ans)
			}
			continue
		}
		if !ok {
			t.Errorf("%s: expected ok=true, got false", tc.name)
			continue
		}
		entry, _ := ans["mcp_tool_call_approval_neg"].(map[string]any)
		vals, _ := entry["answers"].([]string)
		if len(vals) != 1 || vals[0] != tc.want {
			t.Errorf("%s: answers = %#v, want %q", tc.name, ans, tc.want)
		}
	}
}

func TestCodexAutoAcceptElicitation(t *testing.T) {
	cases := []struct {
		name       string
		req        TurnRequest
		serverName string
		want       bool
	}{
		{
			name:       "own kaji server in default mode",
			req:        TurnRequest{Mode: protocol.SessionModeDefault, OwnKajiMCP: true},
			serverName: "kaji",
			want:       true,
		},
		{
			name:       "own kaji server in read-only side chat",
			req:        TurnRequest{Mode: protocol.SessionModeFullAccess, ReadOnly: true, OwnKajiMCP: true},
			serverName: "kaji",
			want:       true,
		},
		{
			name:       "spoofed kaji server in default mode",
			req:        TurnRequest{Mode: protocol.SessionModeDefault, OwnKajiMCP: false},
			serverName: "kaji",
			want:       false,
		},
		{
			name:       "spoofed kaji server in read-only side chat",
			req:        TurnRequest{Mode: protocol.SessionModeFullAccess, ReadOnly: true, OwnKajiMCP: false},
			serverName: "kaji",
			want:       false,
		},
		{
			name:       "third-party server in full-access",
			req:        TurnRequest{Mode: protocol.SessionModeFullAccess, OwnKajiMCP: true},
			serverName: "external",
			want:       true,
		},
		{
			name:       "third-party server in read-only side chat",
			req:        TurnRequest{Mode: protocol.SessionModeFullAccess, ReadOnly: true, OwnKajiMCP: true},
			serverName: "external",
			want:       false,
		},
	}
	for _, tc := range cases {
		if got := codexAutoAcceptElicitation(tc.req, tc.serverName); got != tc.want {
			t.Errorf("%s: codexAutoAcceptElicitation = %v, want %v", tc.name, got, tc.want)
		}
	}
}
