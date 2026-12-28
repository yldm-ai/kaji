package state

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	brokenStartsKey = "kaji.brokenStarts"
	// brokenStartsMax is how many starts in a row have to break before the app offers a safe one. One alone can be the system's doing.
	brokenStartsMax = 2
	// usableAfter is how long a start has to last on screen to count as good.
	usableAfter = 5 * time.Second
	// behindAfter is the same for a start behind other apps, which the system freezes and ends soon.
	behindAfter = time.Second
)

// brokenStarts counts the starts in a row that ended before the app was usable. It is of one version, as another one may bring the repair.
type brokenStarts struct {
	Count   int    `json:"count"`
	Version string `json:"version"`
}

// StartGuard notices on a phone or tablet that the app keeps ending while it starts. A start counts as broken from its beginning until the app was usable, or until it left the screen, because then the user or the system ends it.
type StartGuard struct {
	kept   *core.Persisted[brokenStarts]
	broken int
	// version is the app's as it was read at the beginning, so that one start keeps one version.
	version string
}

// NewStartGuard reads how the starts before this one went. It is made before anything else of the app, so that nothing that breaks a start comes before it.
func NewStartGuard(cx *core.Scope) *StartGuard {
	g := &StartGuard{version: AppVersion()}
	if idiom := core.Untracked(cx, cx.Env().Idiom); idiom != core.IdiomPhone && idiom != core.IdiomTablet {
		return g
	}
	g.kept = core.NewPersisted(cx, brokenStartsKey, brokenStarts{}, core.PersistOptions{})
	if was := g.kept.GetUntracked(); was.Version == g.version {
		g.broken = was.Count
	}
	return g
}

// Broken reports whether the starts before this one broke so often that a safe one is due.
func (g *StartGuard) Broken() bool { return g.broken >= brokenStartsMax }

// Begin counts this start as broken until the app proves usable. After a good safe start, one broken start is enough to offer a safe one again, as nothing says that the reason is gone.
func (g *StartGuard) Begin(cx *core.Scope, safe bool) {
	if g.kept == nil {
		return
	}
	keep := func(n int) { _ = g.kept.Set(brokenStarts{Count: n, Version: g.version}) }
	cx.Untrack(func() { keep(g.broken + 1) })
	shown, over := false, false
	settle := func() {
		if over {
			return
		}
		over = true
		if safe {
			keep(brokenStartsMax - 1)
			return
		}
		keep(0)
	}
	stop := func() bool { return false }
	cx.Effect(func() {
		now := cx.Env().Lifecycle()
		cx.Untrack(func() {
			stop()
			switch {
			case over:
			case now == core.LifecycleActive:
				shown = true
				stop = cx.AfterFunc(usableAfter, settle)
			case shown:
				settle()
			case now == core.LifecycleBackground:
				stop = cx.AfterFunc(behindAfter, settle)
			default:
				stop = cx.AfterFunc(usableAfter, settle)
			}
		})
	})
}
