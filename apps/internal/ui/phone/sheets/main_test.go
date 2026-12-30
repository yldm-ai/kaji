package sheets

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/modals"
	"github.com/yldm-ai/kaji/apps/internal/ui/modals/modalstest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

// dialogs are the dialogs of the app: the sheets of this package on a phone, and the dialogs themselves elsewhere.
func dialogs(idiom core.Idiom) modalstest.Mount {
	return func(cx *core.Scope, app *state.AppState) core.Node {
		root := modals.Root{App: app, OpenDesk: func(state.NavSection) {}}
		if idiom == core.IdiomPhone {
			root.Sheets = New()
		}
		return root.Render(cx)
	}
}
