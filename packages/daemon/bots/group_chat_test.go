//go:build !js

package bots

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// groupSession writes in a chat and returns the session that answers there.
func groupSession(t *testing.T, tg *fakeTelegram, f *groupFixture, chat int64, more map[string]any) protocol.SessionSnapshot {
	t.Helper()
	tg.writeWith(7, chat, "@helper_bot hello", more)
	tg.answer(t)
	return newestSession(t, f)
}

func newestSession(t *testing.T, f *groupFixture) protocol.SessionSnapshot {
	t.Helper()
	list := f.svc.deps.Sessions.List("", true)
	if len(list) == 0 {
		t.Fatal("no session")
	}
	newest := list[0]
	for _, a := range list {
		if a.CreatedAt.After(newest.CreatedAt) {
			newest = a
		}
	}
	return newest
}

// TestGroupStaysInItsProject starts workers for people in a group, in a topic of it, in a private chat, and for a worker.
func TestGroupStaysInItsProject(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, conn := telegramBot(t, tg, func(string) string { return "answer" }, protocol.BotConnector{})
	allowTelegram(t, f, b, "7")
	other, err := f.svc.CreateBot(protocol.BotCreateRequest{Name: "Other", Provider: "grouptest", PermissionMode: protocol.BotPermFull})
	if err != nil {
		t.Fatal(err)
	}
	var made []protocol.CreateWorkspaceRequest
	f.svc.deps.CreateWorkspace = func(_ context.Context, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
		made = append(made, req)
		return protocol.CreateWorkspaceResponse{Workspace: protocol.Workspace{ID: "ws-new", Cwd: t.TempDir(), Kind: protocol.WorkspaceKindWorktree}}, nil
	}
	shop := chatProject(t, f)
	secret, err := f.svc.deps.Store.SaveProject(protocol.Project{ID: "pr-secret", Name: "Secret", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(shop.Path, "src")
	if err := os.Mkdir(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{shop.Path, b.Dir} {
		if err := os.Symlink(secret.Path, filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
	}
	spawn := func(caller string, req protocol.BotWorkerSpawnRequest) (protocol.BotWorkerSpawnResponse, error) {
		made = nil
		req.CallerSessionID, req.Prompt = caller, "Fix the link"
		if req.BotID == "" {
			req.BotID = b.ID
		}
		return f.svc.SpawnWorker(t.Context(), req)
	}
	refused := func(where, caller string, reqs ...protocol.BotWorkerSpawnRequest) {
		t.Helper()
		for _, req := range reqs {
			if _, err := spawn(caller, req); err == nil || !strings.Contains(err.Error(), "group") || len(made) > 0 {
				t.Errorf("%s: a worker with %+v: %v, workspaces %+v", where, req, err, made)
			}
		}
	}
	elsewhere := []protocol.BotWorkerSpawnRequest{{ProjectID: secret.ID}, {Cwd: secret.Path}, {Cwd: filepath.Join(shop.Path, "link")}, {Cwd: filepath.Join(b.Dir, "link")}, {Cwd: shop.Path + "/../../" + filepath.Base(filepath.Dir(secret.Path)) + "/" + filepath.Base(secret.Path)}, {Cwd: b.Dir + "/link/../link"}, {Cwd: "/"}, {Cwd: "."}, {Cwd: filepath.Join(shop.Path, "gone")}, {BotID: other.ID}}

	home, err := f.svc.Chat(t.Context(), protocol.BotChatRequest{BotID: b.ID, Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	group := groupSession(t, tg, f, -5, nil)
	if GroupChat(group) != conn.ID+":-5" {
		t.Fatalf("the session of the group is of %q", GroupChat(group))
	}
	refused("no project", group.ID, append(elsewhere, protocol.BotWorkerSpawnRequest{ProjectID: shop.ID}, protocol.BotWorkerSpawnRequest{Cwd: shop.Path})...)
	for _, req := range []protocol.BotWorkerSpawnRequest{{}, {Cwd: b.Dir}} {
		if res, err := spawn(group.ID, req); err != nil || res.Session.Cwd != b.Dir || len(made) > 0 {
			t.Errorf("a worker in the bot's own folder with %+v works in %q: %v", req, res.Session.Cwd, err)
		}
	}

	if _, err := f.svc.SetChat(protocol.BotChatSetRequest{Address: conn.ID + ":-5", ProjectID: shop.ID}); err != nil {
		t.Fatal(err)
	}
	topic := groupSession(t, tg, f, -5, map[string]any{"message_thread_id": 3, "is_topic_message": true})
	if GroupChat(topic) != conn.ID+":-5:3" {
		t.Fatalf("the session of the topic is of %q", GroupChat(topic))
	}
	// The turn that still runs from before the setting is held to the setting of now.
	for where, caller := range map[string]string{"group": group.ID, "topic": topic.ID} {
		refused(where, caller, append(elsewhere, protocol.BotWorkerSpawnRequest{Cwd: b.Dir})...)
		var worker protocol.BotWorkerSpawnResponse
		for _, req := range []protocol.BotWorkerSpawnRequest{{}, {ProjectID: shop.ID}, {Cwd: shop.Path}, {Cwd: inside}} {
			if worker, err = spawn(caller, req); err != nil || len(made) != 1 || made[0].ProjectID != shop.ID || made[0].Cwd != "" {
				t.Fatalf("%s: a worker with %+v: %v, workspaces %+v", where, req, err, made)
			}
		}
		refused("worker of the "+where, worker.Session.ID, elsewhere...)
		// Its report must not reach the conversation of the owner, which may work anywhere.
		if worker.Session.ParentSessionID != caller {
			t.Errorf("the worker of the %s reports to %q", where, worker.Session.ParentSessionID)
		}
	}

	// A person alone with the bot can name any project, as before, and the worker reports to the bot.
	private := groupSession(t, tg, f, 7, nil)
	if GroupChat(private) != "" {
		t.Fatalf("a private chat counts as the group %q", GroupChat(private))
	}
	if res, err := spawn(private.ID, protocol.BotWorkerSpawnRequest{ProjectID: secret.ID}); err != nil || len(made) != 1 || made[0].ProjectID != secret.ID || res.Session.ParentSessionID != home.Session.ID {
		t.Errorf("a worker for a private chat: %v, workspaces %+v, reports to %q", err, made, res.Session.ParentSessionID)
	}
}

// TestGroupWithoutAName keeps a group whose name is missing from counting as a private chat.
func TestGroupWithoutAName(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, conn := telegramBot(t, tg, func(string) string { return "answer" }, protocol.BotConnector{})
	allowTelegram(t, f, b, "7")
	for i, title := range []string{"", "\u200b"} {
		chat := int64(-5 - i)
		a := groupSession(t, tg, f, chat, map[string]any{"chat": map[string]any{"id": chat, "type": "supergroup", "title": title}})
		if GroupChat(a) == "" {
			t.Errorf("the group with the name %q (%s) counts as a private chat", title, conn.ID)
		}
	}
}
