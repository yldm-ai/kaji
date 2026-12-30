//go:build !js

package forms

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/automation/bots"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Every template has its texts in Chinese and Japanese, and they promise reports on events only for a connector that brings them, as the English ones do.
func TestTranslatedBotTemplates(t *testing.T) {
	templates := bots.BuiltinTemplates()
	for lang, l := range map[string]struct {
		texts          map[string]botTemplateText
		connector, ask string
	}{"zh": {botTemplateZH, "开启连接器后", "你要求时"}, "ja": {botTemplateJA, "コネクターを有効にした後", "依頼時"}} {
		if len(l.texts) != len(templates) {
			t.Errorf("%s has %d templates of %d", lang, len(l.texts), len(templates))
		}
		for _, tmpl := range templates {
			text, ok := l.texts[tmpl.ID]
			if !ok {
				t.Errorf("%s has no %s", lang, tmpl.ID)
			}
			for _, ev := range tmpl.Events {
				want := l.ask
				if protocol.BotConnectorKind(ev.Source).Inbound() {
					want = l.connector
				}
				if !strings.Contains(text.detail, want) {
					t.Errorf("%s of %s promises more than a connector: %q", lang, tmpl.ID, text.detail)
				}
			}
		}
	}
}
