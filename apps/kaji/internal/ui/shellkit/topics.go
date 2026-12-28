package shellkit

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TopicsUsed reports whether a workspace offers its topic: the list is grouped by topic, or the workspace has one.
func TopicsUsed(app *state.AppState, w protocol.Workspace) bool {
	return w.Topic != "" || app.Shell.GroupingNow() == state.SidebarGroupTopic
}

// TopicMenu is the Topic submenu of a workspace row's menu: none, one of the topics there are, or a new one.
func TopicMenu(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	id := core.Untracked(cx, item).ID
	choice := func(testID, topic string, text func() string) core.Node {
		return motion.MenuItem{TestID: testID, TextFunc: text, Checked: func() bool { return item().Topic == topic }, OnSelect: func() { app.Topics.Move(id, topic) }}
	}
	return motion.Submenu{
		TestID: "ws-menu-topic-" + id,
		Text:   locales.TopicTitle(cx),
		Icon:   lucide.Shapes,
		Back:   locales.ShellBack(cx),
		Children: []core.Node{
			choice("ws-topic-none-"+id, "", func() string { return locales.TopicNone(cx) }),
			core.Each(app.Topics.Names, func(name string) string { return name }, func(_ *core.Scope, name func() string, _ func() int) core.Node {
				return choice("ws-topic-"+name()+"-"+id, name(), name)
			}),
			ui.MenuSeparator{},
			motion.MenuItem{TestID: "ws-topic-new-" + id, TextFunc: func() string { return locales.TopicNew(cx) }, Icon: lucide.Plus, OnSelect: func() { app.Topics.Edit.Set(&state.TopicEdit{WorkspaceID: id}) }},
		},
	}
}
