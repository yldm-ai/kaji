//go:build !js

package bots

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPersonAloneWithTheBotStaysInTheirChat has two people write to a bot alone. Only the one whom the owner lets reach everything gets work done in other projects.
func TestPersonAloneWithTheBotStaysInTheirChat(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, conn := telegramBot(t, tg, func(string) string { return "answer" }, protocol.BotConnector{})
	allowTelegram(t, f, b, "7")
	allowTelegram(t, f, b, "8")
	f.svc.deps.CreateWorkspace = func(context.Context, protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
		return protocol.CreateWorkspaceResponse{Workspace: protocol.Workspace{ID: "ws-new", Cwd: t.TempDir(), Kind: protocol.WorkspaceKindWorktree}}, nil
	}
	secret, err := f.svc.deps.Store.SaveProject(protocol.Project{ID: "pr-secret", Name: "Secret", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	// sessionOf writes as a person and returns the session that answered.
	sessionOf := func(person int64) protocol.SessionSnapshot {
		t.Helper()
		tg.write(person, person, "hello")
		tg.answer(t)
		a, ok := f.svc.chatSession(fmt.Sprintf("%s:%d:", conn.ID, person), func(protocol.SessionSnapshot) bool { return true })
		if !ok {
			t.Fatalf("no session of %d", person)
		}
		return a
	}
	worker := func(a protocol.SessionSnapshot) error {
		_, err := f.svc.SpawnWorker(t.Context(), protocol.BotWorkerSpawnRequest{BotID: b.ID, ProjectID: secret.ID, Prompt: "Read the plans", CallerSessionID: a.ID})
		return err
	}
	if a := sessionOf(7); GroupChat(a) != "" || worker(a) != nil {
		t.Errorf("the first person is kept to %q", GroupChat(a))
	}
	a := sessionOf(8)
	if GroupChat(a) != conn.ID+":8" {
		t.Errorf("the second person is kept to %q", GroupChat(a))
	}
	if err := worker(a); err == nil || !strings.Contains(err.Error(), "Who can ask") {
		t.Errorf("a worker in another project for the second person: %v", err)
	}
	if held, _ := f.svc.GetBot(b.ID); held.Held.Address != conn.ID+":8" || held.Held.Source != "Telegram Person 8" {
		t.Errorf("the owner hears of %+v", held.Held)
	}
	// Neither can go on with the conversation of the other.
	tg.write(8, 8, "/threads")
	if list := tg.answer(t)["text"]; strings.Contains(list, "#2") || strings.Count(list, "#") != 1 {
		t.Errorf("the second person sees %s", list)
	}
	tg.write(8, 8, "/continue 2")
	if m := tg.answer(t)["text"]; !strings.Contains(m, "no such conversation") {
		t.Errorf("the second person continues: %s", m)
	}

	rules, err := f.svc.ListAccessRules(b.ID)
	if err != nil || len(rules) != 2 {
		t.Fatalf("rules = %+v, %v", rules, err)
	}
	for _, reach := range []protocol.BotReach{protocol.BotReachAll, protocol.BotReachChat} {
		rules[1].Reach = reach
		if _, err := f.svc.AddAccessRule(rules[1]); err != nil {
			t.Fatal(err)
		}
		// The conversation that is open already is held to the choice too.
		if a := sessionOf(8); (GroupChat(a) == "") != (reach == protocol.BotReachAll) || (worker(a) == nil) != (reach == protocol.BotReachAll) {
			t.Errorf("with the reach %q the person is kept to %q", reach, GroupChat(a))
		}
	}
}

// TestSlackColleagueAloneWithTheApp keeps the direct messages of a colleague to the project of the connector.
func TestSlackColleagueAloneWithTheApp(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	_, bots := f.group(t, "Ann")
	b := bots[0]
	for _, who := range []string{"U1", "U2"} {
		if _, err := f.svc.AddAccessRule(protocol.BotAccessRule{BotID: b.ID, Source: protocol.BotConnectorSlack, Principal: who}); err != nil {
			t.Fatal(err)
		}
	}
	conn, err := f.svc.UpsertConnector(protocol.BotConnector{BotID: b.ID, Kind: protocol.BotConnectorSlack, Enabled: true, SigningSecret: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	for who, kept := range map[string]string{"U1": "", "U2": conn.ID} {
		body := fmt.Appendf(nil, `{"type":"event_callback","event":{"type":"message","user":%q,"channel":"D%s","channel_type":"im","text":"What did the owner write?","ts":"%s"}}`, who, who, who)
		res, err := f.svc.HandleConnectorDelivery(t.Context(), b.ID, conn.ID, http.Header{"X-Kaji-Signature-256": {signedBy("test-key", body)}}, body)
		if err != nil || res.Chat == nil {
			t.Fatalf("delivery of %s = %+v, %v", who, res, err)
		}
		if a, _ := f.svc.deps.Sessions.Get(res.Chat.Session.ID); GroupChat(a) != kept {
			t.Errorf("%s is kept to %q, want %q", who, GroupChat(a), kept)
		}
	}
}

func TestReachOfRules(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	_, bots := f.group(t, "Ann", "Ben")
	// Rules from before a person had a reach.
	for _, r := range []protocol.BotAccessRule{
		{ID: "r1", Source: protocol.BotConnectorGitHub, Principal: "maya"},
		{ID: "r2", Source: protocol.BotConnectorTelegram, Principal: "*"},
		{ID: "r3", Source: protocol.BotConnectorTelegram, Principal: "7"},
		{ID: "r4", Source: protocol.BotConnectorDiscord, Principal: "@maya"},
	} {
		r.BotID = bots[0].ID
		if _, err := f.svc.deps.Store.SaveBotAccessRule(r); err != nil {
			t.Fatal(err)
		}
	}
	check := func(bot string, want map[string]protocol.BotReach) {
		t.Helper()
		rules, err := f.svc.ListAccessRules(bot)
		if err != nil || len(rules) != len(want) {
			t.Fatalf("rules = %+v, %v", rules, err)
		}
		for _, r := range rules {
			if r.Reach != want[r.ID] {
				t.Errorf("%s (%s) reaches %q, want %q", r.ID, r.Principal, r.Reach, want[r.ID])
			}
		}
	}
	f.svc.settleOldReach()
	check(bots[0].ID, map[string]protocol.BotReach{"r1": "", "r2": "", "r3": protocol.BotReachAll, "r4": protocol.BotReachChat})
	// Without the first person the next one does not take their place.
	if err := f.svc.RemoveAccessRule("r3"); err != nil {
		t.Fatal(err)
	}
	f.svc.settleOldReach()
	check(bots[0].ID, map[string]protocol.BotReach{"r1": "", "r2": "", "r4": protocol.BotReachChat})

	add := func(r protocol.BotAccessRule) error {
		r.BotID = bots[1].ID
		_, err := f.svc.AddAccessRule(r)
		return err
	}
	for _, r := range []protocol.BotAccessRule{
		{ID: "a1", Source: protocol.BotConnectorTelegram, Principal: "*"},
		{ID: "a2", Source: protocol.BotConnectorTelegram, Principal: "7"},
		{ID: "a3", Source: protocol.BotConnectorSlack, Principal: "U1"},
		// The same person once more, in the way the terminal adds them.
		{ID: "a4", Source: protocol.BotConnectorTelegram, Principal: "7", MayDecide: true},
	} {
		if err := add(r); err != nil {
			t.Fatal(err)
		}
	}
	check(bots[1].ID, map[string]protocol.BotReach{"a1": "", "a4": protocol.BotReachAll, "a3": protocol.BotReachChat})
	for _, r := range []protocol.BotAccessRule{
		{Source: protocol.BotConnectorTelegram, Principal: "*", Reach: protocol.BotReachAll},
		{Source: protocol.BotConnectorGitHub, Principal: "maya", Reach: protocol.BotReachAll},
		{Source: protocol.BotConnectorTelegram, Principal: "9", Reach: "everything"},
	} {
		if err := add(r); err == nil {
			t.Errorf("%s %s may reach %q", r.Source, r.Principal, r.Reach)
		}
	}
}

func signedBy(key string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}
