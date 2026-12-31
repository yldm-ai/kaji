//go:build (darwin && !ios) || windows || (linux && !android)

package pages

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestFeishuByQRCodeOnThePhone makes the app of a bot on the phone, which cannot scan its own screen and opens the page instead.
func TestFeishuByQRCodeOnThePhone(t *testing.T) {
	const page = "https://open.example.com/page/launcher?user_code=ABCD"
	r := startBotPhone(t, lunaPage)
	confirmed := make(chan struct{})
	r.host.always(protocol.MsgBotAppScanStartReq, protocol.BotConnectorScanStartResponse{ID: "scan", URL: page, ExpiresIn: 600})
	r.host.answer(protocol.MsgBotAppScanFinishReq, func(json.RawMessage) (any, string) {
		<-confirmed
		return protocol.BotConnectorScanFinishResponse{Connector: &protocol.BotConnector{ID: "conn-1", BotID: "luna", Kind: protocol.BotConnectorFeishu}}, ""
	})
	r.Post(func() {
		info := r.s.ServerInfo.GetUntracked()
		info.Features.ChatBots, info.Features.ChatApps = true, true
		r.s.ServerInfo.Set(info)
		r.s.Bots.SelectBot("luna")
		r.s.Bots.ActiveTab.Set(state.BotTabAccess)
	})
	r.WaitFor("id:bot-connector-add-row", 5*time.Second)
	r.Press("id:bot-connector-add-row")
	r.Advance(time.Second)
	r.Press("id:bot-connector-kind")
	r.WaitFor("role:option >> text:Feishu", 5*time.Second)
	r.Press("role:option >> text:Feishu")
	r.WaitFor("id:bot-scan-btn", 5*time.Second)
	r.Screenshot("bots/scan-form-phone")
	r.Press("id:bot-scan-btn")
	r.WaitFor("id:bot-scan-code", 5*time.Second)
	r.Screenshot("bots/scan-code-phone")
	r.Press("id:bot-scan-open")
	if !slices.Contains(r.OpenedURLs, page) {
		t.Errorf("opened %v", r.OpenedURLs)
	}
	close(confirmed)
	r.WaitForGone("id:bot-connector-sheet", 5*time.Second)
}
