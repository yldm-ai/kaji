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

// TopicMenu is the Topic submenu of a workspace row's menu.
func TopicMenu(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	id := core.Untracked(cx, item).ID
	return topicMenu(cx, app, id, func(topic string) bool { return item().Topic == topic }, func() []string { return []string{id} })
}

// SelectionTopicMenu is the Topic submenu of all selected workspaces.
func SelectionTopicMenu(cx *core.Scope, app *state.AppState) core.Node {
	return topicMenu(cx, app, "selection", app.Shell.SelectionInTopic, func() []string { return core.Untracked(cx, app.Shell.SelectedIDs) })
}

// topicMenu moves the workspaces ids out of all topics, to one there is or to a new one. key ends its test IDs, and in reports whether they all have a topic already (tracked).
func topicMenu(cx *core.Scope, app *state.AppState, key string, in func(topic string) bool, ids func() []string) core.Node {
	choice := func(testID, topic string, text func() string) core.Node {
		return motion.MenuItem{TestID: testID, TextFunc: text, Checked: func() bool { return in(topic) }, OnSelect: func() { app.Topics.Move(topic, ids()...) }}
	}
	return motion.Submenu{
		TestID: "ws-menu-topic-" + key,
		Text:   locales.TopicTitle(cx),
		Icon:   lucide.Shapes,
		Back:   locales.ShellBack(cx),
		Children: []core.Node{
			choice("ws-topic-none-"+key, "", func() string { return locales.TopicNone(cx) }),
			core.Each(app.Topics.Names, func(name string) string { return name }, func(_ *core.Scope, name func() string, _ func() int) core.Node {
				return choice("ws-topic-"+name()+"-"+key, name(), name)
			}),
			ui.MenuSeparator{},
			motion.MenuItem{TestID: "ws-topic-new-" + key, TextFunc: func() string { return locales.TopicNew(cx) }, Icon: lucide.Plus, OnSelect: func() { app.Topics.Edit.Set(&state.TopicEdit{WorkspaceIDs: ids()}) }},
		},
	}
}
