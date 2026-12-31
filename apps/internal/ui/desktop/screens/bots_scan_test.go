//go:build !js

package screens

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestFeishuByQRCode has Feishu make the app of a bot: a declined code leaves the form as it was, one that is cancelled or that a Lark account used is taken back at the host, and a confirmed one needs neither an App ID nor a secret.
func TestFeishuByQRCode(t *testing.T) {
	r, _ := startBotPages(t)
	type answer struct {
		res  protocol.BotConnectorScanFinishResponse
		fail string
	}
	answers := make(chan answer)
	r.Host.Always(protocol.MsgBotAppScanStartReq, protocol.BotConnectorScanStartResponse{ID: "scan", URL: "https://open.example.com/page/launcher?user_code=ABCD", ExpiresIn: 600})
	r.Host.Answer(protocol.MsgBotAppScanFinishReq, func(raw json.RawMessage) (any, string) {
		if strings.Contains(string(raw), "cancel") {
			return protocol.BotConnectorScanFinishResponse{}, ""
		}
		a := <-answers
		return a.res, a.fail
	})
	r.Post(func() {
		info := r.State.ServerInfo.GetUntracked()
		info.Features.ChatBots, info.Features.ChatApps = true, true
		r.State.ServerInfo.Set(info)
		r.State.Bots.SelectBot("luna")
		r.State.Bots.ActiveTab.Set(state.BotTabAccess)
	})
	r.WaitFor("id:bot-connector-kind", 5*time.Second)
	if r.Exists("id:bot-scan-btn") {
		t.Error("Slack offers a QR code")
	}
	r.Press("id:bot-connector-kind")
	r.Press("role:option >> text:Feishu")
	r.Type("id:bot-connector-target", "oc_2")
	r.Screenshot("bots/scan-form")

	r.Press("id:bot-scan-btn")
	r.WaitFor("id:bot-scan-code", 5*time.Second)
	r.Screenshot("bots/scan-code")
	answers <- answer{res: protocol.BotConnectorScanFinishResponse{Problem: protocol.BotConnectorScanDenied}}
	r.WaitFor("text:The app was declined in Feishu.", 5*time.Second)
	r.WaitFor("id:bot-scan-btn", 5*time.Second)
	if got := r.Find("id:bot-connector-target").Text; got != "oc_2" {
		t.Errorf("the declined form holds %q", got)
	}

	r.Press("id:bot-scan-btn")
	r.WaitFor("id:bot-scan-code", 5*time.Second)
	r.Press("id:bot-scan-cancel")
	r.WaitUntil(5*time.Second, func() bool {
		got := r.Host.Got(protocol.MsgBotAppScanFinishReq)
		return strings.Contains(string(got[len(got)-1]), `"cancel":true`)
	})
	answers <- answer{fail: "too late"}

	// Lark never hands out the secret, so its users go on by hand.
	r.Press("id:bot-scan-btn")
	r.WaitFor("id:bot-scan-code", 5*time.Second)
	r.Press("id:bot-scan-by-hand")
	r.Press("id:bot-lark-console")
	if r.Exists("id:bot-lark-switch-on") {
		t.Error("the page for an app is offered before its App ID is known")
	}
	r.Type("id:bot-connector-app", "cli_1")
	if !r.Exists("text:If your organization approves apps, the bot appears after the approval.") {
		t.Error("nothing says that an organization may have to approve the app")
	}
	r.Press("id:bot-lark-switch-on")
	if got := r.OpenedURLs; !slices.Equal(got, []string{"https://open.larksuite.com/app", protocol.BotAppPage(protocol.BotConnectorLark, "cli_1")}) {
		t.Errorf("opened %v", got)
	}
	if !r.Exists("id:bot-connector-app") || r.Exists("id:bot-scan-btn") {
		t.Error("Lark has no field for the App ID, or offers a QR code")
	}
	answers <- answer{fail: "too late"}
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgBotAppScanFinishReq)) == 5 })
	r.Press("id:bot-connector-kind")
	r.Press("role:option >> text:Feishu")

	r.Press("id:bot-scan-btn")
	r.WaitFor("id:bot-scan-code", 5*time.Second)
	answers <- answer{res: protocol.BotConnectorScanFinishResponse{Connector: &protocol.BotConnector{ID: "conn-1", BotID: "luna", Kind: protocol.BotConnectorFeishu}}}
	r.WaitUntil(5*time.Second, func() bool { return r.Find("id:bot-connector-target").Text == "" })
	if r.Exists("id:bot-scan-code") || r.Exists("text:too late") {
		t.Error("the code stays after the app was confirmed, or a cancelled one reported something")
	}
	var asked protocol.BotConnector
	if got := r.Host.Got(protocol.MsgBotAppScanStartReq); len(got) != 4 || json.Unmarshal(got[3], &asked) != nil || asked.BotID != "luna" || asked.ChannelOrRepo != "oc_2" || !asked.Enabled {
		t.Errorf("asked = %+v", asked)
	}
}

// The button is far down the page. The code and what to do with it come into sight by themselves.
func TestTheScannedCodeIsInSight(t *testing.T) {
	r, _ := startBotPages(t)
	r.Resize(1100, 620)
	r.Host.Always(protocol.MsgBotAppScanStartReq, protocol.BotConnectorScanStartResponse{ID: "scan", URL: "https://open.example.com/page/launcher?user_code=ABCD", ExpiresIn: 600})
	scanned := make(chan struct{})
	t.Cleanup(func() { close(scanned) })
	r.Host.Answer(protocol.MsgBotAppScanFinishReq, func(json.RawMessage) (any, string) {
		<-scanned
		return nil, "the test is over"
	})
	r.Post(func() {
		info := r.State.ServerInfo.GetUntracked()
		info.Features.ChatBots, info.Features.ChatApps = true, true
		r.State.ServerInfo.Set(info)
		r.State.Bots.SelectBot("luna")
		r.State.Bots.ActiveTab.Set(state.BotTabAccess)
	})
	r.WaitFor("id:bot-connector-kind", 5*time.Second)
	r.ScrollIntoView("id:bot-connector-kind")
	r.Press("id:bot-connector-kind")
	r.Press("role:option >> text:Feishu")
	r.Press("id:bot-scan-btn")
	r.WaitFor("id:bot-scan-code", 5*time.Second)
	r.Settle()
	r.Screenshot("bots/scan-code-in-sight")
	for _, id := range []string{"id:bot-scan-code", "id:bot-scan-cancel"} {
		if at := r.Find(id).WindowFrame(); at.Origin.Y < 0 || at.Origin.Y+at.Size.Height > 620 {
			t.Errorf("%s is out of sight at %+v", id, at)
		}
	}
}
