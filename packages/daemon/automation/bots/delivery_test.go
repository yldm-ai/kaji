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
