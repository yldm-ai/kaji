//go:build !js

package bots

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func scanBot(t *testing.T, fs *fakeFeishu) (*groupFixture, protocol.Bot) {
	t.Helper()
	f := newGroupFixture(t, func(context.Context, string) string { return "answer" })
	f.svc.deps.ChatServer = fs.URL
	f.svc.Start()
	t.Cleanup(f.svc.Close)
	b, err := f.svc.CreateBot(protocol.BotCreateRequest{Name: "Helper", Provider: "grouptest"})
	if err != nil {
		t.Fatal(err)
	}
	return f, b
}

func startScan(t *testing.T, f *groupFixture, b protocol.Bot) protocol.BotConnectorScanStartResponse {
	t.Helper()
	scan, err := f.svc.StartConnectorScan(t.Context(), protocol.BotConnector{BotID: b.ID, Kind: protocol.BotConnectorFeishu, Enabled: true, ChannelOrRepo: "oc_2"})
	if err != nil {
		t.Fatal(err)
	}
	return scan
}

func confirmed(brand string) *map[string]any {
	return &map[string]any{"client_id": feishuApp, "client_secret": feishuSecret, "user_info": map[string]string{"open_id": "ou_7", "tenant_brand": brand}}
}

func TestFeishuByQRCode(t *testing.T) {
	for brand, kind := range map[string]protocol.BotConnectorKind{"feishu": protocol.BotConnectorFeishu, "lark": protocol.BotConnectorLark} {
		t.Run(brand, func(t *testing.T) {
			fs := newFakeFeishu(t)
			f, b := scanBot(t, fs)
			scan := startScan(t, f, b)
			page, err := url.Parse(scan.URL)
			if err != nil || page.Query().Get("user_code") != "ABCD" || page.Query().Get("name") != "Helper" || page.Query().Get("addons") == "" || scan.ExpiresIn != 600 {
				t.Fatalf("scan = %+v, %v", scan, err)
			}
			// A phone that shows Feishu instead of Kaji loses its connection. The scan goes on.
			away, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
			defer cancel()
			if _, err := f.svc.FinishConnectorScan(away, protocol.BotConnectorScanFinishRequest{ID: scan.ID}); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("an unconfirmed scan ended: %v", err)
			}
			fs.confirmed.Store(confirmed(brand))
			res, err := f.svc.FinishConnectorScan(t.Context(), protocol.BotConnectorScanFinishRequest{ID: scan.ID})
			if err != nil || res.Connector == nil || res.Connector.Kind != kind || res.Connector.AppID != feishuApp || res.Connector.ChannelOrRepo != "oc_2" {
				t.Fatalf("finish = %+v, %v", res, err)
			}
			if out, _ := json.Marshal(res); strings.Contains(string(out), feishuSecret) {
				t.Errorf("the secret left the daemon: %s", out)
			}
			// It signs in with the secret it got.
			waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.Problem == "" && c.OpenURL != "" })
			// Whoever scanned it may not ask the bot because of that.
			if rules, err := f.svc.ListAccessRules(b.ID); err != nil || len(rules) != 0 {
				t.Errorf("rules = %+v, %v", rules, err)
			}
		})
	}
}

func TestFeishuQRCodeWithoutAnApp(t *testing.T) {
	fs := newFakeFeishu(t)
	f, b := scanBot(t, fs)
	for answer, want := range map[string]string{"access_denied": protocol.BotConnectorScanDenied, "expired_token": protocol.BotConnectorScanExpired} {
		fs.confirmed.Store(&map[string]any{"error": answer})
		res, err := f.svc.FinishConnectorScan(t.Context(), protocol.BotConnectorScanFinishRequest{ID: startScan(t, f, b).ID})
		if err != nil || res.Problem != want || res.Connector != nil {
			t.Errorf("%s: %+v, %v", answer, res, err)
		}
	}

	fs.confirmed.Store(nil)
	replaced, scan := startScan(t, f, b), startScan(t, f, b)
	if _, err := f.svc.FinishConnectorScan(t.Context(), protocol.BotConnectorScanFinishRequest{ID: replaced.ID}); !errors.Is(err, errScanOver) {
		t.Errorf("the first of two codes: %v", err)
	}
	if _, err := f.svc.FinishConnectorScan(t.Context(), protocol.BotConnectorScanFinishRequest{ID: scan.ID, Cancel: true}); err != nil {
		t.Fatal(err)
	}
	fs.confirmed.Store(confirmed("feishu"))
	if _, err := f.svc.FinishConnectorScan(t.Context(), protocol.BotConnectorScanFinishRequest{ID: scan.ID}); err == nil {
		t.Error("a cancelled code is still in use")
	}
	time.Sleep(1200 * time.Millisecond)
	if conns, err := f.svc.ListConnectors(b.ID); err != nil || len(conns) != 0 {
		t.Errorf("connectors = %+v, %v", conns, err)
	}
}
