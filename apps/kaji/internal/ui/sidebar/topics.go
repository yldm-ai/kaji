package sidebar

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// TopicActions are what the header of a topic offers: another name, or no topic for its workspaces.
func TopicActions(cx *core.Scope, app *state.AppState, topic string) []core.Node {
	return []core.Node{
		motion.MenuItem{TestID: "topic-rename", TextFunc: func() string { return locales.TopicRename(cx) }, Icon: lucide.Pencil, OnSelect: func() { app.Topics.Edit.Set(&state.TopicEdit{Topic: topic}) }},
		motion.MenuItem{TestID: "topic-remove", TextFunc: func() string { return locales.TopicRemove(cx) }, Icon: lucide.X, OnSelect: func() { app.Topics.Rename(topic, "") }},
	}
}

// TopicOfferText says which model sorts the list by topic and what it reads of it, or that it is at it.
func TopicOfferText(cx *core.Scope, app *state.AppState) string {
	if app.Topics.On() {
		return locales.TopicSorting(cx)
	}
	if model := app.Topics.ModelName(); model != "" {
		return locales.TopicOffer(cx, model)
	}
	return locales.TopicOfferAnyModel(cx)
}
