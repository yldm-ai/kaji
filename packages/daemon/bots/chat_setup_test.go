//go:build !js

package bots

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func chatProject(t *testing.T, f *groupFixture) protocol.Project {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.svc.deps.Store.SaveProject(protocol.Project{ID: "pr-shop", Name: "Shop", Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestChatOfAProject(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, _ := telegramBot(t, tg, nil, protocol.BotConnector{})
	turns := make(chan providers.TurnRequest, 8)
	f.provider.turn = func(_ context.Context, req providers.TurnRequest) string {
		turns <- req
		out := filepath.Join(req.Cwd, ".kaji", "uploads", "chat", "outbox")
		if req.Cwd == b.Dir || os.MkdirAll(out, 0o700) != nil || os.WriteFile(filepath.Join(out, "plan.txt"), []byte("plan"), 0o600) != nil {
			return "answer"
		}
		return "answer [plan](.kaji/uploads/chat/outbox/plan.txt)"
	}
	allowTelegram(t, f, b, "7")
	allowTelegram(t, f, b, "8")
	chatSays(t, tg, "hello", "answer")
	if got := <-turns; got.Cwd != b.Dir || !strings.Contains(got.SystemPrompt, "render_visual and make_picture show stays in Kaji") || !strings.Contains(got.SystemPrompt, "save it in outbox/") {
		t.Fatalf("the bot answers in %s with %q", got.Cwd, got.SystemPrompt)
	}
	p, c := chatProject(t, f), oneChat(t, f, b)
	c, err := f.svc.SetChat(protocol.BotChatSetRequest{Address: c.Address, ProjectID: p.ID, Prompt: " Answer in one sentence. "})
	if err != nil || c.ProjectID != p.ID || c.Prompt != "Answer in one sentence." || c != oneChat(t, f, b) {
		t.Fatalf("chat = %+v, %v", c, err)
	}

	tg.files = map[string]string{"doc": "a,b"}
	tg.writeWith(7, 7, "", map[string]any{"document": map[string]any{"file_id": "doc", "file_name": "prices.csv"}, "caption": "what is this?"})
	tg.answer(t)
	if m := tg.answer(t); m["method"] != "sendDocument" || m["file"] != "plan.txt" {
		t.Errorf("file = %v", m)
	}
	got := <-turns
	for _, want := range []string{"Answer in one sentence.", `"Shop"`, p.ID, chatProjectFiles + "/inbox/", "save it in " + chatProjectFiles + "/outbox/", "bot_spawn_worker"} {
		if !strings.Contains(got.SystemPrompt, want) {
			t.Errorf("%q is missing in the instructions", want)
		}
	}
	files := receive(t, f.provider.files, "turn with a file")
	if got.Cwd != p.Path || len(files) != 1 || !strings.HasPrefix(files[0].Path, chatProjectFiles+"/inbox/") {
		t.Fatalf("folder %s, files %+v", got.Cwd, files)
	}
	if data, err := os.ReadFile(filepath.Join(p.Path, files[0].Path)); err != nil || string(data) != "a,b" {
		t.Errorf("file = %q, %v", data, err)
	}
	if rule, err := os.ReadFile(filepath.Join(p.Path, ".kaji", "uploads", ".gitignore")); err != nil || string(rule) != "*\n" {
		t.Errorf("git sees the files of the chat: %q, %v", rule, err)
	}

	// Another chat of the bot is as before.
	tg.write(8, 8, "hello")
	tg.answer(t)
	if got := <-turns; got.Cwd != b.Dir || strings.Contains(got.SystemPrompt, "one sentence") {
		t.Errorf("the other chat answers in %s", got.Cwd)
	}

	// What the conversation had in the project ends with the setting.
	if _, err := f.svc.SetChat(protocol.BotChatSetRequest{Address: c.Address}); err != nil {
		t.Fatal(err)
	}
	chatSays(t, tg, "still there?", "answer")
	if got := <-turns; got.Cwd != b.Dir || strings.Contains(got.SystemPrompt, "one sentence") {
		t.Errorf("without the project the bot answers in %s", got.Cwd)
	}
	chatSays(t, tg, "/continue 2", "has changed the settings of this chat")
	chatSays(t, tg, "/continue", "Back to: hello")
}

func TestChatSettingsAreChecked(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, conn := telegramBot(t, tg, func(string) string { return "answer" }, protocol.BotConnector{})
	allowTelegram(t, f, b, "7")
	chatSays(t, tg, "hello", "answer")
	c, p := oneChat(t, f, b), chatProject(t, f)
	if err := os.Remove(p.Path); err != nil {
		t.Fatal(err)
	}
	for name, req := range map[string]protocol.BotChatSetRequest{
		"a chat nobody wrote in":   {Address: conn.ID + ":99", Prompt: "x"},
		"an unknown project":       {Address: c.Address, ProjectID: "pr-none"},
		"a project without folder": {Address: c.Address, ProjectID: p.ID},
		"a long text":              {Address: c.Address, Prompt: strings.Repeat("ü", protocol.MaxBotChatPrompt+1)},
	} {
		if _, err := f.svc.SetChat(req); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if got := oneChat(t, f, b); got.ProjectID != "" || got.Prompt != "" {
		t.Errorf("chat = %+v", got)
	}
}

// TestTopicOfAProject gives the topics of a group what was set for the group.
func TestTopicOfAProject(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, conn := telegramBot(t, tg, func(string) string { return "answer" }, protocol.BotConnector{})
	allowTelegram(t, f, b, "7")
	chatSays(t, tg, "hello", "answer")
	p := chatProject(t, f)
	if _, err := f.svc.SetChat(protocol.BotChatSetRequest{Address: conn.ID + ":7", ProjectID: p.ID}); err != nil {
		t.Fatal(err)
	}
	for address, want := range map[string]string{conn.ID + ":7": p.Path, conn.ID + ":7:3": p.Path, conn.ID + ":8:3": b.Dir} {
		if set, err := f.svc.chatSetup(address, "", b); err != nil || set.dir != want {
			t.Errorf("%s answers in %s, %v", address, set.dir, err)
		}
	}
}

// TestSecretsOfAProject masks the secrets of a project in the answers of its chats.
func TestSecretsOfAProject(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, _ := telegramBot(t, tg, nil, protocol.BotConnector{})
	allowTelegram(t, f, b, "7")
	f.provider.turn = func(_ context.Context, req providers.TurnRequest) string { return "the key is hunter2" }
	f.svc.deps.RedactOutput = func(ws, text string) string {
		if ws == "ws-shop" {
			return strings.ReplaceAll(text, "hunter2", "[filtered]")
		}
		return text
	}
	chatSays(t, tg, "hello", "the key is hunter2")
	p := chatProject(t, f)
	if _, err := f.svc.deps.Store.SaveWorkspace(protocol.Workspace{ID: "ws-shop", ProjectID: p.ID, Cwd: filepath.Join(p.Path, "..", "elsewhere")}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetChat(protocol.BotChatSetRequest{Address: oneChat(t, f, b).Address, ProjectID: p.ID}); err != nil {
		t.Fatal(err)
	}
	chatSays(t, tg, "and now?", "the key is [filtered]")
}

// TestSecretsOfAProjectWithoutAWorkspace masks the secrets of a project that was only added to Kaji, in an answer and in a file.
func TestSecretsOfAProjectWithoutAWorkspace(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, _ := telegramBot(t, tg, nil, protocol.BotConnector{})
	allowTelegram(t, f, b, "7")
	f.provider.turn = func(_ context.Context, req providers.TurnRequest) string { return "the key is hunter2" }
	f.svc.deps.RedactOutput = func(_, text string) string { return text }
	f.svc.deps.RedactProject = func(project, text string) string {
		if project == "pr-shop" {
			return strings.ReplaceAll(text, "hunter2", "[filtered]")
		}
		return text
	}
	chatSays(t, tg, "hello", "the key is hunter2")
	p := chatProject(t, f)
	if _, err := f.svc.SetChat(protocol.BotChatSetRequest{Address: oneChat(t, f, b).Address, ProjectID: p.ID}); err != nil {
		t.Fatal(err)
	}
	chatSays(t, tg, "and now?", "the key is [filtered]")

	out := filepath.Join(p.Path, chatProjectFiles, chatOutbox)
	if err := os.MkdirAll(out, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "env.txt"), []byte("KEY=hunter2"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := protocol.SessionSnapshot{Cwd: p.Path, Labels: map[string]string{chatProjectLabel: p.ID}}
	if up, err := f.svc.readUpload(a, "env.txt"); err == nil {
		t.Errorf("read %q", up.Data)
	}
}

// TestOutboxStaysInTheProject refuses an outbox that a repository leads elsewhere.
func TestOutboxStaysInTheProject(t *testing.T) {
	f, _, _ := telegramBot(t, newFakeTelegram(t), nil, protocol.BotConnector{})
	dir, other := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "key"), []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, chatProjectFiles), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(dir, chatProjectFiles, chatOutbox)); err != nil {
		t.Fatal(err)
	}
	a := protocol.SessionSnapshot{Cwd: dir, Labels: map[string]string{chatProjectLabel: "pr-shop"}}
	if up, err := f.svc.readUpload(a, "key"); err == nil {
		t.Errorf("read %q", up.Data)
	}
}
