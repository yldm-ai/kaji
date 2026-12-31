package protocol

import (
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestBotAppPage(t *testing.T) {
	for kind, start := range map[BotConnectorKind]string{
		BotConnectorFeishu: "https://open.feishu.cn/page/launcher?",
		BotConnectorLark:   "https://open.larksuite.com/page/launcher?",
	} {
		page := BotAppPage(kind, "cli_1&2")
		u, err := url.Parse(page)
		if err != nil || !strings.HasPrefix(page, start) {
			t.Fatalf("page = %q, %v", page, err)
		}
		q := u.Query()
		// With a user_code the page of Lark makes an app whose secret nobody gets.
		if q.Get("clientID") != "cli_1&2" || q.Has("user_code") {
			t.Errorf("query = %v", q)
		}
		r, err := gzip.NewReader(base64.NewDecoder(base64.RawURLEncoding, strings.NewReader(q.Get("addons"))))
		if err != nil {
			t.Fatal(err)
		}
		var needs struct {
			Scopes struct{ Tenant []string }
			Events struct{ Items struct{ Tenant []string } }
		}
		if err := json.NewDecoder(r).Decode(&needs); err != nil || !slices.Equal(needs.Scopes.Tenant, FeishuAppScopes) || !slices.Equal(needs.Events.Items.Tenant, FeishuAppEvents) {
			t.Errorf("needs = %+v, %v", needs, err)
		}
	}
}
