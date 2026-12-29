//go:build !js

package bots

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func oneChat(t *testing.T, f *groupFixture, b protocol.Bot) protocol.BotChat {
	t.Helper()
	chats, err := f.svc.ListChats(b.ID)
	if err != nil || len(chats) != 1 {
		t.Fatalf("chats = %+v, %v", chats, err)
	}
	return chats[0]
}

func TestBotWritesFirstOnlyWhereItMay(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, conn := telegramBot(t, tg, func(string) string { return "answer" }, protocol.BotConnector{})
	f.svc.deps.RedactSession = func(_ protocol.SessionSnapshot, text string) string {
		return strings.ReplaceAll(text, "hunter2", "***")
	}
	allowTelegram(t, f, b, "@user7")
	tg.write(8, 8, "let me in")
	tg.write(7, 7, "hello")
	tg.answer(t)
	c := oneChat(t, f, b)
	if c.Name != "Person 7" || c.Group || c.Kind != protocol.BotConnectorTelegram || c.BotName != "Helper" || c.Address != conn.ID+":7" {
		t.Errorf("chat = %+v", c)
	}
	if all, err := f.svc.ListChats(""); err != nil || len(all) != 1 {
		t.Errorf("chats of all bots = %+v, %v", all, err)
	}

	send := func(address, text string, files ...protocol.BotChatFile) error {
		return f.svc.WriteChat(t.Context(), protocol.BotChatSendRequest{Address: address, Text: text, Files: files})
	}
	if err := send(c.Address, "The build is done. hunter2", protocol.BotChatFile{Name: "../report.pdf", Data: []byte("%PDF-1.7")}); err != nil {
		t.Fatal(err)
	}
	if m := tg.answer(t); m["method"] != "sendMessage" || m["chat_id"] != "7" || m["text"] != "The build is done. ***" {
		t.Errorf("message = %v", m)
	}
	if m := tg.answer(t); m["method"] != "sendDocument" || m["file"] != "report.pdf" {
		t.Errorf("file = %v", m)
	}
	if err := send(c.Address, "", protocol.BotChatFile{Name: "notes.txt", Data: []byte("token=ghp_" + strings.Repeat("a1B2", 9))}); err != nil {
		t.Fatal(err)
	}
	if m := tg.answer(t); m["file"] != "notes.txt" || !strings.HasPrefix(m["data"], "token=") || strings.Contains(m["data"], "ghp_") {
		t.Errorf("file with a key = %v", m)
	}
	for name, err := range map[string]error{
		"a stranger":           send(conn.ID+":8", "hello"),
		"another connector":    send("conn-none:7", "hello"),
		"nothing":              send(c.Address, " "),
		"a file with a secret": send(c.Address, "", protocol.BotChatFile{Name: "a.txt", Data: []byte("hunter2")}),
		"an empty file":        send(c.Address, "", protocol.BotChatFile{Name: "a.txt"}),
		"a file too large":     send(c.Address, "", protocol.BotChatFile{Name: "a.bin", Data: make([]byte, protocol.MaxBotChatFileBytes+1)}),
	} {
		if err == nil {
			t.Errorf("%s was sent", name)
		}
	}
	tg.silent(t)

	rules, err := f.svc.ListAccessRules(b.ID)
	if err != nil || len(rules) != 1 {
		t.Fatalf("rules = %+v, %v", rules, err)
	}
	if err := f.svc.RemoveAccessRule(rules[0].ID); err != nil {
		t.Fatal(err)
	}
	if chats, err := f.svc.ListChats(b.ID); err != nil || len(chats) != 0 {
		t.Errorf("chats after the person was removed = %+v, %v", chats, err)
	}
	if err := send(c.Address, "still there?"); err == nil {
		t.Error("the bot wrote to a person who may not ask any more")
	}
	tg.silent(t)
	if err := f.svc.DeleteConnector(conn.ID); err != nil {
		t.Fatal(err)
	}
	if left, err := f.svc.deps.Store.ListBotChats(conn.ID, 10); err != nil || len(left) != 0 {
		t.Errorf("chats of a deleted connector = %+v, %v", left, err)
	}
}

func TestBotWritesFirstInAGroup(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, _ := telegramBot(t, tg, func(string) string { return "answer" }, protocol.BotConnector{})
	allowTelegram(t, f, b, "7")
	allowTelegram(t, f, b, "9")
	for _, who := range []int64{7, 9} {
		tg.write(who, -100, "@helper_bot what is new?")
		tg.answer(t)
	}
	c := oneChat(t, f, b)
	if c.Name != "Team" || !c.Group {
		t.Errorf("chat = %+v", c)
	}
	if err := f.svc.WriteChat(t.Context(), protocol.BotChatSendRequest{Address: c.Address, Text: "Good morning"}); err != nil {
		t.Fatal(err)
	}
	if m := tg.answer(t); m["chat_id"] != "-100" || m["reply_parameters"] != "" {
		t.Errorf("message = %v", m)
	}
}

func TestBotWritesFirstInAPluginChat(t *testing.T) {
	p, f, b, conn := pluginBot(t, nil, func(string) string { return "answer" })
	for _, chat := range []string{"qq-bridge:room:7", "other:room:8"} {
		allowChat(t, f, b, protocol.BotConnectorPlugin, chat)
	}
	// Nobody wrote there yet, but the user named the chat.
	c := oneChat(t, f, b)
	if c.Name != "room:7" || c.AccountLabel != "QQ Bridge" {
		t.Errorf("chat = %+v", c)
	}
	p.write(t, "room:7", "Ann", "hello")
	p.answer(t)
	if named := oneChat(t, f, b); named.Address != c.Address || named.Name != "Ann" {
		t.Errorf("chat = %+v", named)
	}

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, chatOutbox), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, chatOutbox, "a.png"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := protocol.SessionSnapshot{Cwd: dir}
	err := f.svc.DeliverRun(t.Context(), c.Address, run, "Today: ![chart](outbox/a.png) [log](outbox/none.txt)")
	if err == nil || !strings.Contains(err.Error(), "none.txt") {
		t.Errorf("a missing file: %v", err)
	}
	for _, want := range []string{"Today:  log", "file a.png"} {
		if got := p.answer(t); got != [2]string{"room:7", want} {
			t.Errorf("answer = %q, want %q", got, want)
		}
	}
	if err := f.svc.DeliverRun(t.Context(), c.Address, run, " "); err != nil {
		t.Errorf("a run with nothing to say: %v", err)
	}
	conn.Enabled = false
	if _, err := f.svc.UpsertConnector(conn); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.DeliverRun(t.Context(), c.Address, run, "late"); err == nil {
		t.Error("a connector that is off took an answer")
	}
	p.silent(t)
}

// Whoever repeats a message that did not arrive whole must know that a part of it is in the chat.
func TestAMessageThatArrivedInPartSaysSo(t *testing.T) {
	tg := newFakeTelegram(t)
	long := strings.Repeat("a word ", 1500)
	f, b, _ := telegramBot(t, tg, func(prompt string) string {
		if strings.Contains(prompt, "long") {
			return long
		}
		return "answer"
	}, protocol.BotConnector{})
	allowTelegram(t, f, b, "7")
	tg.write(7, 7, "hello")
	tg.answer(t)
	c := oneChat(t, f, b)
	refuse := func(method string, from int) {
		tg.mu.Lock()
		defer tg.mu.Unlock()
		n := 0
		tg.refuse = func(m string) bool {
			if m == method {
				n++
			}
			return m == method && n >= from
		}
	}
	file := protocol.BotChatFile{Name: "report.pdf", Data: []byte("%PDF-1.7")}

	refuse("sendMessage", 2)
	err := f.svc.WriteChat(t.Context(), protocol.BotChatSendRequest{Address: c.Address, Text: long, Files: []protocol.BotChatFile{file}})
	if err == nil || !strings.Contains(err.Error(), "only 1 of the 3 parts of the text arrived") {
		t.Errorf("a message in parts: %v", err)
	}
	tg.answer(t)
	tg.silent(t)

	refuse("sendMessage", 2)
	if err := f.svc.DeliverRun(t.Context(), c.Address, protocol.SessionSnapshot{Cwd: t.TempDir()}, long); err == nil || !strings.Contains(err.Error(), "only 1 of the 3 parts of the text arrived") {
		t.Errorf("the answer of a scheduled run: %v", err)
	}
	tg.answer(t)
	tg.silent(t)

	// The answer of a bot is sent once, whatever arrived of it.
	refuse("sendMessage", 2)
	tg.write(7, 7, "a long one")
	if m := tg.answer(t); !strings.HasPrefix(m["text"], "a word") {
		t.Errorf("answer = %v", m)
	}
	tg.silent(t)

	refuse("sendDocument", 1)
	err = f.svc.WriteChat(t.Context(), protocol.BotChatSendRequest{Address: c.Address, Text: "The build is done.", Files: []protocol.BotChatFile{file}})
	if err == nil || !strings.Contains(err.Error(), "the rest of the message arrived") || !strings.Contains(err.Error(), "report.pdf") {
		t.Errorf("a file that was refused after its text: %v", err)
	}
	tg.answer(t)
	if err := f.svc.WriteChat(t.Context(), protocol.BotChatSendRequest{Address: c.Address, Files: []protocol.BotChatFile{file}}); err == nil || strings.Contains(err.Error(), "arrived") {
		t.Errorf("a file alone that was refused: %v", err)
	}
	tg.silent(t)
}
