package workspace

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// diffRankTimeout bounds one ranking request, which may wait on the metadata model.
const diffRankTimeout = 2 * time.Minute

// DiffStackHooks connect the stacked diffs to the pane's file order and the loading of deferred files.
type DiffStackHooks struct {
	// scrolled is whether the stack is scrolled away from its first file: the reader is in it, so a first ranking waits behind the apply button rather than reordering it.
	Scrolled *core.Signal[bool]
	// top is the stack's content, revealed to scroll back to the first file.
	Top *core.Ref
	// load fetches a deferred file's diff, and loading reports one in flight.
	Load    func(f protocol.CheckoutDiffFile)
	Loading func(f protocol.CheckoutDiffFile) bool
	// Discard asks before the changes of an unstaged file are thrown away; without it no file offers that.
	Discard func(f protocol.CheckoutDiffFile)
	// nav moves through the stack for the Review keys.
	Nav *DiffNav
	// commit is set for the files of a commit, which can only be read.
	commit *commitStack
	// version shows the whole text of a file as the diff has it.
	version func(f protocol.CheckoutDiffFile)
	// heights are the heights of the diffs built so far: one that is built again, as the list of a large change does when it comes back into view, starts at the height it had and moves nothing.
	heights map[diffSectionKey]core.Points
}

// ScrollTop scrolls the stack back to its first file.
func (h DiffStackHooks) ScrollTop() {
	if _, list := h.Nav.Stack.ListPosition(); list {
		h.Nav.Stack.ScrollToIndex(0, true)
		return
	}
	h.Top.RevealBox(core.Bounds{Size: core.Size{Width: 1, Height: 1}}, core.RevealOptions{Vertical: core.ScrollAlignStart, Animated: true})
}

func diffFilesEqual(a, b []protocol.CheckoutDiffFile) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// orderDiffFilesPerm computes the permutation indices that orderDiffFiles applies to files under order.
func orderDiffFilesPerm(files []protocol.CheckoutDiffFile, order []string) []int {
	n := len(files)
	if n <= 1 {
		if n == 1 {
			return []int{0}
		}
		return nil
	}
	firstIdx := make(map[string]int, n)
	var nextIdx []int
	for i := range files {
		p := strings.Trim(files[i].Path, "/")
		if prev, exists := firstIdx[p]; !exists {
			firstIdx[p] = i
		} else {
			if nextIdx == nil {
				nextIdx = make([]int, n)
				for j := range nextIdx {
					nextIdx[j] = -1
				}
			}
			cur := prev
			for nextIdx[cur] >= 0 {
				cur = nextIdx[cur]
			}
			nextIdx[cur] = i
		}
	}
	perm := make([]int, 0, n)
	for _, p := range state.OrderedPaths(files, order) {
		idx, ok := firstIdx[strings.Trim(p, "/")]
		if !ok {
			continue
		}
		perm = append(perm, idx)
		if nextIdx != nil {
			for idx = nextIdx[idx]; idx >= 0; idx = nextIdx[idx] {
				perm = append(perm, idx)
			}
		}
	}
	return perm
}

// VisibleDiffFiles are the diff's files in the stack's order, loaded diffs swapped in and test files left out while Hide tests is on.
func VisibleDiffFiles(cx *core.Scope, app *state.AppState, loads *GeneratedLoads) *core.Memo[[]protocol.CheckoutDiffFile] {
	type orderStamp struct {
		path      string
		generated bool
	}
	var (
		prevOrder    []string
		prevStamps   []orderStamp
		prevPerm     []int
		prevIdentity bool
		hasPrev      bool
	)
	return core.NewMemoFunc(cx, func() []protocol.CheckoutDiffFile {
		files := loads.substitute(app, app.DiffFiles.Get())
		if app.DiffReview.HideTests.Get() {
			kept := make([]protocol.CheckoutDiffFile, 0, len(files))
			for _, f := range files {
				if !state.IsTestPath(f.Path) {
					kept = append(kept, f)
				}
			}
			files = kept
		}
		var order []string
		if app.DiffReview.Order.Get() == state.DiffOrderImportance {
			order = app.DiffReview.AppliedOrder()
		}
		if len(files) <= 1 {
			hasPrev = false
			return files
		}
		if hasPrev && len(files) == len(prevStamps) && slices.Equal(order, prevOrder) {
			same := true
			for i := range files {
				if files[i].Path != prevStamps[i].path || files[i].Generated != prevStamps[i].generated {
					same = false
					break
				}
			}
			if same {
				if prevIdentity {
					return files
				}
				out := make([]protocol.CheckoutDiffFile, len(prevPerm))
				for i, idx := range prevPerm {
					out[i] = files[idx]
				}
				return out
			}
		}
		perm := orderDiffFilesPerm(files, order)
		prevOrder = slices.Clone(order)
		if cap(prevStamps) < len(files) {
			prevStamps = make([]orderStamp, len(files))
		} else {
			prevStamps = prevStamps[:len(files)]
		}
		for i := range files {
			prevStamps[i] = orderStamp{path: files[i].Path, generated: files[i].Generated}
		}
		prevPerm = perm
		prevIdentity = len(perm) == len(files)
		if prevIdentity {
			for i, idx := range perm {
				if idx != i {
					prevIdentity = false
					break
				}
			}
		}
		hasPrev = true
		if prevIdentity {
			return files
		}
		out := make([]protocol.CheckoutDiffFile, len(perm))
		for i, idx := range perm {
			out[i] = files[idx]
		}
		return out
	}, diffFilesEqual)
}

// RequestDiffRanking asks the daemon to rank the shown diff's files while Importance order is on, once the diff has settled (its turn ended) and has protocol.DiffRankMinFiles to DiffRankMaxFiles files, and stores the answer for its scope. A scope's first ranking shows at once while the stack is still at its first file; any other waits behind diffApplyOrderButton.
func RequestDiffRanking(cx *core.Scope, app *state.AppState, scrolled *core.Signal[bool]) {
	inFlight := map[string]bool{}
	cx.Effect(func() {
		if app.DiffReview.Order.Get() != state.DiffOrderImportance || !app.DiffReview.RankSettled() {
			return
		}
		files := app.DiffFiles.Get()
		scope := app.DiffReview.RankScope()
		ws := app.GitWorkspace()
		rank := state.DiffRankFiles(files)
		if scope == "" || ws == nil || len(rank) < protocol.DiffRankMinFiles || len(rank) > protocol.DiffRankMaxFiles {
			return
		}
		hash := state.DiffOrderHash(files)
		if r, ok := app.DiffReview.Ranked(scope); ok && r.Hash == hash {
			return
		}
		// One ranking runs per scope at a time: a diff that changed meanwhile is ranked again once the answer is stored, so a burst of edits asks the metadata model once more rather than once per edit.
		key := scope
		cl := core.Untracked(cx, app.Client)
		if cl == nil || inFlight[key] {
			return
		}
		inFlight[key] = true
		cwd := ws.Cwd
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), diffRankTimeout)
			defer cancel()
			resp, err := cl.RankDiffFiles(ctx, protocol.CheckoutDiffRankRequest{Cwd: cwd, Scope: scope, Files: rank})
			app.Scope.Post(func() {
				delete(inFlight, key)
				if err != nil || resp.Source == protocol.DiffRankSourceSkipped {
					return
				}
				// The pane may have moved on, or the diff changed, while the ranking ran: it is kept for its scope but only shown on the diff it was made from.
				current := core.Untracked(cx, app.DiffReview.RankScope) == scope && state.DiffOrderHash(app.DiffFiles.GetUntracked()) == hash
				fresh := current && !scrolled.GetUntracked() && len(core.Untracked(cx, app.DiffReview.AppliedOrder)) == 0
				app.DiffReview.StoreRanking(scope, hash, resp.Paths, fresh)
			})
		}()
	})
	// A new scope's stack starts at its first file.
	cx.Effect(func() {
		app.DiffReview.RankScope()
		cx.Untrack(func() { scrolled.Set(false) })
	})
}

// largeDiffLines is the largest change, in added plus deleted lines, that shows without asking. The diff view builds every line of a file at once (it has no virtual rows), so a file of 50,000 new lines stops the app for the better part of a minute, and one of this size takes about a second.
const largeDiffLines = 5000

// GeneratedLoads keeps the diffs of deferred files the reader loaded, generated or left out of a very large diff, keyed by scope, side and what the deferred file changes from and to, so a changed file defers again. It also defers the files that came with more than largeDiffLines, until the reader opened them.
type GeneratedLoads struct {
	loaded  *core.Signal[map[string]protocol.CheckoutDiffFile]
	loading *core.Signal[map[string]bool]
	// opened are the large files to show with the contents they came with.
	opened *core.Signal[map[string]bool]
}

func generatedLoadKey(app *state.AppState, f protocol.CheckoutDiffFile) string {
	return app.DiffReview.RankScope() + "\x00" + strconv.FormatBool(f.Staged) + "\x00" + f.Path + "\x00" + state.DiffFileFingerprint(f) + "\x00" + f.OldBlob + "\x00" + strconv.Itoa(f.Additions) + "\x00" + strconv.Itoa(f.Deletions)
}

func NewGeneratedLoads(cx *core.Scope) *GeneratedLoads {
	return &GeneratedLoads{
		loaded:  core.NewSignalFunc(cx, map[string]protocol.CheckoutDiffFile{}, nil),
		loading: core.NewSignalFunc(cx, map[string]bool{}, nil),
		opened:  core.NewSignalFunc(cx, map[string]bool{}, nil),
	}
}

// cameWhole reports that f has the lines of its change with it.
func cameWhole(f protocol.CheckoutDiffFile) bool {
	return !f.Binary && (f.Patch != "" || f.OldContent != "" || f.NewContent != "")
}

// largeDiff reports that f came with more lines than show without asking.
func largeDiff(f protocol.CheckoutDiffFile) bool {
	return !f.Deferred && f.Additions+f.Deletions > largeDiffLines && cameWhole(f)
}

// substitute swaps deferred files for their loaded diffs and defers the large ones that nobody opened. It tracks.
func (g *GeneratedLoads) substitute(app *state.AppState, files []protocol.CheckoutDiffFile) []protocol.CheckoutDiffFile {
	loaded, opened := g.loaded.Get(), g.opened.Get()
	if len(loaded) == 0 && !slices.ContainsFunc(files, largeDiff) {
		return files
	}
	out := make([]protocol.CheckoutDiffFile, len(files))
	for i, f := range files {
		out[i] = f
		switch {
		case f.Deferred:
			if full, ok := loaded[generatedLoadKey(app, f)]; ok {
				out[i] = full
			}
		case largeDiff(f) && !opened[generatedLoadKey(app, f)]:
			// It keeps its contents, which say whether it changed since it was viewed.
			out[i].Deferred = true
		}
	}
	return out
}

func (g *GeneratedLoads) IsLoading(app *state.AppState, f protocol.CheckoutDiffFile) bool {
	return g.loading.Get()[generatedLoadKey(app, f)]
}

// Load shows one deferred file: as it came, or else with the full diff that the daemon has for it in the pane's scope.
func (g *GeneratedLoads) Load(app *state.AppState, f protocol.CheckoutDiffFile) {
	if cameWhole(f) {
		key := core.Untracked(app.Scope, func() string { return generatedLoadKey(app, f) })
		g.opened.Update(func(m map[string]bool) map[string]bool {
			next := maps.Clone(m)
			next[key] = true
			return next
		})
		return
	}
	cl := app.AskedClient()
	ws := app.GitWorkspace()
	if cl == nil || ws == nil {
		return
	}
	paths := []string{f.Path}
	if f.OldPath != "" {
		// git finds a rename only with both of its paths.
		paths = append(paths, f.OldPath)
	}
	req, ok := app.DiffReview.Request(protocol.CheckoutDiffRequest{Cwd: ws.Cwd, BaseRef: ws.BaseBranch, IgnoreWhitespace: app.DiffIgnoreWhitespace.GetUntracked(), Paths: paths, LoadGenerated: true})
	if !ok {
		return
	}
	key := core.Untracked(app.Scope, func() string { return generatedLoadKey(app, f) })
	setFlag := func(on bool) {
		g.loading.Update(func(m map[string]bool) map[string]bool {
			next := make(map[string]bool, len(m)+1)
			for k, v := range m {
				next[k] = v
			}
			if on {
				next[key] = true
			} else {
				delete(next, key)
			}
			return next
		})
	}
	setFlag(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resp, err := cl.CheckoutDiff(ctx, req)
		app.Scope.Post(func() {
			setFlag(false)
			if err != nil {
				app.NotifyError(err.Error())
				return
			}
			for _, full := range resp.Files {
				if full.Path != f.Path || full.Staged != f.Staged {
					continue
				}
				// A header can show only now that the file is generated. It stays where it was opened instead of moving into the closed group of generated files.
				full.Generated, full.GeneratedReason = f.Generated, f.GeneratedReason
				g.loaded.Update(func(m map[string]protocol.CheckoutDiffFile) map[string]protocol.CheckoutDiffFile {
					next := make(map[string]protocol.CheckoutDiffFile, len(m)+1)
					for k, v := range m {
						next[k] = v
					}
					next[key] = full
					return next
				})
			}
		})
	}()
}

// diffGeneratedGroupHeader is the "N generated files" row that opens and closes the generated files at the end of the stack.
func diffGeneratedGroupHeader(cx *core.Scope, count func() int, open *core.Signal[bool]) core.Node {
	colors := ui.ColorsOf(cx)
	return motion.Button{
		TestID:    "diff-generated-group",
		LabelFunc: func() string { return locales.DiffGeneratedFiles(cx, count()) },
		Expanded:  open.Get,
		OnPress:   func(core.PressEvent) { open.Update(func(v bool) bool { return !v }) },
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 14), Borders: core.Edges{Bottom: 1}},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}, Hover: &core.Style{Background: colors.Hover()}}
		},
		Children: []core.Node{
			theme.IconOf(func() *core.SVG {
				if open.Get() {
					return lucide.ChevronDown()
				}
				return lucide.ChevronRight()
			}, 14, colors.Muted),
			theme.Icon(lucide.FileCog, 13, colors.Muted),
			theme.Textf(func() string { return locales.DiffGeneratedFiles(cx, count()) }, 12, ui.Medium, colors.Muted),
		},
	}
}
