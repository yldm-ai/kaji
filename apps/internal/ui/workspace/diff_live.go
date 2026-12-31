package workspace

import (
	"context"
	"strings"
	"sync"
	"time"

	basediff "github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uidiff "github.com/nsgo-dev/nsgo/ui/diff"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// LiveDiffKey identifies what the diff pane subscribes to; a change resubscribes.
type LiveDiffKey struct {
	checkout         string // CheckoutID
	Cwd, base        string
	mode             protocol.CheckoutDiffMode
	ignoreWhitespace bool
	// fromRef and toRef are a turn diff's checkpoints; a running turn's end checkpoint arriving resubscribes.
	fromRef, toRef string
	// noTurn is a turn scope while the session has no turn with a checkpoint: there is nothing to subscribe to.
	noTurn bool
	// connected and connGen re-key the subscription on reconnect: daemon subscriptions die with the old connection.
	Connected bool
	ConnGen   uint64
}

// SubscribeLiveDiff keeps a daemon diff subscription for the selected workspace's checkout while the diff pane is mounted, so edits anywhere in the checkout reach the pane (Paseo's subscribe_checkout_diff_request).
func SubscribeLiveDiff(cx *core.Scope, app *state.AppState) {
	key := core.NewMemo(cx, func() LiveDiffKey {
		ws := app.GitWorkspace()
		if ws == nil {
			return LiveDiffKey{}
		}
		k := LiveDiffKey{checkout: app.CheckoutID(), Cwd: ws.Cwd, base: ws.BaseBranch, mode: app.DiffMode.Get(), ignoreWhitespace: app.DiffIgnoreWhitespace.Get(), Connected: app.ConnStatus.Get() == "connected", ConnGen: app.ConnGen.Get()}
		if k.mode == protocol.DiffModeTurn {
			if t := app.DiffReview.SelectedTurn(); t != nil {
				k.fromRef, k.toRef = t.FromRef, t.ToRef
			} else {
				k.noTurn = true
			}
		}
		return k
	})
	cx.Effect(func() {
		k := key.Get()
		cl := app.Client()
		if k.Cwd == "" || !k.Connected || cl == nil {
			return
		}
		req := protocol.CheckoutDiffRequest{Cwd: k.Cwd, Mode: k.mode, BaseRef: k.base, IgnoreWhitespace: k.ignoreWhitespace, FromRef: k.fromRef, ToRef: k.toRef}
		if k.noTurn {
			app.DiffReview.Show(req, protocol.CheckoutDiffResponse{})
			return
		}
		FollowCheckoutDiff(cx, app, cl, protocol.CheckoutDiffSubscribeRequest{Cwd: k.Cwd, Mode: k.mode, BaseRef: k.base, IgnoreWhitespace: k.ignoreWhitespace, FromRef: k.fromRef, ToRef: k.toRef}, func(d protocol.CheckoutDiffResponse) {
			if liveDiffCurrent(app, k) {
				app.DiffReview.Show(req, d)
			}
		}, func(err error) {
			// The refresh of the workspace may have read the same diff meanwhile, which then only gets no live updates.
			if app.Client() == cl && !app.DiffReview.Shows(req) {
				app.DiffReview.ReadFailed(req, err)
			}
		})
	})
}

// FollowCheckoutDiff subscribes to a diff until cx ends and calls show, on the app's scope, with the first one and every change. It calls failed there when the subscription is refused before cx ends.
func FollowCheckoutDiff(cx *core.Scope, app *state.AppState, cl *client.Client, req protocol.CheckoutDiffSubscribeRequest, show func(protocol.CheckoutDiffResponse), failed func(error)) {
	var mu sync.Mutex
	subID := ""
	cancelled := false
	// updated is set once a pushed update arrived, which is newer than the subscription's initial diff.
	updated := false
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resp, err := cl.SubscribeCheckoutDiff(ctx, req, func(d protocol.CheckoutDiffResponse) {
			mu.Lock()
			updated = true
			mu.Unlock()
			app.Scope.Post(func() { show(d) })
		})
		if err != nil {
			app.Scope.Post(func() {
				mu.Lock()
				stale := cancelled
				mu.Unlock()
				if !stale {
					failed(err)
				}
			})
			return
		}
		mu.Lock()
		stale := cancelled
		if !stale {
			subID = resp.SubscriptionID
		}
		superseded := updated
		mu.Unlock()
		if stale {
			_ = cl.UnsubscribeCheckoutDiff(ctx, resp.SubscriptionID)
			return
		}
		// The daemon pushes only changes, so the initial diff fills the pane: a scope chosen without a refresh, such as a chat turn chip, shows at once.
		if !superseded {
			app.Scope.Post(func() { show(resp.Diff) })
		}
	}()
	cx.Cleanup(func() {
		mu.Lock()
		cancelled = true
		id := subID
		mu.Unlock()
		if id == "" {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = cl.UnsubscribeCheckoutDiff(ctx, id)
		}()
	})
}

// liveDiffCurrent reports whether an update of subscription k still matches what the pane shows, without tracking.
func liveDiffCurrent(app *state.AppState, k LiveDiffKey) bool {
	if core.Untracked(app.Scope, app.CheckoutID) != k.checkout || app.DiffMode.GetUntracked() != k.mode {
		return false
	}
	if k.mode != protocol.DiffModeTurn {
		return true
	}
	t := core.Untracked(app.Scope, app.DiffReview.SelectedTurn)
	return t != nil && t.FromRef == k.fromRef && t.ToRef == k.toRef
}

// DiffWithheld reports a file without lines to show: a binary one, one left out until asked for, one too large even for its patch, one that is empty, or one of which only the mode changed.
func DiffWithheld(f protocol.CheckoutDiffFile) bool {
	return f.Binary || f.Deferred || (f.TooLarge && f.Patch == "") || diffFileEmpty(f) || diffModeChange(f) != ""
}

// diffFileEmpty reports an empty file that came or went.
func diffFileEmpty(f protocol.CheckoutDiffFile) bool {
	came := f.Status == "added" || f.Status == "untracked" || f.Status == "deleted"
	return came && f.Additions+f.Deletions == 0 && f.OldContent == "" && f.NewContent == "" && !f.TooLarge && !strings.Contains(f.Patch, "\n@@ ")
}

// diffModeChange is git's old and new mode of a file whose text is the same, such as "100644 → 100755" for one that can be run now, or "".
func diffModeChange(f protocol.CheckoutDiffFile) string {
	if f.Additions+f.Deletions != 0 || f.OldContent != f.NewContent {
		return ""
	}
	var modes []string
	for line := range strings.Lines(f.Patch) {
		for _, side := range []string{"old mode ", "new mode "} {
			if mode, ok := strings.CutPrefix(line, side); ok {
				modes = append(modes, strings.TrimSpace(mode))
			}
		}
		if strings.HasPrefix(line, "@@ ") {
			return ""
		}
	}
	return strings.Join(modes, " → ")
}

// DiffWithheldReason says why a withheld file has no lines (tracked).
func DiffWithheldReason(cx *core.Scope, f protocol.CheckoutDiffFile) string {
	switch {
	case f.Binary:
		return locales.DiffBinaryFile(cx)
	case f.Deferred && f.Generated:
		return locales.DiffGeneratedDeferred(cx)
	case f.Deferred:
		return locales.DiffTooManyDeferred(cx)
	case diffFileEmpty(f):
		return locales.DiffEmptyFile(cx)
	case diffModeChange(f) != "":
		return locales.DiffModeChanged(cx, diffModeChange(f))
	}
	return locales.DiffTooLargeFile(cx)
}

// DiffShowsPatch reports a file shown as git's patch rather than its two contents: whitespace is ignored, or the contents are too large to carry (tracked).
func DiffShowsPatch(app *state.AppState, f protocol.CheckoutDiffFile) bool {
	return f.Patch != "" && (app.DiffIgnoreWhitespace.Get() || f.TooLarge)
}

// diffFileNotice explains why a withheld file has no diff body, and offers to load a deferred one.
func diffFileNotice(cx *core.Scope, file func() protocol.CheckoutDiffFile, hooks DiffStackHooks, recycled bool) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { f := file(); return DiffWithheld(f) && !DiffShowsImages(f) },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "diff-file-notice",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(8, 12), FlexShrink: core.NoShrink},
				Children: []core.Node{
					theme.Icon(lucide.FileText, 14, colors.Muted),
					theme.Textf(func() string {
						return DiffWithheldReason(cx, file())
					}, 12.5, ui.Regular, colors.Muted),
					core.Show{
						When: func() bool { f := file(); return f.Deferred && !f.Binary },
						Then: func(cx *core.Scope) core.Node {
							var testID string
							var testIDFunc func() string
							if recycled {
								testIDFunc = func() string {
									if p := file().Path; p != "" {
										return "diff-file-load-" + p
									}
									return ""
								}
							} else {
								testID = "diff-file-load-" + core.Untracked(cx, file).Path
							}
							return motion.Action{
								TestID:     testID,
								TestIDFunc: testIDFunc,
								TextFunc:   func() string { return locales.DiffLoadDiff(cx) },
								Variant:    ui.ButtonOutline,
								Size:       ui.SizeSmall,
								Busy:       func() bool { return hooks.Loading(file()) },
								OnPress:    func() { hooks.Load(file()) },
							}
						},
					},
				},
			}
		},
	}
}

// PatchDiffView renders the file's patch as git made it (see diffShowsPatch). With whitespace ignored that is `git diff -w`, which leaves whitespace-only lines out. onScroll and styleFunc size it inside the stacked diffs, and ref and onHunks report its changes to the Review keys (see diffFileBody).
func PatchDiffView(cx *core.Scope, app *state.AppState, file func() *protocol.CheckoutDiffFile, onScroll func(core.ScrollEvent), styleFunc func() core.Style, ref *basediff.Ref, onHunks func([]basediff.HunkBounds)) core.Node {
	return uidiff.View{
		TestID: "diff-viewer-patch",
		Patch: func() string {
			if f := file(); f != nil {
				return f.Patch
			}
			return ""
		},
		UnifiedFunc:        app.DiffUnified.Get,
		SoftWrapFunc:       app.DiffReview.WrapLines.Get,
		Selectable:         true,
		FontFamily:         app.CodeFamily(),
		FontSizeFunc:       app.CodeFontSize,
		OnScroll:           onScroll,
		OnHunkBoundsChange: onHunks,
		Ref:                ref,
		Style:              core.Style{Width: core.Pct(100)},
		StyleFunc:          styleFunc,
	}
}
