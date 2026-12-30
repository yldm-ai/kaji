package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
)

// GitMissingText names the computer without git (tracked).
func GitMissingText(cx *core.Scope, app *state.AppState) string {
	if app.LocalProviderHost() {
		return locales.GitMissingHere(cx)
	}
	return locales.GitMissingOn(cx, app.ActiveHostName())
}
