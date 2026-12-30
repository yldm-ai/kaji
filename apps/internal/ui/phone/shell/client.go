package shell

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	orderui "github.com/yldm-ai/kaji/apps/internal/ui/phone/orders"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/pages"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/spaces"
)

// Client is what sets an app for phones and tablets apart from the others.
type Client struct {
	// Tabs are the root pages in the order of the bar. The app starts on the first one, and back leads to it. What leads to a tab that the client does not have opens the first one.
	Tabs  []Tab
	Theme func(variant string) *core.Theme
	// Pages are pages over the tabs that only this client has, opened with navigation.Stack.OpenPhoneDetail, or that it shows in place of the common ones. id is the route's.
	Pages map[navigation.PhonePage]func(cx *core.Scope, app *state.AppState, id string) core.Node
}

// Tab is a root page. The ones below are common to the clients, and a client can have its own.
type Tab struct {
	ID   navigation.MobileTab
	Icon phone.Icon
	Text func(*core.Scope) string
	// Waits is how much waits for the user there, nil for a tab where nothing does.
	Waits func(*state.AppState) int
	// Content is built when the tab shows for the first time. company is what the pages about the staff and its orders share.
	Content func(cx *core.Scope, app *state.AppState, company *orderui.PhoneStudio) core.Node
}

// Team is the staff, the bots and the bot groups.
var Team = Tab{ID: navigation.MobileTabTeam, Icon: lucide.UsersRound, Text: locales.PhoneTeam, Content: pages.PhoneTeam}

// Control is everything that works for the user, across all projects.
var Control = Tab{ID: navigation.MobileTabControl, Icon: lucide.Activity, Text: locales.TabControl, Waits: func(app *state.AppState) int { return app.Control.Waiting() }, Content: pages.PhoneControl}

// Spaces is the list of the workspaces.
var Spaces = Tab{ID: navigation.MobileTabSpaces, Icon: lucide.FolderOpen, Text: locales.NavSpaces, Content: func(cx *core.Scope, app *state.AppState, _ *orderui.PhoneStudio) core.Node {
	return spaces.PhoneSpaces(cx, app)
}}

// Hosts is every computer with its live load.
var Hosts = Tab{ID: navigation.MobileTabHosts, Icon: lucide.Server, Text: locales.SettingsHosts, Waits: func(app *state.AppState) int {
	if app.Resources.Notice() != nil {
		return 1
	}
	return 0
}, Content: func(cx *core.Scope, app *state.AppState, _ *orderui.PhoneStudio) core.Node {
	return pages.PhoneHosts(cx, app)
}}

// tabs are the IDs of the client's tabs.
func (c Client) tabs() []navigation.MobileTab {
	ids := make([]navigation.MobileTab, len(c.Tabs))
	for i, t := range c.Tabs {
		ids[i] = t.ID
	}
	return ids
}
