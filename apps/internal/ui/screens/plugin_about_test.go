package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/daemon/plugins"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The daemon's own plugins are described in the language of the app, also one that a later version adds to its kind.
func TestBuiltInPluginsAreDescribedInTheUsersLanguage(t *testing.T) {
	said := map[string]string{}
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		for _, p := range append(plugins.BuiltinCatalog(), protocol.PluginManifest{ID: "mine", Source: "git", Description: "My own words"}) {
			said[p.ID] = pluginAbout(cx, p)
			if p.Source == "builtin" && said[p.ID] == p.Description {
				t.Errorf("%s is described in English: %s", p.ID, p.Description)
			}
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Locale: "zh-Hans"}))
	for id, want := range map[string]string{"goose-provider": "把 Goose 添加为编程智能体", "claude-usage-source": "显示 Claude 的用量和额度", "mine": "My own words"} {
		if said[id] != want {
			t.Errorf("%s says %q, want %q", id, said[id], want)
		}
	}
}
