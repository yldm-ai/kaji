//go:build !js

package plugins

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/chatapp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func chatPlugin(t *testing.T, more string) (*Manager, string, string) {
	t.Helper()
	mgr, _ := newTestManager(t)
	mgr.SetGlobalEnabled(true)
	dir := writeFakePluginDir(t)
	file := filepath.Join(dir, "kaji-plugin.yaml")
	manifest, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, append(manifest, more...), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := mgr.InstallFromDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	return mgr, p.ID, dir
}

// bring has the plugin send a chat message and returns what it was told, empty when the message was taken.
func bring(t *testing.T, mgr *Manager, id string, message map[string]any) string {
	t.Helper()
	if _, err := mgr.InvokeContext(t.Context(), id, "chat", message); err != nil {
		t.Fatal(err)
	}
	answer, _ := chatSeen(t, mgr, id)["answer"].(map[string]any)
	text, _ := answer["error"].(string)
	return text
}

func chatSeen(t *testing.T, mgr *Manager, id string) map[string]any {
	t.Helper()
	seen, err := mgr.InvokeContext(t.Context(), id, "chat_seen", nil)
	if err != nil {
		t.Fatal(err)
	}
	return seen
}

func chatText(chat, text string) map[string]any {
	return map[string]any{"chat": map[string]any{"id": chat, "name": "Ann"}, "id": "m1", "from": map[string]any{"name": "Ann"}, "text": text}
}

// readChats reads the chats of a plugin as a bot does.
func readChats(t *testing.T, mgr *Manager, id string) (chatapp.App, chan chatapp.Message) {
	t.Helper()
	app, name, problem, err := mgr.Chats(id)
	if err != nil || problem != "" || name != "Fake Runtime" {
		t.Fatalf("chats = %q, %q, %v", name, problem, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	got, ready, ended := make(chan chatapp.Message), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		_ = app.Listen(ctx, func(chatapp.Account) { close(ready) }, func(m chatapp.Message) {
			select {
			case got <- m:
			case <-ctx.Done():
			}
		})
	}()
	t.Cleanup(func() { cancel(); <-ended })
	waitFor(t, "the bot to read", func() bool {
		mgr.chats.mu.Lock()
		defer mgr.chats.mu.Unlock()
		return len(mgr.chats.open[id]) > 0
	})
	<-ready
	return app, got
}

func takeChat(t *testing.T, got chan chatapp.Message) chatapp.Message {
	t.Helper()
	select {
	case m := <-got:
		return m
	case <-time.After(10 * time.Second):
		t.Fatal("no message")
		return chatapp.Message{}
	}
}

func TestPluginChat(t *testing.T) {
	t.Parallel()
	mgr, id, _ := chatPlugin(t, "chat:\n  service: QQ\n")
	if e := bring(t, mgr, id, chatText("room:1", "nobody")); !strings.Contains(e, "no bot") {
		t.Errorf("without a bot the plugin was told %q", e)
	}
	app, got := readChats(t, mgr, id)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	data := mgr.pluginDataDir(id)
	if err := os.WriteFile(filepath.Join(data, "in.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(data, "link.txt")); err != nil {
		t.Fatal(err)
	}
	in := chatText("room:1", " hi ")
	in["thread"], in["group"] = "t1", true
	files := []map[string]any{}
	for _, path := range []string{"in.txt", filepath.Join(data, "in.txt"), outside, "link.txt", "../../state.json", "."} {
		files = append(files, map[string]any{"path": path, "name": "x.txt"})
	}
	in["files"] = files
	if e := bring(t, mgr, id, in); e != "" {
		t.Fatalf("the plugin was told %q", e)
	}
	m := takeChat(t, got)
	if m.Address != (chatapp.Address{Chat: "room:1", Thread: "t1", Message: "m1"}) || m.Text != "hi" || m.Place != "Ann" || m.From.Name != "Ann" {
		t.Errorf("message = %+v", m)
	}
	for i, f := range m.Files {
		b, err := f.Read(t.Context())
		if inside := i < 2; inside != (string(b) == "hello" && err == nil) || !inside && err == nil {
			t.Errorf("file %d = %q, %v", i, b, err)
		}
	}

	if err := app.Send(t.Context(), m.Address, "answer"); err != nil {
		t.Fatal(err)
	}
	if err := app.SendFile(t.Context(), m.Address, chatapp.Upload{Name: "a.txt", Data: []byte("chart")}); err != nil {
		t.Fatal(err)
	}
	sent, _ := chatSeen(t, mgr, id)["sent"].([]any)
	if len(sent) != 2 {
		t.Fatalf("sent = %v", sent)
	}
	text, file := sent[0].(map[string]any), sent[1].(map[string]any)
	if text["chatId"] != "room:1" || text["threadId"] != "t1" || text["replyTo"] != "m1" || text["text"] != "answer" {
		t.Errorf("text = %v", text)
	}
	if file["name"] != "a.txt" || file["content"] != "chart" {
		t.Errorf("file = %v", file)
	}
	if _, err := os.Stat(file["path"].(string)); !os.IsNotExist(err) {
		t.Errorf("the lent file is still there: %v", err)
	}

	for name, wrong := range map[string]map[string]any{
		"no chat ID":        chatText("", "x"),
		"a line in the ID":  chatText("1\n2", "x"),
		"a very long ID":    chatText(strings.Repeat("9", chatIDLimit+1), "x"),
		"a very long text":  chatText("1", strings.Repeat("x", chatTextLimit+1)),
		"no message at all": nil,
	} {
		if bring(t, mgr, id, wrong) == "" {
			t.Errorf("%s was taken", name)
		}
	}

	// An answer waits for a plugin that is reloaded, and the bot keeps reading.
	if _, err := mgr.Reload(id); err != nil {
		t.Fatal(err)
	}
	if err := app.Send(t.Context(), m.Address, "again"); err != nil {
		t.Fatal(err)
	}
	if e := bring(t, mgr, id, chatText("2", "after")); e != "" || takeChat(t, got).Text != "after" {
		t.Errorf("after the reload the plugin was told %q", e)
	}
}

// TestPluginChatFetchesFilesWhenTheyAreRead: the plugin hears of a file only when somebody reads it, and names a place in its own directory.
func TestPluginChatFetchesFilesWhenTheyAreRead(t *testing.T) {
	t.Parallel()
	mgr, id, _ := chatPlugin(t, "chat:\n  service: QQ\n")
	_, got := readChats(t, mgr, id)
	if err := os.WriteFile(filepath.Join(mgr.pluginDataDir(id), "in.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	in := chatText("7", "look")
	in["files"] = []map[string]any{{"ref": "in.txt"}, {"ref": "in.txt", "size": chatapp.MaxFile + 1}, {"ref": outside}, {"ref": "gone"}, {}}
	if e := bring(t, mgr, id, in); e != "" {
		t.Fatalf("the plugin was told %q", e)
	}
	m := takeChat(t, got)
	if sent, _ := chatSeen(t, mgr, id)["sent"].([]any); len(sent) != 0 {
		t.Errorf("before anybody read a file the plugin was asked for %v", sent)
	}
	if b, err := m.Files[0].Read(t.Context()); err != nil || string(b) != "hello" {
		t.Errorf("file = %q, %v", b, err)
	}
	sent, _ := chatSeen(t, mgr, id)["sent"].([]any)
	if len(sent) != 1 {
		t.Fatalf("asked = %v", sent)
	}
	if ask := sent[0].(map[string]any); ask["chatId"] != "7" || ask["messageId"] != "m1" || ask["ref"] != "in.txt" {
		t.Errorf("asked = %v", ask)
	}
	if _, err := m.Files[1].Read(t.Context()); !errors.Is(err, chatapp.ErrFileSize) {
		t.Errorf("a file that is too large: %v", err)
	}
	for i := 2; i < len(m.Files); i++ {
		if b, err := m.Files[i].Read(t.Context()); err == nil {
			t.Errorf("file %d = %q", i, b)
		}
	}
	if sent, _ := chatSeen(t, mgr, id)["sent"].([]any); len(sent) != 3 {
		t.Errorf("asked = %v", sent)
	}
}

func TestPluginChatNamesTheFilesItTakes(t *testing.T) {
	mgr, id, _ := chatPlugin(t, "chat:\n  service: QQ\n  fileTypes: [\"image/*\", application/pdf]\n  maxFileSize: 64\n")
	app, _ := readChats(t, mgr, id)
	png := "\x89PNG\r\n\x1a\n"
	to := chatapp.Address{Chat: "7"}
	for _, c := range []struct {
		name, data string
		want       error
	}{
		{"a.png", png, nil},
		{"a.pdf", "%PDF-1.7\n", nil},
		{"big.png", png + strings.Repeat("x", 64), chatapp.ErrFileSize},
		{"a.png", "only text", chatapp.ErrFileType},
	} {
		if err := app.SendFile(t.Context(), to, chatapp.Upload{Name: c.name, Data: []byte(c.data)}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	sent, _ := chatSeen(t, mgr, id)["sent"].([]any)
	if len(sent) != 2 || sent[0].(map[string]any)["mimeType"] != "image/png" || sent[1].(map[string]any)["mimeType"] != "application/pdf" {
		t.Errorf("sent = %v", sent)
	}
}

func TestPluginChatFlood(t *testing.T) {
	mgr, id, _ := chatPlugin(t, "chat:\n  service: QQ\n")
	_, got := readChats(t, mgr, id)
	refused := 0
	for i := range 40 {
		if bring(t, mgr, id, chatText("loud", fmt.Sprint(i))) != "" {
			refused++
		}
	}
	// One more than wait may be in the hands of the bot.
	if refused < 40-chatQueuePerChat-1 {
		t.Errorf("only %d of 40 messages of one chat were refused", refused)
	}
	if e := bring(t, mgr, id, chatText("quiet", "hello")); e != "" {
		t.Errorf("another chat was kept out: %q", e)
	}
	for m := takeChat(t, got); m.Chat != "quiet"; m = takeChat(t, got) {
	}
}

func TestPluginChatEndsWithThePlugin(t *testing.T) {
	t.Parallel()
	mgr, id, _ := chatPlugin(t, "chat:\n  service: QQ\n")
	app, got := readChats(t, mgr, id)
	proc := mgr.process(id)
	for range 3 {
		bring(t, mgr, id, chatText("1", "waits"))
	}
	takeChat(t, got)
	if _, err := mgr.SetEnabled(id, false); err != nil {
		t.Fatal(err)
	}
	if err := mgr.chats.push(id, chatapp.Message{}); err == nil {
		t.Error("a plugin that is off brought a message")
	}
	if err := proc.chatMessage([]byte(`{"chat":{"id":"1"},"id":"2","text":"late"}`)); err == nil {
		t.Error("a process that stops brought a message")
	}
	// One message was already on its way to the bot. The other one is gone.
	for range 2 {
		select {
		case <-got:
		case <-time.After(300 * time.Millisecond):
			mgr.chats.mu.Lock()
			for q := range mgr.chats.open[id] {
				if len(q.list) > 0 {
					t.Error("messages of a plugin that is off still wait")
				}
			}
			mgr.chats.mu.Unlock()
		}
	}
	if err := app.Send(t.Context(), chatapp.Address{Chat: "1"}, "late"); err == nil {
		t.Error("an answer went to a plugin that is off")
	}
	if _, _, problem, _ := mgr.Chats(id); problem != protocol.BotConnectorProblemPluginOff {
		t.Errorf("problem = %q", problem)
	}
	if _, err := mgr.SetEnabled(id, true); err != nil {
		t.Fatal(err)
	}
	if _, _, problem, _ := mgr.Chats(id); problem != "" {
		t.Errorf("problem = %q", problem)
	}
	if err := mgr.Remove(id); err != nil {
		t.Fatal(err)
	}
	if _, _, problem, err := mgr.Chats(id); problem != protocol.BotConnectorProblemPluginGone || err != nil {
		t.Errorf("problem = %q, %v", problem, err)
	}
}

func TestPluginChatMustBeDeclared(t *testing.T) {
	mgr, id, dir := chatPlugin(t, "")
	if e := bring(t, mgr, id, chatText("1", "hi")); !strings.Contains(e, "declares no chat") {
		t.Errorf("the plugin was told %q", e)
	}
	if _, _, problem, _ := mgr.Chats(id); problem != protocol.BotConnectorProblemPluginChats {
		t.Errorf("problem = %q", problem)
	}
	file := filepath.Join(dir, "kaji-plugin.yaml")
	manifest, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, wrong := range []string{"chat: {}\n", "chat:\n  service: \"a\\nb\"\n", "chat:\n  service: " + strings.Repeat("x", chatServiceLimit+1) + "\n", "chat:\n  service: QQ\n  maxFileSize: -1\n", "chat:\n  service: QQ\n  fileTypes: [\"*/*\"]\n", "chat:\n  service: QQ\n  fileTypes: [.png]\n"} {
		if err := os.WriteFile(file, append(manifest[:len(manifest):len(manifest)], wrong...), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.InstallFromDirectory(dir); err == nil {
			t.Errorf("installed with %q", wrong)
		}
	}
}
