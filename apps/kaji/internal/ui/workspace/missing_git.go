package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// GitMissingText names the computer without git (tracked).
func GitMissingText(cx *core.Scope, app *state.AppState) string {
	if app.LocalProviderHost() {
		return locales.GitMissingHere(cx)
	}
	return locales.GitMissingOn(cx, app.ActiveHostName())
}
