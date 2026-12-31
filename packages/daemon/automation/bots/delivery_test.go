//go:build !js

package bots

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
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

func TestAccessRuleAddedTwiceCanBeRemoved(t *testing.T) {
	svc, _ := newTestBotsService(t)
	bot, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Guard"})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := svc.AddAccessRule(protocol.BotAccessRule{BotID: bot.ID, Source: protocol.BotConnectorSlack, Principal: "maya"}); err != nil {
			t.Fatal(err)
		}
	}
	rules, err := svc.ListAccessRules(bot.ID)
	if err != nil || len(rules) != 1 {
		t.Fatalf("rules = %+v, err=%v", rules, err)
	}
	if err := svc.RemoveAccessRule(rules[0].ID); err != nil {
		t.Fatalf("remove the listed rule: %v", err)
	}
	if allowed, err := svc.CheckCallerAllowed(bot.ID, protocol.BotConnectorSlack, "maya", false); err != nil || allowed {
		t.Fatalf("maya may still ask: %v, err=%v", allowed, err)
	}
}

func TestReassigningToAPausedBotSaysThatItDidNotStart(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	_, bots := f.group(t, "Ann", "Bob")
	paused := true
	if _, err := f.svc.UpdateBot(protocol.BotUpdateRequest{BotID: bots[1].ID, Paused: &paused}); err != nil {
		t.Fatal(err)
	}
	item, err := f.svc.UpsertItem(protocol.BotItem{BotID: bots[0].ID, Title: "Triage", Status: protocol.BotItemInProgress})
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.ReassignItem(t.Context(), protocol.BotItemReassignRequest{ItemID: item.ID, AssigneeType: "bot", AssigneeID: bots[1].ID})
	if err != nil {
		t.Fatal(err)
	}
	if got.BotID != bots[1].ID || got.Status != protocol.BotItemWaiting || !strings.Contains(got.WaitReason, "paused") {
		t.Fatalf("item handed to a paused bot = %s in status %s, wait reason %q", got.BotID, got.Status, got.WaitReason)
	}
}

func TestSlackMessageIsDeliveredOnce(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	_, bots := f.group(t, "Ann")
	if _, err := f.svc.AddAccessRule(protocol.BotAccessRule{BotID: bots[0].ID, Source: protocol.BotConnectorSlack, Principal: "U1"}); err != nil {
		t.Fatal(err)
	}
	conn, err := f.svc.UpsertConnector(protocol.BotConnector{BotID: bots[0].ID, Kind: protocol.BotConnectorSlack, Enabled: true, SigningSecret: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	deliver := func(event, ts string) (ConnectorDeliveryResult, error) {
		body := []byte(`{"type":"event_callback","event":{"type":"` + event + `","user":"U1","channel":"C1","text":"<@BOT> hello","ts":"` + ts + `"}}`)
		mac := hmac.New(sha256.New, []byte("test-key"))
		mac.Write(body)
		header := http.Header{}
		header.Set("X-Kaji-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		return f.svc.HandleConnectorDelivery(t.Context(), bots[0].ID, conn.ID, header, body)
	}
	if res, err := deliver("app_mention", "1.1"); err != nil || res.Chat == nil {
		t.Fatalf("first delivery = %+v, err=%v", res, err)
	}
	// Slack sends a mention in a channel the app reads as two events, and sends either again when the answer took over three seconds.
	for _, event := range []string{"message", "app_mention"} {
		if res, err := deliver(event, "1.1"); err != nil || res.Chat != nil || !res.Ignored {
			t.Fatalf("%s of the same message woke the bot again: %+v, err=%v", event, res, err)
		}
	}
	if res, err := deliver("message", "1.2"); err != nil || res.Chat == nil {
		t.Fatalf("the next message was dropped: %+v, err=%v", res, err)
	}
	setPaused := func(paused bool) {
		t.Helper()
		if _, err := f.svc.UpdateBot(protocol.BotUpdateRequest{BotID: bots[0].ID, Paused: &paused}); err != nil {
			t.Fatal(err)
		}
	}
	setPaused(true)
	if _, err := deliver("message", "1.3"); err == nil {
		t.Fatal("a paused bot took a message")
	}
	setPaused(false)
	if res, err := deliver("message", "1.3"); err != nil || res.Chat == nil {
		t.Fatalf("the retry of a message that was never taken was dropped: %+v, err=%v", res, err)
	}
}

func TestSignedEventWakesTheBotOnce(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	_, bots := f.group(t, "Ann")
	for _, tc := range []struct {
		kind             protocol.BotConnectorKind
		signed, id, body string
	}{
		{protocol.BotConnectorGitHub, "X-Hub-Signature-256", "X-GitHub-Delivery", `{"action":"opened","repository":{"full_name":"acme/site"},"sender":{"login":"maya"},"issue":{"number":%d,"title":"Broken link"}}`},
		{protocol.BotConnectorLinear, "Linear-Signature", "Linear-Delivery", `{"action":"create","type":"Issue","actor":{"name":"Maya"},"data":{"identifier":"WEB-%d","title":"Broken link"}}`},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			conn, err := f.svc.UpsertConnector(protocol.BotConnector{BotID: bots[0].ID, Kind: tc.kind, Enabled: true, SigningSecret: "test-key"})
			if err != nil {
				t.Fatal(err)
			}
			deliver := func(id string, number int) (ConnectorDeliveryResult, error) {
				body := fmt.Appendf(nil, tc.body, number)
				mac := hmac.New(sha256.New, []byte("test-key"))
				mac.Write(body)
				header := http.Header{}
				header.Set(tc.signed, "sha256="+hex.EncodeToString(mac.Sum(nil)))
				header.Set("X-GitHub-Event", "issues")
				header.Set(tc.id, id)
				return f.svc.HandleConnectorDelivery(t.Context(), bots[0].ID, conn.ID, header, body)
			}
			setPaused := func(paused bool) {
				t.Helper()
				if _, err := f.svc.UpdateBot(protocol.BotUpdateRequest{BotID: bots[0].ID, Paused: &paused}); err != nil {
					t.Fatal(err)
				}
			}
			setPaused(true)
			if _, err := deliver("d-1", 1); err == nil {
				t.Fatal("a paused bot took an event")
			}
			setPaused(false)
			if res, err := deliver("d-1", 1); err != nil || res.Chat == nil {
				t.Fatalf("the retry of an event that was never taken was dropped: %+v, err=%v", res, err)
			}
			// The delivery id is not signed: somebody who recorded a delivery can send it again under another one.
			for _, id := range []string{"d-1", "d-2"} {
				if res, err := deliver(id, 1); err != nil || res.Chat != nil || !res.Ignored {
					t.Fatalf("the same event as %s woke the bot again: %+v, err=%v", id, res, err)
				}
			}
			if res, err := deliver("d-3", 2); err != nil || res.Chat == nil {
				t.Fatalf("the next event was dropped: %+v, err=%v", res, err)
			}
		})
	}
}

// Linear puts the team of a comment into its issue, and an older payload names the issue only by its address.
func TestLinearConnectorKeepsToItsTeam(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	_, bots := f.group(t, "Ann")
	for name, tc := range map[string]struct {
		// team is the filter of the connector, WEB when empty.
		team    string
		body    string
		ignored bool
		// said is a part of what the bot is told.
		said string
	}{
		"issue":                         {body: `{"type":"Issue","data":{"identifier":"WEB-1","title":"Broken link","team":{"key":"WEB","name":"Website"}}}`, said: "Issue: WEB-1 Broken link"},
		"issue of another team":         {body: `{"type":"Issue","data":{"identifier":"OPS-1","title":"Disk full","team":{"key":"OPS","name":"Operations"}}}`, ignored: true},
		"comment":                       {body: `{"type":"Comment","data":{"body":"Any news?","issue":{"identifier":"WEB-2","title":"Slow page","team":{"key":"WEB","name":"Website"}}}}`, said: "Issue: WEB-2 Slow page"},
		"comment of another team":       {body: `{"type":"Comment","data":{"body":"Any news?","issue":{"identifier":"OPS-2","title":"Disk full","team":{"key":"OPS","name":"Operations"}}}}`, ignored: true},
		"identifier alone":              {body: `{"type":"Comment","data":{"body":"And now?","issue":{"identifier":"WEB-3"}}}`, said: "Team: WEB"},
		"identifier of another team":    {body: `{"type":"Comment","data":{"body":"And now?","issue":{"identifier":"OPS-3"}}}`, ignored: true},
		"address of another team":       {body: `{"type":"Comment","url":"https://linear.app/acme/issue/OPS-4/disk-full#comment-1","data":{"body":"Well?","issue":{"title":"Disk full"}}}`, ignored: true},
		"team by its name":              {team: "Website", body: `{"type":"Comment","data":{"body":"And now?","issue":{"identifier":"WEB-5","team":{"key":"WEB","name":"Website"}}}}`, said: "Issue: WEB-5"},
		"another team than the name":    {team: "Website", body: `{"type":"Comment","data":{"body":"And now?","issue":{"identifier":"OPS-5","team":{"key":"OPS","name":"Operations"}}}}`, ignored: true},
		"identifier alone for a name":   {team: "Website", body: `{"type":"Comment","data":{"body":"And now?","issue":{"identifier":"WEB-6"}}}`, said: "Issue: WEB-6"},
		"address alone for a name":      {team: "Website", body: `{"type":"Comment","url":"https://linear.app/acme/issue/WEB-7/slow-page","data":{"body":"Well?"}}`, said: "Linear Comment"},
		"identifier and another name":   {team: "Website", body: `{"type":"Comment","data":{"body":"And now?","issue":{"identifier":"OPS-8","team":{"name":"Operations"}}}}`, ignored: true},
		"key in lower case":             {team: "web", body: `{"type":"Comment","data":{"body":"And now?","issue":{"identifier":"WEB-9"}}}`, said: "Team: WEB"},
		"another team than that key":    {team: "web", body: `{"type":"Comment","data":{"body":"And now?","issue":{"identifier":"OPS-9"}}}`, ignored: true},
		"address of another than that":  {team: "web", body: `{"type":"Comment","url":"https://linear.app/acme/issue/OPS-10/disk-full#comment-1","data":{"body":"Well?"}}`, ignored: true},
		"a team of a shorter key":       {team: "web", body: `{"type":"Comment","data":{"body":"And now?","issue":{"identifier":"WE-9"}}}`, ignored: true},
		"short name in lower case":      {team: "web", body: `{"type":"Comment","data":{"body":"And now?","issue":{"identifier":"FE-11","team":{"key":"FE","name":"Web"}}}}`, said: "Issue: FE-11"},
		"name in lower case":            {team: "website", body: `{"type":"Comment","data":{"body":"And now?","issue":{"identifier":"WEB-12"}}}`, said: "Issue: WEB-12"},
		"another than a lower name":     {team: "website", body: `{"type":"Comment","data":{"body":"And now?","issue":{"identifier":"OPS-12"}}}`, ignored: true},
		"name with a key of its own":    {team: "Website", body: `{"type":"Comment","data":{"body":"And now?","issue":{"identifier":"MKT-13"}}}`, said: "Issue: MKT-13"},
		"an event that names no team":   {body: `{"type":"Project","data":{"name":"Relaunch"}}`, said: "Linear Project"},
		"a project with a telling name": {body: `{"type":"Project","url":"https://linear.app/acme/project/issue-7","data":{"name":"Relaunch 2"}}`, said: "Linear Project"},
	} {
		t.Run(name, func(t *testing.T) {
			conn, err := f.svc.UpsertConnector(protocol.BotConnector{BotID: bots[0].ID, Kind: protocol.BotConnectorLinear, Enabled: true, ChannelOrRepo: firstNonEmpty(tc.team, "WEB"), SigningSecret: "test-key"})
			if err != nil {
				t.Fatal(err)
			}
			mac := hmac.New(sha256.New, []byte("test-key"))
			mac.Write([]byte(tc.body))
			header := http.Header{}
			header.Set("Linear-Signature", hex.EncodeToString(mac.Sum(nil)))
			res, err := f.svc.HandleConnectorDelivery(t.Context(), bots[0].ID, conn.ID, header, []byte(tc.body))
			if err != nil || res.Ignored != tc.ignored {
				t.Fatalf("delivery = %+v, %v", res, err)
			}
			if tc.ignored {
				return
			}
			tl, err := f.svc.deps.Sessions.FetchTimeline(protocol.FetchTimelineRequest{SessionID: res.Chat.Session.ID, Limit: 100})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(tl.Rows, func(r protocol.TimelineRow) bool { return strings.Contains(r.Item.Text, tc.said) }) {
				t.Errorf("the bot did not hear %q: %+v", tc.said, tl.Rows)
			}
		})
	}
}

func TestImportKeepsEveryNote(t *testing.T) {
	svc, _ := newTestBotsService(t)
	src := filepath.Join(t.TempDir(), "éclair-bot")
	notes := map[string]string{
		"work/todo.md":          "Ship the release",
		"home/todo.md":          "Water the plants",
		"会议记录.md":               "Weekly sync on Monday",
		"客户.md":                 "Call back on Tuesday",
		"skills/审查/SKILL.md":    "Review the diff",
		"skills/release/run.md": "Tag the release",
	}
	for name, body := range notes {
		path := filepath.Join(src, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	plan, err := svc.ScanImport(protocol.BotImportScanRequest{SourceDir: src})
	if err != nil {
		t.Fatal(err)
	}
	if plan.SuggestedName != "Éclair Bot" {
		t.Errorf("suggested name = %q", plan.SuggestedName)
	}
	res, err := svc.ApplyImport(protocol.BotImportApplyRequest{SourceDir: src, Name: "Imported"})
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, topic := range res.Memory.Topics {
		kept = append(kept, topic.Content)
	}
	for _, skill := range res.Memory.Skills {
		kept = append(kept, skill.Content)
	}
	for name, body := range notes {
		if !slices.Contains(kept, body) {
			t.Errorf("%s was not imported", name)
		}
	}
}

// TestEventIsTakenAfterItsReceiptCouldNotBeSaved: a delivery leaves two receipts, and one that stays without the other must not turn the sender's retry away.
func TestEventIsTakenAfterItsReceiptCouldNotBeSaved(t *testing.T) {
	home := t.TempDir()
	f := newGroupFixtureAt(t, home, func(context.Context, string) string { return "ok" })
	_, bots := f.group(t, "Ann")
	conn, err := f.svc.UpsertConnector(protocol.BotConnector{BotID: bots[0].ID, Kind: protocol.BotConnectorGitHub, Enabled: true, SigningSecret: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(home, "kaji.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	deliver := func() (ConnectorDeliveryResult, error) {
		body := []byte(`{"action":"opened","repository":{"full_name":"acme/site"},"sender":{"login":"maya"},"issue":{"number":7,"title":"Broken link"}}`)
		mac := hmac.New(sha256.New, []byte("test-key"))
		mac.Write(body)
		header := http.Header{}
		header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		header.Set("X-GitHub-Event", "issues")
		header.Set("X-GitHub-Delivery", "d-1")
		return f.svc.HandleConnectorDelivery(t.Context(), bots[0].ID, conn.ID, header, body)
	}
	if _, err := db.Exec(`CREATE TRIGGER no_receipt BEFORE INSERT ON webhook_deliveries WHEN NEW.delivery_id LIKE 'id:%' BEGIN SELECT RAISE(ABORT, 'disk is full'); END`); err != nil {
		t.Fatal(err)
	}
	if res, err := deliver(); err == nil {
		t.Fatalf("delivery without a receipt = %+v", res)
	}
	if _, err := db.Exec(`DROP TRIGGER no_receipt`); err != nil {
		t.Fatal(err)
	}
	if res, err := deliver(); err != nil || res.Chat == nil {
		t.Fatalf("the retry of an event that was never taken was dropped: %+v, err=%v", res, err)
	}
	if res, err := deliver(); err != nil || res.Chat != nil || !res.Ignored {
		t.Fatalf("the event woke the bot again: %+v, err=%v", res, err)
	}
}
