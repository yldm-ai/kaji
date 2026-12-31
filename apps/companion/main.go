// Command companion is Kaji for iPhone and iPad: following and answering sessions away from the computer. It shares its shell and its pages with every other app for phones, and says here which of them it shows.
package main

import (
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/widget"
	_ "github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/palette"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/shell"
)

var client = shell.Client{
	Tabs:  []shell.Tab{shell.Team, shell.Control, shell.Spaces, shell.Hosts},
	Theme: palette.PhoneTheme,
}

func main() {
	// A press on the widget or the Live Activity, or a question to Siri, can start the app without its window, so this is set before Run.
	widget.OnAction(state.HandleLivePress)
	core.OnBackgroundRefresh(state.RefreshInBackground)
	widget.OnIntent(state.AnswerIntent)
	nsgo.Run(func(cx *core.Scope) core.Node { return shell.RootWithOptions(cx, client, state.BootOptions{}) })
}
