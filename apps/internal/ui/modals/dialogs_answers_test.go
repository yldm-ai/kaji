//go:build !js

package modals

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/modals/modalstest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSearchExcerptFollowsTheQuery finds the same message with a longer query, whose words stand elsewhere in it.
func TestSearchExcerptFollowsTheQuery(t *testing.T) {
	app, st, _, _ := modalstest.StartRefusing(t, core.IdiomDesktop, protocol.MsgCreateSessionReq, chatSearchDialog)
	match := protocol.ChatSearchMatch{SessionID: "s", SessionTitle: "Fix the login", Provider: "codex", MatchKind: protocol.SearchKindMessage, Sequence: 4, Snippet: "Please look at the build"}
	st.ChatSearchResults.Set([]state.ChatMatch{{ChatSearchMatch: match}})
	st.ChatSearchOpen.Set(true)
	app.WaitFor("text:Please look at the build", 3*time.Second)
	match.Snippet = "and the page after login stays blank"
	st.ChatSearchResults.Set([]state.ChatMatch{{ChatSearchMatch: match}})
	app.Settle()
	if !app.Exists("text:and the page after login stays blank") || app.Exists("text:Please look at the build") {
		t.Error("the row keeps the excerpt of the earlier query")
	}
}
