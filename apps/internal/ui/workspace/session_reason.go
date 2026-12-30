package workspace

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ArchivedText says that a is archived, and why when the daemon did it by itself.
func ArchivedText(cx *core.Scope, a *protocol.SessionSnapshot) string {
	switch {
	case a == nil || a.Finish == nil || !a.Finish.AutoArchived:
		return locales.SessionIsArchived(cx)
	case a.Finish.MergedPR > 0:
		return locales.SessionArchivedMerged(cx, strconv.Itoa(a.Finish.MergedPR))
	}
	if a.Status == protocol.SessionStatusError {
		return locales.SessionArchivedFailed(cx)
	}
	return locales.SessionArchivedFinished(cx)
}

// NeedsText says what a session that came to a stop needs from the user and how often Kaji asked it again, "" for one that needs nothing. An open question or permission has a card of its own.
func NeedsText(cx *core.Scope, a *protocol.SessionSnapshot) string {
	if a == nil || protocol.SessionNeedsInput(*a) || protocol.SessionHookState(*a) != protocol.HookStateNeedsInput {
		return ""
	}
	var what []string
	for _, n := range a.Progress.Needs {
		what = append(what, n.Text)
	}
	out := locales.SessionNeedsYou(cx, strings.Join(what, "; "))
	if r := a.Progress.Recheck; r != nil {
		out += " · " + locales.SessionNeedsRechecked(cx, r.Times)
	}
	return out
}
