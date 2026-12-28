package sheets

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// TopicNameSheet is topicNameDialog on a phone.
func TopicNameSheet(cx *core.Scope, app *state.AppState, title func() string, name *core.Signal[string], save func()) core.Node {
	return phone.Sheet{TestID: "topic-name-dialog", Open: func() bool { return app.Topics.Edit.Get() != nil }, OnClose: func() { app.Topics.Edit.Set(nil) }, Title: title, Children: []core.Node{phone.Pad(12,
		phone.OrderField{TestID: "topic-name-input", Label: func() string { return locales.TopicName(cx) }, Value: name.Get, OnChange: name.Set},
		phone.Button{TestID: "topic-name-save", Kind: phone.Primary, Text: func() string { return locales.ActionSave(cx) }, Disabled: func() bool { return strings.TrimSpace(name.Get()) == "" || !phone.Online(app) }, OnPress: save},
	)}}
}
