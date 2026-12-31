//go:build !js

package providers

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestProviderSessionHistoryParsing(t *testing.T) {
	dir := t.TempDir()

	// 1. Claude Code JSONL transcript (user + thinking + tool_use + tool_result + assistant)
	claudePath := filepath.Join(dir, "claude-sess-1.jsonl")
	claudeJSONL := `{"type":"user","message":{"role":"user","content":"Fix the bug in main.go"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Inspecting main.go first"},{"type":"tool_use","id":"tc-1","name":"Read","input":{"file_path":"main.go"}}]}}
{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tc-1","content":"package main\nfunc main(){}","is_error":false}]}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Fixed main.go successfully."}]}}
`
	if err := os.WriteFile(claudePath, []byte(claudeJSONL), 0o644); err != nil {
		t.Fatal(err)
	}
	cItems, err := parseClaudeJSONLFile(claudePath)
	if err != nil {
		t.Fatalf("parseClaudeJSONLFile: %v", err)
	}
	if len(cItems) != 4 {
		t.Fatalf("expected 4 Claude timeline items, got %d: %+v", len(cItems), cItems)
	}
	if cItems[0].Type != protocol.TimelineUserMessage || cItems[1].Type != protocol.TimelineReasoning || cItems[2].Type != protocol.TimelineToolCall || cItems[3].Type != protocol.TimelineAssistantMessage {
		t.Fatalf("unexpected Claude item sequence: %+v", cItems)
	}
	if cItems[2].Detail == nil || cItems[2].Detail.Output != "package main\nfunc main(){}" {
		t.Fatalf("expected paired tool_result output on Claude tool call, got %+v", cItems[2].Detail)
	}

	// 2. Codex JSONL transcript (response_item + function_call + function_call_output + assistant)
	codexPath := filepath.Join(dir, "codex-sess-1.jsonl")
	codexJSONL := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Run tests"}]}}
{"type":"response_item","payload":{"type":"reasoning","summary":[{"type":"summary_text","text":"Need to run go test"}]}}
{"type":"response_item","payload":{"type":"function_call","call_id":"fc-1","name":"shell","arguments":"{\"command\":\"go test ./...\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"fc-1","output":"PASS"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"All tests pass."}]}}
`
	if err := os.WriteFile(codexPath, []byte(codexJSONL), 0o644); err != nil {
		t.Fatal(err)
	}
	cxItems, err := parseCodexJSONLFile(codexPath)
	if err != nil {
		t.Fatalf("parseCodexJSONLFile: %v", err)
	}
	if len(cxItems) != 4 {
		t.Fatalf("expected 4 Codex timeline items, got %d: %+v", len(cxItems), cxItems)
	}
	if cxItems[2].Detail == nil || cxItems[2].Detail.Output != "PASS" {
		t.Fatalf("expected paired function_call_output on Codex tool call, got %+v", cxItems[2].Detail)
	}
}

// A conversation that its agent compacted shows a line there, which keeps what the agent wrote down to go on from, and no reply or message of that text.
func TestHistoryOfACompactedConversation(t *testing.T) {
	const kept = "## Where we are\n\nThe helper is renamed.\n\nDone."
	said := func(role, text string) string {
		return `{"type":"response_item","payload":{"type":"message","role":"` + role + `","content":[{"type":"output_text","text":` + strconv.Quote(text) + `}]}}` + "\n"
	}
	const codexHead = "Another language model started to solve this problem and produced a summary of its thinking process:\n"
	user := protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "rename the helper"}
	reply := func(text string) protocol.TimelineItem {
		return protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: text}
	}
	line := func(d protocol.CompactionDetail) protocol.TimelineItem {
		return protocol.TimelineItem{Type: protocol.TimelineCompaction, Compaction: &d}
	}
	for name, c := range map[string]struct {
		parse func(string) ([]protocol.TimelineItem, error)
		file  string
		want  []protocol.TimelineItem
	}{
		"Codex on this computer": {parseCodexJSONLFile,
			said("user", user.Text) + said("assistant", kept) + `{"type":"event_msg","payload":{"type":"token_count"}}` + "\n" + `{"type":"compacted","payload":{"message":` + strconv.Quote(codexHead+kept) + `}}` + "\n" + said("assistant", "All callers are changed."),
			[]protocol.TimelineItem{user, line(protocol.CompactionDetail{Trigger: protocol.CompactionAuto, Kept: kept}), reply("All callers are changed.")}},
		"Codex, with a reply before that ends like the summary": {parseCodexJSONLFile,
			said("user", user.Text) + said("assistant", "Done.") + `{"type":"compacted","payload":{"message":` + strconv.Quote(codexHead+kept) + `}}` + "\n",
			[]protocol.TimelineItem{user, reply("Done."), line(protocol.CompactionDetail{Trigger: protocol.CompactionAuto, Kept: kept})}},
		"Codex at its service": {parseCodexJSONLFile,
			said("user", user.Text) + said("assistant", "Done.") + `{"type":"compacted","payload":{"message":"","replacement_history":[]}}` + "\n",
			[]protocol.TimelineItem{user, reply("Done."), line(protocol.CompactionDetail{Trigger: protocol.CompactionAuto})}},
		"Claude Code": {parseClaudeJSONLFile,
			`{"type":"user","message":{"role":"user","content":"rename the helper"}}` + "\n" + `{"type":"system","subtype":"compact_boundary","content":"Conversation compacted","isSidechain":false,"compactMetadata":{"trigger":"auto","preTokens":167000,"postTokens":9000,"durationMs":42000}}` + "\n" + `{"type":"user","isCompactSummary":true,"message":{"role":"user","content":` + strconv.Quote(kept) + `}}` + "\n",
			[]protocol.TimelineItem{user, line(protocol.CompactionDetail{Trigger: protocol.CompactionAuto, BeforeTokens: 167000, AfterTokens: 9000, DurationMs: 42000, Kept: kept})}},
		"Claude Code without the boundary": {parseClaudeJSONLFile,
			`{"type":"user","message":{"role":"user","content":"rename the helper"}}` + "\n" + `{"type":"user","isCompactSummary":true,"message":{"role":"user","content":` + strconv.Quote(kept) + `}}` + "\n",
			[]protocol.TimelineItem{user, line(protocol.CompactionDetail{Trigger: protocol.CompactionManual, Kept: kept})}},
		"Pi": {parsePiJSONLFile,
			`{"type":"message","message":{"role":"user","content":"rename the helper"}}` + "\n" + `{"type":"compaction","id":"c1","summary":` + strconv.Quote(kept) + `,"firstKeptEntryId":"e1","tokensBefore":120000}` + "\n",
			[]protocol.TimelineItem{user, line(protocol.CompactionDetail{Trigger: protocol.CompactionAuto, BeforeTokens: 120000, Kept: kept})}},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "conversation.jsonl")
			if err := os.WriteFile(path, []byte(c.file), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := c.parse(path)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %s\nwant %s", describeItems(got), describeItems(c.want))
			}
		})
	}
}

func describeItems(items []protocol.TimelineItem) string {
	b, _ := json.Marshal(items)
	return string(b)
}

// Pi names its files after the time and the ID, in a folder that can be set.
func TestPiHistoryByID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", "")
	for _, root := range []string{"", filepath.Join(home, "elsewhere")} {
		dir := cmp.Or(root, filepath.Join(home, ".pi", "agent", "sessions"))
		id := "0199b2f4-" + filepath.Base(dir)
		folder := filepath.Join(dir, "--work--")
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "2026-12-31T10-00-00-000Z_"+id+".jsonl"), []byte(`{"type":"message","message":{"role":"user","content":"rename the helper"}}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PI_CODING_AGENT_SESSION_DIR", root)
		p := NewPiRPCProvider(PiRPCProviderSpec{ID: "pi", Label: "Pi"}, protocol.ProviderUserConf{})
		if items, err := p.ReadSessionHistory(t.Context(), id, home); err != nil || len(items) != 1 {
			t.Errorf("in %q: %s, %v", root, describeItems(items), err)
		}
		if _, err := p.ReadSessionHistory(t.Context(), "nosuch", home); !errors.Is(err, ErrNoSuchConversation) {
			t.Errorf("an unknown ID in %q: %v", root, err)
		}
	}
}

// The folder of the provider's own environment goes before that of the daemon, as for the sessions that run.
func TestPiHistoryInTheEnvironmentOfTheProvider(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", filepath.Join(home, "daemon"))
	for folder, id := range map[string]string{"daemon": "of-the-daemon", "own": "of-the-provider", "data/sessions": "of-the-data-folder"} {
		if err := os.MkdirAll(filepath.Join(home, folder), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, folder, id+".jsonl"), []byte(`{"type":"message","message":{"role":"user","content":"rename the helper"}}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string, env map[string]string) {
		t.Helper()
		p := NewPiRPCProvider(PiRPCProviderSpec{ID: "pi", Label: "Pi"}, protocol.ProviderUserConf{Env: env})
		list, err := p.ListProviderSessions(t.Context(), "")
		if err != nil || len(list) != 1 || !strings.Contains(list[0].ProviderSessionID, want) {
			t.Errorf("with %v: sessions = %+v, %v", env, list, err)
		}
		if items, err := p.ReadSessionHistory(t.Context(), want, home); err != nil || len(items) != 1 {
			t.Errorf("with %v: history: %s, %v", env, describeItems(items), err)
		}
	}
	check("of-the-provider", map[string]string{"PI_CODING_AGENT_SESSION_DIR": "~/own", "PI_CODING_AGENT_DIR": "~/data"})
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", "")
	check("of-the-data-folder", map[string]string{"PI_CODING_AGENT_DIR": "~/data"})
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(home, "data"))
	check("of-the-data-folder", nil)
}

func TestHistoryOfAConversationThatThereIsNot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		t.Setenv(name, filepath.Join(home, name))
	}
	for _, p := range []HistoryReader{NewClaudeProvider(protocol.ProviderUserConf{}), NewCodexProvider(protocol.ProviderUserConf{})} {
		if _, err := p.ReadSessionHistory(t.Context(), "nosuch", home); !errors.Is(err, ErrNoSuchConversation) {
			t.Errorf("%T: %v", p, err)
		}
	}
}
