//go:build !js

package spaces

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A folder without a branch says what it is in the user's language, and the empty archive says that it is the archive that is empty.
func TestPhoneSpacesWords(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		navigation.Mount(s).SelectMobileTab(navigation.MobileTabSpaces)
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}})
		s.Workspaces.Set([]protocol.Workspace{{ID: "a", Title: "Notes", ProjectID: "kaji", Kind: protocol.WorkspaceKindDirectory}})
		return core.View{Style: phone.Fill, Children: []core.Node{PhoneView(cx, s)}}
	}, nsgotest.Size(390, 700), nsgotest.Environment(core.Environment{Idiom: core.IdiomPhone, Locale: "ja"}))
	app.Settle()
	app.Find("id:ws-row-a >> text:ディレクトリ")
	app.Post(func() { s.ShowArchived.Set(true) })
	app.Settle()
	app.Find("text:アーカイブされたワークスペースはありません")
}
