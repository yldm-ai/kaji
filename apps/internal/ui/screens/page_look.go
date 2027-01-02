package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens/settingsdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PageLook supplies the parts of a destination that change when it is pushed onto a navigation stack. Its absence keeps the desktop presentation.
type PageLook struct {
	Compact       func(*core.Scope) bool
	Touch         func(*core.Scope) bool
	Line          func(*core.Scope, core.Points) core.Style
	Pushed        func(*core.Scope) bool
	Header        func(cx *core.Scope, title func() string, back func(), trailing core.Node) core.Node
	Back          func(cx *core.Scope, app *state.AppState) func()
	Settings      func(*core.Scope, *state.AppState) core.Node
	Host          func(*core.Scope, *state.AppState, *settingsdata.HostListIndex, func() state.HostEntry) core.Node
	Provider      func(*core.Scope, func() protocol.ProviderSnapshotEntry, func()) core.Node
	AddProject    func(*core.Scope, func(string)) core.Node
	Projects      func(*core.Scope, *state.AppState) core.Node
	Tabs          func(*core.Scope, string, func() []ui.Option[string], *core.Signal[string], core.Node) core.Node
	Empty         func(*core.Scope, func() string, core.Node) core.Node
	Status        func(*core.Scope, func() string) core.Node
	Counter       func(*core.Scope, func() string, func() string, func() core.Color, string) (core.Style, []core.Node)
	FleetMode     func(*core.Scope, *state.AppState) core.Node
	Cleanup       func(*core.Scope, *state.AppState) core.Node
	BoardCard     core.Style
	Section       core.Style
	Inset, Radius core.Points
	// Width is how wide the content of a compact page gets in the middle of a wider one.
	Width   core.Points
	Push    func(*core.Scope, func(*core.Scope) core.Node) core.Node
	Dismiss func(func() string, func()) core.Node
}

var Pages = core.NewKey[*PageLook]("kaji.screens.pages", nil)
