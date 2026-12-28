//go:build !js

package bots

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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
// TestGroupAsksForAProject refuses a project in a group and in its topics, which the owner hears of once, and not when a project is set or a person is alone with the bot.
func TestGroupAsksForAProject(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, conn := telegramBot(t, tg, func(string) string { return "answer" }, protocol.BotConnector{})
	allowTelegram(t, f, b, "7")
	f.svc.deps.CreateWorkspace = func(context.Context, protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
		return protocol.CreateWorkspaceResponse{Workspace: protocol.Workspace{ID: "ws-new", Cwd: t.TempDir(), Kind: protocol.WorkspaceKindWorktree}}, nil
	}
	shop := chatProject(t, f)
	secret, err := f.svc.deps.Store.SaveProject(protocol.Project{ID: "pr-secret", Name: "Secret", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	held := func() protocol.BotHeldWork {
		t.Helper()
		got, err := f.svc.GetBot(b.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.Held
	}
	spawn := func(a protocol.SessionSnapshot, project string, refused bool) {
		t.Helper()
		if _, err := f.svc.SpawnWorker(t.Context(), protocol.BotWorkerSpawnRequest{BotID: b.ID, ProjectID: project, Prompt: "Fix it", CallerSessionID: a.ID}); (err != nil) != refused {
			t.Errorf("a worker for %q: %v", project, err)
		}
	}
	group := map[string]any{"title": "Family"}

	alone := groupSession(t, tg, f, 7, nil)
	spawn(alone, secret.ID, false)
	a := groupSession(t, tg, f, -1, group)
	spawn(a, "", false)
	if h := held(); h != (protocol.BotHeldWork{}) {
		t.Errorf("held without a refusal: %+v", h)
	}
	spawn(a, secret.ID, true)
	if h := held(); h.Address != chatAddress(conn.ID, chatapp.Address{Chat: "-1"}) || h.Source != "Telegram Family" || h.At.IsZero() {
		t.Fatalf("held = %+v", h)
	}
	if err := f.svc.SettleHeld(b.ID, held().Address); err != nil || held().Address != "" {
		t.Fatalf("the owner has seen it: %v, %+v", err, held())
	}
	spawn(a, secret.ID, true)
	if held().Address != "" {
		t.Error("the owner hears of it twice")
	}

	// Another group is told of on its own, and a project for it ends that.
	other := groupSession(t, tg, f, -2, map[string]any{"title": "Work"})
	spawn(other, secret.ID, true)
	if h := held(); h.Source != "Telegram Work" {
		t.Fatalf("held = %+v", h)
	}
	if _, err := f.svc.SetChat(protocol.BotChatSetRequest{Address: chatAddress(conn.ID, chatapp.Address{Chat: "-2"}), ProjectID: shop.ID}); err != nil || held().Address != "" {
		t.Fatalf("the choice did not end the notice: %v", err)
	}
	other = groupSession(t, tg, f, -2, map[string]any{"title": "Work"})
	spawn(other, secret.ID, true)
	if held().Address != "" {
		t.Error("the owner hears of a group whose project is chosen")
	}
	if _, err := f.svc.SetChat(protocol.BotChatSetRequest{Address: chatAddress(conn.ID, chatapp.Address{Chat: "-2"}), ProjectID: protocol.BotOwnFolder}); err == nil {
		t.Error("a chat took the choice that only connectors have")
	}
}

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

// TestConnectorHasAProject holds what Slack, GitHub, Linear and a webhook send to the project of their connector, and to the bot's own folder without one.
func TestConnectorHasAProject(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	_, bots := f.group(t, "Ann")
	b := bots[0]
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
	if _, err := f.svc.AddAccessRule(protocol.BotAccessRule{BotID: b.ID, Source: protocol.BotConnectorSlack, Principal: "U1"}); err != nil {
		t.Fatal(err)
	}
	n := 0
	for kind, text := range map[protocol.BotConnectorKind]string{
		protocol.BotConnectorSlack:   `{"type":"event_callback","event":{"type":"message","user":"U1","channel":"C1","channel_type":"channel","text":"work in Secret","ts":"%d"}}`,
		protocol.BotConnectorGitHub:  `{"action":"opened","repository":{"full_name":"acme/site"},"sender":{"login":"maya"},"issue":{"number":%d,"title":"Broken link"}}`,
		protocol.BotConnectorLinear:  `{"action":"create","type":"Issue","actor":{"name":"Maya"},"data":{"identifier":"WEB-%d","title":"Broken link"}}`,
		protocol.BotConnectorWebhook: `{"alert":%d}`,
	} {
		t.Run(string(kind), func(t *testing.T) {
			// What the caller of the upsert says about the project does not count: that needs another right.
			conn, err := f.svc.UpsertConnector(protocol.BotConnector{BotID: b.ID, Kind: kind, Enabled: true, SigningSecret: "test-key", ProjectID: secret.ID})
			if err != nil || conn.ProjectID != "" {
				t.Fatalf("connector = %+v, %v", conn, err)
			}
			deliver := func(text string) protocol.SessionSnapshot {
				t.Helper()
				n++
				body := fmt.Appendf(nil, text, n)
				mac := hmac.New(sha256.New, []byte("test-key"))
				mac.Write(body)
				header := http.Header{}
				header.Set("X-Kaji-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
				res, err := f.svc.HandleConnectorDelivery(t.Context(), b.ID, conn.ID, header, body)
				if err != nil || res.Chat == nil {
					t.Fatalf("delivery = %+v, %v", res, err)
				}
				a, _ := f.svc.deps.Sessions.Get(res.Chat.Session.ID)
				return a
			}
			spawn := func(a protocol.SessionSnapshot, project string) error {
				made = nil
				_, err := f.svc.SpawnWorker(t.Context(), protocol.BotWorkerSpawnRequest{BotID: b.ID, ProjectID: project, Prompt: "Fix the link", CallerSessionID: a.ID})
				return err
			}
			if a := deliver(text); a.Cwd != b.Dir || spawn(a, secret.ID) == nil || spawn(a, shop.ID) == nil || spawn(a, "") != nil || len(made) > 0 {
				t.Errorf("without a project the event is answered in %s, workspaces %+v", a.Cwd, made)
			}

			set, err := f.svc.SetChat(protocol.BotChatSetRequest{Address: conn.ID, ProjectID: shop.ID, Prompt: "Be brief."})
			if err != nil || set.ProjectID != shop.ID {
				t.Fatalf("setting = %+v, %v", set, err)
			}
			conns, err := f.svc.ListConnectors(b.ID)
			i := slices.IndexFunc(conns, func(c protocol.BotConnector) bool { return c.ID == conn.ID })
			if err != nil || i < 0 || conns[i].ProjectID != shop.ID || conns[i].Prompt != "Be brief." {
				t.Fatalf("connectors = %+v, %v", conns, err)
			}
			a := deliver(text)
			if a.Cwd != shop.Path || spawn(a, secret.ID) == nil {
				t.Errorf("the event is answered in %s, workspaces %+v", a.Cwd, made)
			}
			if err := spawn(a, ""); err != nil || len(made) != 1 || made[0].ProjectID != shop.ID {
				t.Errorf("a worker of the project: %v, workspaces %+v", err, made)
			}

			if kind == protocol.BotConnectorSlack {
				// A person alone with the app is no group.
				a := deliver(strings.Replace(text, `"channel_type":"channel"`, `"channel_type":"im"`, 1))
				if a.Cwd != b.Dir || spawn(a, secret.ID) != nil {
					t.Errorf("a direct message is answered in %s, workspaces %+v", a.Cwd, made)
				}
			}
		})
	}
	if list, err := f.svc.ListChats(b.ID); err != nil || len(list) != 0 {
		t.Errorf("a connector counts as a chat to write to: %+v, %v", list, err)
	}
}

// TestRepositoryChoosesTheProject delivers GitHub events whose repository one project has, several have, and none has.
func TestRepositoryChoosesTheProject(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	_, bots := f.group(t, "Ann")
	b := bots[0]
	add := func(id, remote string) protocol.Project {
		t.Helper()
		p, err := f.svc.deps.Store.SaveProject(protocol.Project{ID: id, Name: id, Path: t.TempDir(), RemoteURL: remote})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	site := add("pr-site", "git@github.com:Acme/Site.git")
	company := add("pr-company", "https://git.example.com/acme/tools.git")
	add("pr-twin-1", "https://github.com/acme/twin")
	add("pr-twin-2", "git@github.com:acme/twin.git")
	// The same name elsewhere is another repository.
	add("pr-elsewhere", "https://gitlab.com/acme/docs.git")
	connect := func(kind protocol.BotConnectorKind, repo string) protocol.BotConnector {
		t.Helper()
		conn, err := f.svc.UpsertConnector(protocol.BotConnector{BotID: b.ID, Kind: kind, Enabled: true, SigningSecret: "test-key", ChannelOrRepo: repo, DefaultProjectID: "pr-elsewhere"})
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	n := 0
	deliver := func(conn protocol.BotConnector, repo, page string) protocol.SessionSnapshot {
		t.Helper()
		n++
		body := fmt.Appendf(nil, `{"action":"opened","repository":{"full_name":%q,"html_url":%q},"issue":{"number":%d,"title":"see https://github.com/acme/site"}}`, repo, page, n)
		mac := hmac.New(sha256.New, []byte("test-key"))
		mac.Write(body)
		header := http.Header{}
		header.Set("X-Kaji-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		res, err := f.svc.HandleConnectorDelivery(t.Context(), b.ID, conn.ID, header, body)
		if err != nil || res.Chat == nil {
			t.Fatalf("delivery = %+v, %v", res, err)
		}
		a, _ := f.svc.deps.Sessions.Get(res.Chat.Session.ID)
		return a
	}
	held := func() protocol.BotHeldWork {
		t.Helper()
		got, err := f.svc.GetBot(b.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.Held
	}

	one, all := connect(protocol.BotConnectorGitHub, "acme/site"), connect(protocol.BotConnectorGitHub, "")
	if one.DefaultProjectID != site.ID || all.DefaultProjectID != "" {
		t.Errorf("defaults = %q and %q", one.DefaultProjectID, all.DefaultProjectID)
	}
	if twin := connect(protocol.BotConnectorGitHub, "acme/twin"); twin.DefaultProjectID != "" {
		t.Errorf("a repository of two projects has the default %q", twin.DefaultProjectID)
	}
	if slack := connect(protocol.BotConnectorSlack, "acme/site"); slack.DefaultProjectID != "" {
		t.Errorf("a Slack channel has the default %q", slack.DefaultProjectID)
	}

	a := deliver(one, "acme/site", "https://github.com/acme/site")
	if a.Cwd != site.Path {
		t.Errorf("the event is answered in %s", a.Cwd)
	}
	var made []protocol.CreateWorkspaceRequest
	f.svc.deps.CreateWorkspace = func(_ context.Context, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
		made = append(made, req)
		return protocol.CreateWorkspaceResponse{Workspace: protocol.Workspace{ID: "ws-new", Cwd: t.TempDir(), Kind: protocol.WorkspaceKindWorktree}}, nil
	}
	spawn := func(caller, project string) (protocol.BotWorkerSpawnResponse, error) {
		return f.svc.SpawnWorker(t.Context(), protocol.BotWorkerSpawnRequest{BotID: b.ID, ProjectID: project, Prompt: "Fix it", CallerSessionID: caller})
	}
	worker, err := spawn(a.ID, "")
	if err != nil || len(made) != 1 || made[0].ProjectID != site.ID {
		t.Fatalf("a worker of the default: %v, workspaces %+v", err, made)
	}
	if _, err := spawn(a.ID, company.ID); err == nil {
		t.Error("a worker went to another project")
	}
	// What a worker starts belongs to the same repository.
	if _, err := spawn(worker.Session.ID, ""); err != nil || len(made) != 2 || made[1].ProjectID != site.ID {
		t.Errorf("a worker of the worker: %v, workspaces %+v", err, made)
	}
	if a := deliver(all, "acme/tools", "https://git.example.com/acme/tools"); a.Cwd != company.Path {
		t.Errorf("the event of a GitHub of a company is answered in %s", a.Cwd)
	}
	if h := held(); h != (protocol.BotHeldWork{}) {
		t.Errorf("events with a project are held: %+v", h)
	}

	// Two projects, or one of the same name elsewhere, are no answer. The owner hears of it once.
	for _, repo := range []string{"acme/twin", "acme/docs", "acme/tools"} {
		if a := deliver(all, repo, ""); a.Cwd != b.Dir {
			t.Errorf("an event of %s is answered in %s", repo, a.Cwd)
		}
		if h := held(); h.Address != all.ID || h.Source != "GitHub acme/twin" || h.At.IsZero() {
			t.Fatalf("held = %+v", h)
		}
	}
	if err := f.svc.SettleHeld(b.ID, one.ID); err != nil || held().Address != all.ID {
		t.Errorf("another connector settled it: %v", err)
	}
	if err := f.svc.SettleHeld(b.ID, all.ID); err != nil || held().Address != "" {
		t.Errorf("the owner has seen it: %v, %+v", err, held())
	}
	if deliver(all, "acme/twin", ""); held().Address != "" {
		t.Error("the owner hears of it twice")
	}

	// The choice of the owner goes before the repository, also that of the bot's own folder.
	for _, project := range []protocol.Project{company, {ID: protocol.BotOwnFolder, Path: b.Dir}} {
		if _, err := f.svc.SetChat(protocol.BotChatSetRequest{Address: one.ID, ProjectID: project.ID}); err != nil {
			t.Fatal(err)
		}
		if a := deliver(one, "acme/site", "https://github.com/acme/site"); a.Cwd != project.Path || held().Address != "" {
			t.Errorf("with %s the event is answered in %s, held %+v", project.ID, a.Cwd, held())
		}
	}
	if _, err := spawn(a.ID, site.ID); err == nil {
		t.Error("a session from before the choice goes on in the project")
	}

	// A chosen project ends the notice, and when it is gone the owner hears of it again.
	hook := connect(protocol.BotConnectorWebhook, "")
	deliver(hook, "", "")
	if h := held(); h.Address != hook.ID || h.Source != "Webhook" {
		t.Fatalf("held = %+v", h)
	}
	if _, err := f.svc.SetChat(protocol.BotChatSetRequest{Address: hook.ID, ProjectID: company.ID}); err != nil || held().Address != "" {
		t.Fatalf("the choice did not end the notice: %v", err)
	}
	if err := f.svc.deps.Store.DeleteProject(company.ID); err != nil {
		t.Fatal(err)
	}
	if a := deliver(hook, "", ""); a.Cwd != b.Dir || held().Address != hook.ID {
		t.Errorf("without its project the event is answered in %s, held %+v", a.Cwd, held())
	}
	if err := f.svc.DeleteConnector(hook.ID); err != nil || held().Address != "" {
		t.Errorf("the notice outlives its connector: %v", err)
	}
}
