package protocol

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"net/url"
)

// The app of a Feishu or Lark connector needs these permissions and this event. im:message:readonly and im:resource are for files, and the last permission is for the reaction that shows that the bot works.
var (
	FeishuAppScopes = []string{"im:message.p2p_msg:readonly", "im:message.group_at_msg:readonly", "im:message:send_as_bot", "im:message:readonly", "im:resource", "im:message.reactions:write_only"}
	FeishuAppEvents = []string{"im.message.receive_v1"}
)

// BotAppPage is the page of Feishu or Lark that switches on the bot and what it needs, in the app of that ID.
func BotAppPage(kind BotConnectorKind, appID string) string {
	needs, _ := json.Marshal(map[string]any{
		"scopes": map[string]any{"tenant": FeishuAppScopes},
		"events": map[string]any{"items": map[string]any{"tenant": FeishuAppEvents}},
	})
	// The page reads its needs in this form: compressed, in base64.
	var packed bytes.Buffer
	w := gzip.NewWriter(&packed)
	_, _ = w.Write(needs)
	_ = w.Close()
	query := url.Values{"addons": {base64.RawURLEncoding.EncodeToString(packed.Bytes())}, "clientID": {appID}, "from": {"sdk"}, "tp": {"sdk"}}
	home := "https://open.feishu.cn"
	if kind == BotConnectorLark {
		home = "https://open.larksuite.com"
	}
	return home + "/page/launcher?" + query.Encode()
}
