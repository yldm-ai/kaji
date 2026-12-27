//go:build !js

package providers

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The import lists what the user began in Codex and Claude Code themselves, under what they asked, and neither Kaji's own runs nor those of sub-agents.
func TestPastSessionsAreTheUsersOwn(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	age := 0
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		age++
		at := time.Now().Add(-time.Duration(age) * time.Minute)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	codex := func(n int, meta, rest string) {
		id := fmt.Sprintf("019b0000-0000-7000-8000-%012d", n)
		write(filepath.Join(home, ".codex", "sessions", "2026", "12", "27", "rollout-2026-12-27T10-00-00-"+id+".jsonl"), `{"type":"session_meta","payload":{"id":"`+id+`","cwd":"/w",`+meta+`}}`+"\n"+rest+"\n")
	}
	codex(1, `"originator":"kaji","source":"vscode"`, `{"type":"event_msg","payload":{"type":"user_message","message":"by Kaji"}}`)
	codex(2, `"originator":"codex-tui","source":{"subagent":{"thread_spawn":{}}}`, `{"type":"event_msg","payload":{"type":"user_message","message":"by a sub-agent"}}`)
	codex(3, `"originator":"codex-tui","source":"cli"`, `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions for /w"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>x</environment_context>"}]}}
{"type":"event_msg","payload":{"type":"user_message","message":"Why is the build\nslow?"}}`)
	codex(4, `"originator":"codex-tui"`, `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Rename the flag"}]}}`)

	claude := func(id, body string) {
		write(filepath.Join(home, ".claude", "projects", "-w", id+".jsonl"), body+"\n")
	}
	claude("sdk", `{"type":"user","cwd":"/w","entrypoint":"sdk-cli","message":{"role":"user","content":"by Kaji"}}`)
	claude("asked", `{"type":"user","isMeta":true,"cwd":"/w","entrypoint":"cli","message":{"role":"user","content":"Caveat: local commands"}}
{"type":"user","cwd":"/w","message":{"role":"user","content":"<command-name>/clear</command-name>"}}
{"type":"user","cwd":"/w","message":{"role":"user","content":[{"type":"text","text":"Add a test"}]}}`)
	claude("named", `{"type":"custom-title","customTitle":"Release work"}
{"type":"user","cwd":"/w","message":{"role":"user","content":"start"}}`)

	for name, c := range map[string]struct {
		p    Provider
		want []string
	}{
		"Codex":       {NewCodexProvider(protocol.ProviderUserConf{}), []string{"Why is the build slow?", "Rename the flag"}},
		"Claude Code": {NewClaudeProvider(protocol.ProviderUserConf{}), []string{"Add a test", "Release work"}},
	} {
		list, err := c.p.ListProviderSessions(t.Context(), "/w")
		var got []string
		for _, s := range list {
			got = append(got, s.Title)
		}
		if err != nil || fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s lists %q, %v; want %q", name, got, err, c.want)
		}
	}
}

// A picture in the first message makes its line long, which hides neither the folder nor what was asked.
func TestPastSessionsThatBeganWithAPicture(t *testing.T) {
	picture := strings.Repeat("A", 1<<20)
	for name, c := range map[string]struct {
		body string
		read func(string) (string, string)
	}{
		"Claude Code": {`{"type":"user","cwd":"/my-app","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + picture + `"}},{"type":"text","text":"Fix the layout"}]}}`, func(path string) (string, string) {
			cwd, title, _ := readClaudeSessionMeta(path)
			return cwd, title
		}},
		"Codex": {`{"type":"session_meta","payload":{"id":"x","cwd":"/my-app","originator":"codex-tui"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,` + picture + `"},{"type":"input_text","text":"Fix the layout"}]}}`, func(path string) (string, string) {
			cwd, title, _ := readCodexSessionMeta(path)
			return cwd, title
		}},
		"Pi": {`{"type":"session","cwd":"/my-app"}
{"type":"message","message":{"role":"user","content":[{"type":"image","data":"` + picture + `"}]}}
{"type":"session_info","name":"Fix the layout"}`, readPiSessionMeta},
	} {
		path := filepath.Join(t.TempDir(), "rollout-x.jsonl")
		if err := os.WriteFile(path, []byte(c.body+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if cwd, title := c.read(path); cwd != "/my-app" || title != "Fix the layout" {
			t.Errorf("%s: folder %q, title %.80q", name, cwd, title)
		}
	}
}

func TestPastSessionsAreTheNewest(t *testing.T) {
	var files []pastSessionFile
	for i := range pastSessionLimit + 50 {
		files = append(files, pastSessionFile{id: fmt.Sprint(i), updated: time.Unix(int64(i), 0)})
	}
	read := 0
	got := newestPastSessions(files, func(f pastSessionFile) (protocol.ProviderSessionSummary, bool) {
		read++
		return protocol.ProviderSessionSummary{}, f.id != "149"
	})
	if len(got) != pastSessionLimit || got[0].ProviderSessionID != "148" || got[len(got)-1].ProviderSessionID != "49" || read != pastSessionLimit+1 {
		t.Errorf("%d sessions from %s, %d files read", len(got), got[0].ProviderSessionID, read)
	}
}
