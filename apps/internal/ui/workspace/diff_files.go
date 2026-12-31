package workspace

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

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

// diffTreeMinPaneWidth is the narrowest diff pane that shows the file tree beside the stacked diffs.
const diffTreeMinPaneWidth = 600

const (
	// diffLazyMinFiles is the smallest diff stack that windows offscreen DiffView bodies; smaller diffs mount every file eagerly.
	diffLazyMinFiles = 12
	// diffInitialMounted is how many files mount eagerly before the stack scroll view reports its first layout.
	diffInitialMounted = 3
	// diffViewportOverscan is the minimum vertical buffer above and below the stack viewport whose DiffView bodies stay mounted.
	diffViewportOverscan core.Points = 400
)

// diffStackMaxMounted is how many files' diffs the stack keeps built at once. A change of more files is a list, which builds those near the viewport only: with tens of thousands the pane would otherwise take minutes to open and gigabytes to keep.
const diffStackMaxMounted = 200

// DiffNav moves through the stacked diffs for the Review keys (shortcuts_review.go): from file to file, and from change to change across files.
type DiffNav struct {
	// stack is the stack's scroll view.
	Stack *core.Ref
	// file steps to the next or previous file and reports whether there was one; diffFilesView sets it while it shows files.
	File func(step int) bool
	// hunks are the changes of each file diff on screen.
	Hunks map[*DiffFileHunks]bool
	// far goes to the next or previous file with changes that is not built yet: the list of a large change moves there, so that Hunk finds those, and the stack builds the diff and then runs the key again by itself.
	far func(step int) bool
	// waiting are the diffs of the stack that are not built because they are away from its viewport.
	waiting map[*diffWaiting]bool
	// jumping is the last diff that a change key had built, whose jump the next press of one takes back.
	jumping *diffSectionSlot
}

// diffSectionSlot is one file's place in the stack, and whether its diff is built there.
type diffSectionSlot struct {
	path    string
	ref     *core.Ref
	mounted *core.Signal[bool]
	initial bool
	// jump is the step of the change key that had this diff built, and goes on to its changes once the diff reports them; 0 for none.
	jump int
}

// diffWaiting is the empty box that holds the height of a diff that is not built.
type diffWaiting struct {
	slot *diffSectionSlot
	file func() protocol.CheckoutDiffFile
	body *core.Ref
}

// nearestWaiting is the closest diff with changes, below (step 1) or above (step -1) the top of the stack's viewport, that is not built, and its top's distance from there.
func (n *DiffNav) nearestWaiting(step int) (*diffWaiting, core.Points) {
	view, ok := n.Stack.Bounds()
	if !ok {
		return nil, 0
	}
	var nearest *diffWaiting
	var at core.Points
	for w := range n.waiting {
		b, ok := w.body.Bounds()
		if f := w.file(); !ok || f.Additions+f.Deletions == 0 {
			continue
		}
		top := b.Origin.Y - view.Origin.Y
		if (step > 0) != (top > 0) {
			continue
		}
		if nearest == nil || (step > 0) == (top < at) {
			nearest, at = w, top
		}
	}
	return nearest, at
}

// finishJump runs the change key again that had the slot's diff built, now that its changes are known.
func finishJump(app *state.AppState, slot *diffSectionSlot) {
	step := slot.jump
	if step == 0 {
		return
	}
	slot.jump = 0
	if step > 0 {
		app.DiffReview.RunKey("review.hunk.next")
	} else {
		app.DiffReview.RunKey("review.hunk.prev")
	}
}

// DiffFileHunks are one file diff's changes: its path, its body and diff view, and the changes' boxes in the view, which the view reports as they move.
type DiffFileHunks struct {
	path   string
	body   *core.Ref
	view   *basediff.Ref
	bounds []basediff.HunkBounds
}

// diffHunkMark is a change in the stack: its file, its first line and side, and its top's distance below the top of the stack's viewport.
type diffHunkMark struct {
	Path string
	Side protocol.ReviewNoteSide
	Line int
	top  core.Points
}

// Hunk scrolls the next (step 1) or previous (step -1) change below or above the top of the stack's viewport to its top, and reports it; ok is false when there is none that way.
func (n *DiffNav) Hunk(step int) (diffHunkMark, bool) {
	if n.jumping != nil {
		n.jumping.jump, n.jumping = 0, nil
	}
	view, ok := n.Stack.Bounds()
	if !ok {
		return diffHunkMark{}, false
	}
	type entry struct {
		mark  diffHunkMark
		owner *DiffFileHunks
		box   core.Bounds
	}
	var marks []entry
	for h := range n.Hunks {
		body, ok := h.body.Bounds()
		if !ok {
			continue
		}
		hunks := h.view.Hunks()
		for _, b := range h.bounds {
			if b.Index < 0 || b.Index >= len(hunks) {
				continue
			}
			hk := hunks[b.Index]
			m := diffHunkMark{Path: h.path, Side: protocol.ReviewNoteSideNew, Line: max(hk.NewStart-1, 0), top: body.Origin.Y + b.Bounds.Origin.Y - view.Origin.Y}
			if hk.NewLines == 0 {
				m.Side, m.Line = protocol.ReviewNoteSideOld, max(hk.OldStart-1, 0)
			}
			marks = append(marks, entry{mark: m, owner: h, box: b.Bounds})
		}
	}
	slices.SortFunc(marks, func(a, b entry) int { return cmp.Compare(a.mark.top, b.mark.top) })
	pick := -1
	for i, e := range marks {
		if step > 0 && e.mark.top > 1 {
			pick = i
			break
		}
		if step < 0 && e.mark.top < -1 {
			pick = i
		}
	}
	if pick < 0 {
		return diffHunkMark{}, false
	}
	e := marks[pick]
	// A diff on the way there that is not built has the next change, which Far goes to.
	if w, top := n.nearestWaiting(step); w != nil && (step > 0) == (top < e.mark.top) {
		return diffHunkMark{}, false
	}
	e.owner.body.RevealBox(e.box, core.RevealOptions{Vertical: core.ScrollAlignStart})
	return e.mark, true
}

// Far brings a file into the stack whose changes Hunk could not find, and reports whether there was one that way.
func (n *DiffNav) Far(step int) bool { return n.far != nil && n.far(step) }

// GitOp runs one git mutation on the selected workspace's checkout and refreshes the diff.
type GitOp func(op func(ctx context.Context, cwd string) error, okMsg string)

// RefreshCheckout reads the selected workspace's checkout again. Goroutines may call it, so the selection is read on the graph goroutine.
func RefreshCheckout(app *state.AppState) {
	app.Scope.Post(func() {
		if ws := app.SelectedWorkspace(); ws != nil {
			app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
		}
	})
}

// DiffGitOp runs a git command of a page about changes on the selected workspace's checkout, and reads that again.
func DiffGitOp(app *state.AppState) GitOp {
	return func(op func(ctx context.Context, cwd string) error, okMsg string) {
		ws := app.GitWorkspace()
		if ws == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), state.GitChangeTimeout)
			defer cancel()
			if err := op(ctx, ws.Cwd); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				if okMsg != "" {
					app.NotifyInfo(okMsg)
				}
			})
			RefreshCheckout(app)
		}()
	}
}

// TurnStatLabel is a turn's "+N −M · K files" summary (t3code DiffStatLabel), or that it is still running.
func TurnStatLabel(cx *core.Scope, t state.TurnDiff) string {
	if t.Running() {
		return locales.DiffTurnInProgress(cx)
	}
	if t.Stat == nil {
		return ""
	}
	return locales.DiffTurnStat(cx, strconv.Itoa(t.Stat.Additions), strconv.Itoa(t.Stat.Deletions), t.Stat.Files)
}

// DiffSharesWorktree reports whether the turn shown ran beside another session in the same checkout (tracked).
func DiffSharesWorktree(app *state.AppState) bool {
	if app.DiffMode.Get() != protocol.DiffModeTurn {
		return false
	}
	t := app.DiffReview.SelectedTurn()
	return t != nil && t.Stat != nil && t.Stat.SharedWorktree
}

// DiffEmptyText says why there is no file to show (tracked).
func DiffEmptyText(cx *core.Scope, app *state.AppState) string {
	switch {
	case app.DiffReview.Error.Get() != nil:
		if app.DiffReview.Error.Get().Code == protocol.CheckoutErrCheckpointMissing {
			return locales.DiffCheckpointMissing(cx)
		}
		return app.DiffReview.Error.Get().Message
	case app.DiffMode.Get() == protocol.DiffModeTurn && app.DiffReview.SelectedTurn() == nil:
		return locales.DiffNoTurns(cx)
	case app.DiffReview.Loading.Get():
		return locales.DiffLoading(cx)
	case len(app.DiffFiles.Get()) > 0:
		return locales.DiffOnlyTests(cx)
	}
	return locales.DiffNoChanges(cx)
}

// DiffEmptyProblem reports whether something is in the way of the changes, rather than there being none: they could not be read, or there is no turn to show (tracked).
func DiffEmptyProblem(app *state.AppState) bool {
	return app.DiffReview.Error.Get() != nil || app.DiffMode.Get() == protocol.DiffModeTurn && app.DiffReview.SelectedTurn() == nil
}

// DiffRetryable reports whether reading the changes again may help: a checkpoint that is gone stays gone (tracked).
func DiffRetryable(app *state.AppState) bool {
	e := app.DiffReview.Error.Get()
	return e != nil && e.Code != protocol.CheckoutErrCheckpointMissing
}

// PaneLoading stands in the middle of a pane for what is still being read; label is read out for it.
func PaneLoading(id string, tint func() core.Color, label func() string) core.Node {
	return core.View{TestID: id, Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{
		ui.Spinner{Size: 20, LineWidth: 2, Tint: tint, LabelFunc: label},
	}}
}

// orderDiffFiles lists files in the order the stack shows them (state.OrderedPaths): the paths of order first, then the file tree's order, generated files last, keeping a path's staged and unstaged entries together.
func orderDiffFiles(files []protocol.CheckoutDiffFile, order []string) []protocol.CheckoutDiffFile {
	if len(files) <= 1 {
		return files
	}
	firstIdx := make(map[string]int, len(files))
	var nextIdx []int
	for i := range files {
		p := strings.Trim(files[i].Path, "/")
		if prev, exists := firstIdx[p]; !exists {
			firstIdx[p] = i
		} else {
			if nextIdx == nil {
				nextIdx = make([]int, len(files))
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
	out := make([]protocol.CheckoutDiffFile, 0, len(files))
	for _, p := range state.OrderedPaths(files, order) {
		idx, ok := firstIdx[strings.Trim(p, "/")]
		if !ok {
			continue
		}
		out = append(out, files[idx])
		if nextIdx != nil {
			for idx = nextIdx[idx]; idx >= 0; idx = nextIdx[idx] {
				out = append(out, files[idx])
			}
		}
	}
	return out
}

// DiffLanguageForPath maps common file extensions to Chroma canonical lexer names so uidiff.View hits O(1) lexers.Get instead of scanning 300+ glob patterns in lexers.Match. Unrecognized paths fall back to p unchanged.
func DiffLanguageForPath(p string) string {
	dot := strings.LastIndexByte(p, '.')
	if dot < 0 || dot == len(p)-1 {
		return p
	}
	if slash := strings.LastIndexByte(p, '/'); slash > dot {
		return p
	}
	ext := p[dot+1:]
	if len(ext) > 8 {
		return p
	}
	var lowerBuf [8]byte
	for i := 0; i < len(ext); i++ {
		c := ext[i]
		if c >= 'A' && c <= 'Z' {
			for j := 0; j < i; j++ {
				lowerBuf[j] = ext[j]
			}
			for j := i; j < len(ext); j++ {
				b := ext[j]
				if b >= 'A' && b <= 'Z' {
					b += 'a' - 'A'
				}
				lowerBuf[j] = b
			}
			ext = string(lowerBuf[:len(ext)])
			break
		}
	}
	switch ext {
	case "go":
		return "go"
	case "ts":
		return "typescript"
	case "tsx":
		return "tsx"
	case "js", "mjs", "cjs":
		return "javascript"
	case "jsx":
		return "jsx"
	case "py":
		return "python"
	case "rs":
		return "rust"
	case "json":
		return "json"
	case "yaml", "yml":
		return "yaml"
	case "toml":
		return "toml"
	case "md", "markdown":
		return "markdown"
	case "sh", "bash", "zsh":
		return "bash"
	case "css":
		return "css"
	case "scss":
		return "scss"
	case "html", "htm":
		return "html"
	case "xml":
		return "xml"
	case "sql":
		return "sql"
	case "swift":
		return "swift"
	case "c", "h":
		return "c"
	case "cpp", "cc", "cxx", "hpp":
		return "cpp"
	case "java":
		return "java"
	case "kt", "kts":
		return "kotlin"
	case "rb":
		return "ruby"
	case "php":
		return "php"
	case "cs":
		return "csharp"
	case "proto":
		return "protobuf"
	case "graphql", "gql":
		return "graphql"
	case "tf":
		return "terraform"
	case "lua":
		return "lua"
	case "zig":
		return "zig"
	case "dart":
		return "dart"
	case "txt", "log":
		return "plaintext"
	}
	return p
}

// DiffStatusLetter returns a single-character git diff status badge.
func DiffStatusLetter(status string) string {
	switch status {
	case "added":
		return "A"
	case "deleted":
		return "D"
	case "renamed":
		return "R"
	case "untracked":
		return "U"
	}
	return "M"
}

func DiffStatusColor(cx *core.Scope, status string) core.Color {
	switch status {
	case "added", "untracked":
		return theme.StatusSuccess(cx.Dark())
	case "deleted":
		return theme.StatusDanger(cx.Dark())
	}
	return theme.StatusWarning(cx.Dark())
}

// diffCounts shows a file's or folder's added and deleted line counts.
func diffCounts(cx *core.Scope, additions, deletions func() int) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, Gap: 4, FlexShrink: core.NoShrink},
		Children: []core.Node{
			core.Text{ContentFunc: func() string { return "+" + strconv.Itoa(additions()) }, Style: core.Style{FontFamily: ui.Mono, FontSize: 10.5},
				StyleFunc: func() core.Style { return core.Style{Color: theme.StatusSuccess(cx.Dark())} }},
			core.Text{ContentFunc: func() string { return "−" + strconv.Itoa(deletions()) }, Style: core.Style{FontFamily: ui.Mono, FontSize: 10.5},
				StyleFunc: func() core.Style { return core.Style{Color: theme.StatusDanger(cx.Dark())} }},
		},
	}
}

// diffSectionKey names a file's diff in the stack. A path has two while part of its change is staged.
type diffSectionKey struct {
	staged bool
	path   string
}

// DiffFilesView shows the changed files as a folder tree beside their diffs stacked one under another (t3code DiffFileTree and DiffPanel): choosing a file in the tree scrolls to its diff, and each diff collapses on its own. Generated files come last, greyed in the tree and closed under one "N generated files" row in the stack.
func DiffFilesView(cx *core.Scope, app *state.AppState, files func() []protocol.CheckoutDiffFile, runGitOp GitOp, notes DiffNoteHooks, hooks DiffStackHooks) core.Node {
	colors := ui.ColorsOf(cx)
	paneWidth := core.NewSignal(cx, core.Points(0))
	refs := map[string]*core.Ref{}
	generatedOpen := core.NewSignal(cx, false)
	selected := app.SelectedDiffPath
	if hooks.commit != nil {
		selected = hooks.commit.selected
	}
	hooks.heights = map[diffSectionKey]core.Points{}
	hooks.Nav.waiting = map[*diffWaiting]bool{}
	versionOpen, version := core.NewSignal(cx, false), core.NewSignalFunc(cx, protocol.CheckoutDiffFile{}, nil)
	hooks.version = func(f protocol.CheckoutDiffFile) {
		version.Set(f)
		versionOpen.Set(true)
	}
	type partitionedFiles struct {
		authored  []protocol.CheckoutDiffFile
		generated []protocol.CheckoutDiffFile
	}
	partitioned := core.NewMemoFunc(cx, func() partitionedFiles {
		all := files()
		hasGen := false
		for i := range all {
			if all[i].Generated {
				hasGen = true
				break
			}
		}
		if !hasGen {
			return partitionedFiles{authored: all}
		}
		p := partitionedFiles{authored: make([]protocol.CheckoutDiffFile, 0, len(all))}
		for _, f := range all {
			if f.Generated {
				p.generated = append(p.generated, f)
			} else {
				p.authored = append(p.authored, f)
			}
		}
		return p
	}, func(a, b partitionedFiles) bool {
		return diffFilesEqual(a.authored, b.authored) && diffFilesEqual(a.generated, b.generated)
	})
	authored := func() []protocol.CheckoutDiffFile { return partitioned.Get().authored }
	generated := func() []protocol.CheckoutDiffFile { return partitioned.Get().generated }
	if hooks.commit == nil && notes.anchored == nil {
		notes.anchored = newAnchoredNotesMemo(cx, app).Get
	}
	checkout := core.NewMemo(cx, app.CheckoutID).Get
	slots := map[*diffSectionSlot]struct{}{}
	syncPending := false
	disposed := false
	cx.Cleanup(func() { disposed = true })
	syncVisible := func() {
		if disposed || len(slots) == 0 {
			return
		}
		p := core.Untracked(cx, partitioned.Get)
		total := len(p.authored) + len(p.generated)
		allEager := total <= diffLazyMinFiles || total > diffStackMaxMounted
		view, hasView := hooks.Nav.Stack.Bounds()
		sel := selected.GetUntracked()
		overscan := max(view.Size.Height/2, diffViewportOverscan)
		topBound := view.Origin.Y - overscan
		botBound := view.Origin.Y + view.Size.Height + overscan
		cx.Batch(func() {
			for sl := range slots {
				want := allEager || sl.jump != 0 || (sel != "" && sl.path == sel)
				if !want {
					if hasView && view.Size.Height > 0 {
						if b, ok := sl.ref.Bounds(); ok {
							want = b.Origin.Y+b.Size.Height >= topBound && b.Origin.Y <= botBound
						} else {
							want = sl.initial
						}
					} else {
						want = sl.initial
					}
				}
				if sl.mounted.GetUntracked() != want {
					sl.mounted.Set(want)
				}
			}
		})
	}
	scheduleSyncVisible := func() {
		if syncPending || disposed {
			return
		}
		syncPending = true
		cx.Post(func() {
			syncPending = false
			syncVisible()
		})
	}
	ensurePathMounted := func(p string) {
		if p == "" {
			return
		}
		cx.Batch(func() {
			for sl := range slots {
				if sl.path == p && !sl.mounted.GetUntracked() {
					sl.mounted.Set(true)
				}
			}
		})
	}
	listed := core.NewMemo(cx, func() bool {
		return len(partitioned.Get().authored)+len(partitioned.Get().generated) > diffStackMaxMounted
	}).Get
	// The rows of the list: the files a reviewer reads, then the row that opens the generated ones, then those.
	rows := func() int {
		p := partitioned.Get()
		n := len(p.authored)
		if len(p.generated) > 0 {
			n++
			if generatedOpen.Get() {
				n += len(p.generated)
			}
		}
		return n
	}
	// row is the file in row i, or none for the row of the generated files.
	row := func(i int) (protocol.CheckoutDiffFile, bool) {
		p := partitioned.Get()
		if i < len(p.authored) {
			return p.authored[i], true
		}
		if i -= len(p.authored) + 1; i >= 0 && i < len(p.generated) {
			return p.generated[i], true
		}
		return protocol.CheckoutDiffFile{}, false
	}
	revealNow := func(p string) bool {
		if core.Untracked(cx, listed) {
			return core.Untracked(cx, func() bool {
				for i := range rows() {
					if f, ok := row(i); ok && f.Path == p {
						hooks.Nav.Stack.ScrollToIndex(i, true)
						return true
					}
				}
				return false
			})
		}
		r := refs[p]
		if r != nil {
			ensurePathMounted(p)
			r.Reveal(core.RevealOptions{Vertical: core.ScrollAlignStart, Animated: true})
			scheduleSyncVisible()
		}
		return r != nil
	}
	// reveal scrolls to a file's diff, first opening the generated files when it is one of them: its section mounts with the next commit, so the reveal waits for it.
	reveal := func(p string) {
		selected.Set(p)
		if revealNow(p) {
			return
		}
		if slices.ContainsFunc(core.Untracked(cx, generated), func(f protocol.CheckoutDiffFile) bool { return f.Path == p }) {
			generatedOpen.Set(true)
			app.Scope.Post(func() { revealNow(p) })
		}
	}

	type diffTreeRowMeta struct {
		name      string
		dir       bool
		status    string
		additions int
		deletions int
		generated bool
	}
	type diffTreeStructStamp struct {
		path      string
		generated bool
	}
	type diffTreeStructure struct {
		rootKeys   []any
		childKeys  map[string][]any
		pathByKey  map[string]string
		parentKeys map[string][]string
		initMeta   map[string]diffTreeRowMeta
		rev        uint64
	}
	var (
		prevStructStamps []diffTreeStructStamp
		prevTreeStruct   diffTreeStructure
		hasPrevTree      bool
	)
	// treeStruct rebuilds only when file paths or generated flags change, skipping BuildDiffTree on line-count or content edits.
	treeStruct := core.NewMemoFunc(cx, func() diffTreeStructure {
		fs := files()
		if hasPrevTree && len(fs) == len(prevStructStamps) {
			same := true
			for i := range fs {
				if fs[i].Path != prevStructStamps[i].path || fs[i].Generated != prevStructStamps[i].generated {
					same = false
					break
				}
			}
			if same {
				return prevTreeStruct
			}
		}
		if cap(prevStructStamps) < len(fs) {
			prevStructStamps = make([]diffTreeStructStamp, len(fs))
		} else {
			prevStructStamps = prevStructStamps[:len(fs)]
		}
		for i := range fs {
			prevStructStamps[i] = diffTreeStructStamp{path: fs[i].Path, generated: fs[i].Generated}
		}
		roots := state.BuildDiffTree(fs)
		ix := diffTreeStructure{
			rootKeys:   make([]any, len(roots)),
			childKeys:  make(map[string][]any, len(roots)+4),
			pathByKey:  make(map[string]string, len(fs)+len(roots)+4),
			parentKeys: make(map[string][]string, len(fs)),
			initMeta:   make(map[string]diffTreeRowMeta, len(fs)+len(roots)+4),
			rev:        prevTreeStruct.rev + 1,
		}
		var ancestors []string
		var walk func(ns []*state.DiffTreeNode, dst []any)
		walk = func(ns []*state.DiffTreeNode, dst []any) {
			for i, n := range ns {
				dst[i] = n.Key
				ix.pathByKey[n.Key] = n.Path
				ix.initMeta[n.Key] = diffTreeRowMeta{
					name:      n.Name,
					dir:       n.Dir,
					status:    n.Status,
					additions: n.Additions,
					deletions: n.Deletions,
					generated: n.Generated,
				}
				if n.Dir {
					ancestors = append(ancestors, n.Key)
					if len(n.Children) > 0 {
						ck := make([]any, len(n.Children))
						walk(n.Children, ck)
						ix.childKeys[n.Key] = ck
					}
					ancestors = ancestors[:len(ancestors)-1]
				} else if len(ancestors) > 0 {
					cp := make([]string, len(ancestors))
					copy(cp, ancestors)
					ix.parentKeys[n.Key] = cp
				}
			}
		}
		walk(roots, ix.rootKeys)
		prevTreeStruct = ix
		hasPrevTree = true
		return ix
	}, func(a, b diffTreeStructure) bool { return a.rev == b.rev })

	// treeMeta applies line-count/status deltas synchronously in the same commit
	// without rebuilding BuildDiffTree or waking ui.Tree.Roots/Children/RowLabel.
	type diffTreeStatStamp struct {
		status    string
		additions int
		deletions int
		key       string // "" for what has no row
		first     bool   // the entry whose status the row shows, as a path has a staged and an unstaged one
	}
	type diffTreeMetaState struct {
		byKey map[string]diffTreeRowMeta
		rev   uint64
	}
	var (
		appliedTreeRev uint64
		prevStatStamps []diffTreeStatStamp
		curMetaState   diffTreeMetaState
	)
	treeMeta := core.NewMemoFunc(cx, func() diffTreeMetaState {
		fs := files()
		ix := treeStruct.Get()
		if ix.rev != appliedTreeRev {
			appliedTreeRev = ix.rev
			if cap(prevStatStamps) < len(fs) {
				prevStatStamps = make([]diffTreeStatStamp, len(fs))
			} else {
				prevStatStamps = prevStatStamps[:len(fs)]
			}
			seen := make(map[string]struct{}, len(fs))
			for i := range fs {
				f := &fs[i]
				p := strings.Trim(f.Path, "/")
				key, first := "", false
				if p != "" {
					_, dup := seen[p]
					seen[p] = struct{}{}
					key, first = "f:"+p, !dup
				}
				prevStatStamps[i] = diffTreeStatStamp{
					status:    f.Status,
					additions: f.Additions,
					deletions: f.Deletions,
					key:       key,
					first:     first,
				}
			}
			curMetaState = diffTreeMetaState{byKey: ix.initMeta, rev: curMetaState.rev + 1}
			return curMetaState
		}
		changed := false
		for i := range fs {
			st := &prevStatStamps[i]
			if st.key == "" {
				continue
			}
			f := &fs[i]
			if f.Status == st.status && f.Additions == st.additions && f.Deletions == st.deletions {
				continue
			}
			changed = true
			dAdd := f.Additions - st.additions
			dDel := f.Deletions - st.deletions
			st.status, st.additions, st.deletions = f.Status, f.Additions, f.Deletions
			if m, ok := curMetaState.byKey[st.key]; ok {
				if st.first {
					m.status = f.Status
				}
				m.additions += dAdd
				m.deletions += dDel
				curMetaState.byKey[st.key] = m
			}
			if dAdd != 0 || dDel != 0 {
				for _, dirKey := range ix.parentKeys[st.key] {
					if dm, ok := curMetaState.byKey[dirKey]; ok {
						dm.additions += dAdd
						dm.deletions += dDel
						curMetaState.byKey[dirKey] = dm
					}
				}
			}
		}
		if changed {
			curMetaState.rev++
		}
		return curMetaState
	}, func(a, b diffTreeMetaState) bool { return a.rev == b.rev })
	closedDirs := core.NewSignalFunc(cx, map[string]bool{}, nil)
	folders := &core.Ref{}
	motion.Reflow(cx, folders, func() { closedDirs.Get() })
	selection := ui.NewSelection(cx, false)
	// Notes and search results use the same selection as keyboard navigation.
	if notes.Reveal != nil {
		cx.Effect(func() {
			p := notes.Reveal.Get()
			if p == "" {
				return
			}
			cx.Untrack(func() {
				notes.Reveal.Set("")
				selection.Set("f:" + p)
			})
		})
	}
	cx.Effect(func() {
		key, _ := selection.Cursor().(string)
		p, ok := strings.CutPrefix(key, "f:")
		if !ok {
			return
		}
		cx.Untrack(func() { reveal(p) })
	})

	tree := ui.Tree{
		TestID:      "diff-file-tree",
		Ref:         folders,
		Label:       locales.DiffChangedFiles(cx),
		ToggleLabel: locales.DiffToggleFolder(cx),
		Selection:   selection,
		Roots:       func() []any { return treeStruct.Get().rootKeys },
		Children: func(key any) []any {
			k, _ := key.(string)
			return treeStruct.Get().childKeys[k]
		},
		Expanded: func(key any) bool { k, _ := key.(string); return !closedDirs.Get()[k] },
		OnExpand: func(key any, expanded bool) {
			k, _ := key.(string)
			closedDirs.Update(func(m map[string]bool) map[string]bool {
				next := make(map[string]bool, len(m)+1)
				for kk, v := range m {
					next[kk] = v
				}
				if expanded {
					delete(next, k)
				} else {
					next[k] = true
				}
				return next
			})
		},
		RowLabel: func(key any) string {
			k, _ := key.(string)
			return treeStruct.Get().pathByKey[k]
		},
		Row: func(cx *core.Scope, item ui.TreeItem) core.Node {
			cur := core.NewMemo(cx, func() diffTreeRowMeta {
				k, _ := item.Key().(string)
				return treeMeta.Get().byKey[k]
			}).Get
			line := core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{
					theme.IconOf(func() *core.SVG {
						if cur().dir {
							return lucide.Folder()
						}
						return lucide.File()
					}, 13, colors.Muted),
					core.Text{ContentFunc: func() string { return cur().name }, MaxLines: 1,
						Style: core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						StyleFunc: func() core.Style {
							if cur().generated {
								return core.Style{Color: colors.Muted()}
							}
							return core.Style{Color: colors.Text()}
						}},
					diffCounts(cx, func() int { return cur().additions }, func() int { return cur().deletions }),
					core.Show{
						When: func() bool { return !cur().dir },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{ContentFunc: func() string { return DiffStatusLetter(cur().status) },
								Style:     core.Style{FontFamily: ui.Mono, FontSize: 10.5, FontWeight: core.FontWeightSemibold, Width: core.Pt(10)},
								StyleFunc: func() core.Style { return core.Style{Color: DiffStatusColor(cx, cur().status)} }}
						},
					},
				},
			}
			file := func() string {
				k, _ := item.Key().(string)
				return treeStruct.Get().pathByKey[k]
			}
			menu := changedFileMenu(app, file, func() bool { return hooks.commit == nil && cur().status != "deleted" }, line)
			menu.Style = core.Style{Direction: core.Row, FlexGrow: 1, MinWidth: core.Pt(0)}
			return core.Show{When: func() bool { return cur().dir }, Then: func(*core.Scope) core.Node { return line }, Else: func(*core.Scope) core.Node { return menu }}
		},
		Style: core.Style{FlexGrow: 1},
	}

	section := func(cx *core.Scope, item func() protocol.CheckoutDiffFile, index func() int) core.Node {
		ref := &core.Ref{}
		path := core.Untracked(cx, item).Path
		if refs[path] == nil {
			refs[path] = ref
		}
		p := core.Untracked(cx, partitioned.Get)
		total := len(p.authored) + len(p.generated)
		initial := total <= diffLazyMinFiles || total > diffStackMaxMounted || core.Untracked(cx, index) < diffInitialMounted || path == selected.GetUntracked()
		slot := &diffSectionSlot{path: path, ref: ref, mounted: core.NewSignal(cx, initial), initial: initial}
		slots[slot] = struct{}{}
		cx.Cleanup(func() {
			delete(slots, slot)
			if refs[path] == ref {
				delete(refs, path)
			}
		})
		return core.View{Ref: ref, Children: []core.Node{diffFileSection(cx, app, checkout, item, slot, runGitOp, notes, hooks, false, false)}}
	}
	sectionKey := func(f protocol.CheckoutDiffFile) diffSectionKey {
		return diffSectionKey{staged: f.Staged, path: f.Path}
	}
	diffFileEqual := func(a, b protocol.CheckoutDiffFile) bool { return a == b }
	var (
		prevVisAuthored  int
		prevVisGenerated int
		prevVisFirstPath string
		prevVisGenOpen   bool
		prevVisSelected  string
		hasPrevVis       bool
	)
	cx.Effect(func() {
		p := partitioned.Get()
		genOpen := generatedOpen.Get()
		sel := selected.Get()
		firstPath := ""
		if len(p.authored) > 0 {
			firstPath = p.authored[0].Path
		}
		if hasPrevVis && len(p.authored) == prevVisAuthored && len(p.generated) == prevVisGenerated &&
			firstPath == prevVisFirstPath && genOpen == prevVisGenOpen && sel == prevVisSelected {
			return
		}
		hasPrevVis = true
		prevVisAuthored, prevVisGenerated, prevVisFirstPath = len(p.authored), len(p.generated), firstPath
		prevVisGenOpen, prevVisSelected = genOpen, sel
		cx.Untrack(scheduleSyncVisible)
	})
	// j and k step through the files in the stack's order, selecting each in the tree.
	hooks.Nav.File = func(step int) bool {
		fs := files()
		if len(fs) == 0 {
			return false
		}
		// Before any file is selected, the next one is the first.
		at := slices.IndexFunc(fs, func(f protocol.CheckoutDiffFile) bool { return f.Path == selected.GetUntracked() })
		next := at + step
		if next < 0 || next >= len(fs) {
			return false
		}
		p := fs[next].Path
		selection.Set("f:" + p)
		reveal(p)
		return true
	}
	hooks.Nav.far = func(step int) bool {
		at, ok := hooks.Nav.Stack.ListPosition()
		if !ok {
			w := core.Untracked(cx, func() *diffWaiting { w, _ := hooks.Nav.nearestWaiting(step); return w })
			if w == nil {
				return false
			}
			w.slot.jump, hooks.Nav.jumping = step, w.slot
			w.slot.mounted.Set(true)
			return true
		}
		return core.Untracked(cx, func() bool {
			for i := at.Index + step; i >= 0 && i < rows(); i += step {
				f, ok := row(i)
				if !ok || refs[f.Path] != nil || f.Additions+f.Deletions == 0 || DiffWithheld(f) {
					continue
				}
				// Going up, the file ends where the viewport starts, so its last change is the next one up.
				hooks.Nav.Stack.ScrollToIndex(i+max(-step, 0), false)
				return true
			}
			return false
		})
	}
	cx.Cleanup(func() { hooks.Nav.File, hooks.Nav.far = nil, nil })
	stackStyle := core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}
	// A stack scrolled away from its first file is being read, so a first ranking no longer reorders it on its own.
	onStackScroll := func(e core.ScrollEvent) {
		if scrolled := e.Offset.Y > 1; scrolled != hooks.Scrolled.GetUntracked() {
			hooks.Scrolled.Set(scrolled)
		}
	}
	type diffListRowKind uint8
	const (
		diffListRowGenHeader diffListRowKind = iota
		diffListRowWithheld
		diffListRowFile
	)
	list := core.List{
		Ref:      hooks.Nav.Stack,
		TestID:   "diff-file-stack",
		Style:    stackStyle,
		OnScroll: onStackScroll,
		Count:    rows,
		Key: func(i int) any {
			if f, ok := row(i); ok {
				return sectionKey(f)
			}
			return diffSectionKey{}
		},
		RowType: func(i int) any {
			f, ok := row(i)
			if !ok {
				return diffListRowGenHeader
			}
			if DiffWithheld(f) && !DiffShowsImages(f) {
				return diffListRowWithheld
			}
			return diffListRowFile
		},
		EstimatedSize: 80,
		MaxCells:      8,
		Row: func(cx *core.Scope, r core.ListRow) core.Node {
			if r.Type() == diffListRowGenHeader {
				return diffGeneratedGroupHeader(cx, func() int { return len(generated()) }, generatedOpen)
			}
			item := core.NewMemoFunc(cx, func() protocol.CheckoutDiffFile {
				f, _ := row(r.Index())
				return f
			}, diffFileEqual).Get
			ref := &core.Ref{}
			var trackedPath string
			cx.Effect(func() {
				p := item().Path
				cx.Untrack(func() {
					if trackedPath != "" && trackedPath != p && refs[trackedPath] == ref {
						delete(refs, trackedPath)
					}
					trackedPath = p
					if p != "" && refs[p] == nil {
						refs[p] = ref
					}
				})
			})
			cx.Cleanup(func() {
				if trackedPath != "" && refs[trackedPath] == ref {
					delete(refs, trackedPath)
				}
			})
			return core.View{Ref: ref, Children: []core.Node{
				diffFileSection(cx, app, checkout, item, nil, runGitOp, notes, hooks, true, r.Type() == diffListRowWithheld),
			}}
		},
	}
	stack := core.Scroll{
		Ref:      hooks.Nav.Stack,
		TestID:   "diff-file-stack",
		Style:    stackStyle,
		OnLayout: func(core.Bounds) { syncVisible() },
		OnScroll: func(e core.ScrollEvent) {
			onStackScroll(e)
			syncVisible()
		},
		Children: []core.Node{
			core.View{
				Ref: hooks.Top,
				Children: []core.Node{
					core.EachFunc(authored, sectionKey, diffFileEqual, section),
					core.Show{
						When: func() bool { return len(generated()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{Children: []core.Node{
								diffGeneratedGroupHeader(cx, func() int { return len(generated()) }, generatedOpen),
								motion.Reveal{
									When: generatedOpen.Get,
									Then: func(cx *core.Scope) core.Node {
										return core.View{Children: []core.Node{core.EachFunc(generated, sectionKey, diffFileEqual, section)}}
									},
								},
							}}
						},
					},
				},
			},
		},
	}

	return core.View{
		Style:    core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		OnLayout: func(b core.Bounds) { paneWidth.Set(b.Size.Width) },
		Children: []core.Node{
			core.Show{
				When: func() bool { return paneWidth.Get() >= diffTreeMinPaneWidth },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Width: core.Pt(236), FlexShrink: core.NoShrink, MinHeight: core.Pt(0), Borders: core.Edges{Right: 1}},
						StyleFunc: func() core.Style {
							return core.Style{BorderColors: core.EdgeColors{Right: colors.Line()}}
						},
						Children: []core.Node{tree},
					}
				},
			},
			core.Show{When: listed, Then: func(cx *core.Scope) core.Node {
				motion.Fold(cx, hooks.Nav.Stack, generatedOpen.Get)
				return list
			}, Else: func(*core.Scope) core.Node { return stack }},
			fileVersionDialog(cx, app, versionOpen, version),
		},
	}
}

// diffFileSection is one file of the stacked diffs: a header with its path, counts and actions, and its diff unless collapsed.
func diffFileSection(cx *core.Scope, app *state.AppState, checkout func() string, file func() protocol.CheckoutDiffFile, slot *diffSectionSlot, runGitOp GitOp, notes DiffNoteHooks, hooks DiffStackHooks, recycled bool, withheldOnly bool) core.Node {
	colors := ui.ColorsOf(cx)
	readOnly := hooks.commit != nil
	var collapsed func() bool
	var toggle func()
	if readOnly {
		collapsed = core.NewMemo(cx, func() bool { return hooks.commit.closed.Get()[file().Path] }).Get
		toggle = func() { hooks.commit.setClosed(file().Path, !collapsed()) }
	} else {
		collapsed = core.NewMemo(cx, func() bool {
			if !app.DiffReview.HasCollapsed() && !app.DiffReview.HasViewed() {
				return false
			}
			return app.DiffReview.Collapsed(checkout(), file())
		}).Get
		toggle = func() { app.DiffReview.SetCollapsed(checkout(), file().Path, !collapsed()) }
	}
	// In non-recycled stack mode, sections are keyed per file so static per-path button TestIDs stay put.
	// In recycled list mode, the root view and row action controls update their TestIDs dynamically via TestIDFunc.
	var staticTestID string
	var testIDFunc func() string
	id := func(part string) string { return "" }
	idFunc := func(part string) func() string { return nil }
	if recycled {
		testIDFunc = func() string { return "diff-file-" + file().Path }
		idFunc = func(part string) func() string {
			prefix := "diff-file-" + part + "-"
			return func() string { return prefix + file().Path }
		}
	} else {
		path := core.Untracked(cx, file).Path
		staticTestID = "diff-file-" + path
		id = func(part string) string { return "diff-file-" + part + "-" + path }
	}
	gitButton := func(part string, icon func() *core.SVG, label func() string, op func(cl *client.Client, ctx context.Context, cwd string, paths []string) error) core.Node {
		return motion.IconButton{
			TestID:     id(part),
			TestIDFunc: idFunc(part),
			Icon:       icon,
			Size:       24,
			LabelFunc:  label,
			OnPress: func() {
				cl := app.AskedClient()
				if cl == nil {
					return
				}
				p := app.CheckoutPath(file().Path)
				runGitOp(func(ctx context.Context, cwd string) error { return op(cl, ctx, cwd, []string{p}) }, "")
			},
		}
	}

	return core.View{
		TestID:     staticTestID,
		TestIDFunc: testIDFunc,
		Style:      core.Style{Borders: core.Edges{Bottom: 1}},
		StyleFunc:  func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
		Children: []core.Node{
			changedFileMenu(app, func() string { return file().Path }, func() bool { return !readOnly && file().Status != "deleted" }, core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(4, 10), MinHeight: core.Pt(34)},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset()}
				},
				Children: []core.Node{
					motion.Button{
						TestID:     id("toggle"),
						TestIDFunc: idFunc("toggle"),
						LabelFunc: func() string {
							if collapsed() {
								return locales.DiffExpandFile(cx)
							}
							return locales.DiffCollapseFile(cx)
						},
						Expanded: func() bool { return !collapsed() },
						OnPress:  func(core.PressEvent) { toggle() },
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0),
							Padding: core.Symmetric(2, 4), CornerRadius: 6},
						StyleFunc: func() core.Style {
							return core.Style{Hover: &core.Style{Background: colors.Hover()}}
						},
						Children: []core.Node{
							theme.IconOf(func() *core.SVG {
								if collapsed() {
									return lucide.ChevronRight()
								}
								return lucide.ChevronDown()
							}, 14, colors.Muted),
							core.Text{ContentFunc: func() string { return DiffStatusLetter(file().Status) },
								Style:     core.Style{FontFamily: ui.Mono, FontSize: 11, FontWeight: core.FontWeightSemibold},
								StyleFunc: func() core.Style { return core.Style{Color: DiffStatusColor(cx, file().Status)} }},
							core.Text{
								ContentFunc: func() string {
									f := file()
									if f.OldPath != "" {
										return f.OldPath + " → " + f.Path
									}
									return f.Path
								},
								MaxLines: 1,
								Style:    core.Style{FontFamily: ui.Mono, FontSize: 12, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
								StyleFunc: func() core.Style {
									if file().Generated {
										return core.Style{Color: colors.Muted()}
									}
									return core.Style{Color: colors.Text()}
								},
							},
							diffCounts(cx, func() int { return file().Additions }, func() int { return file().Deletions }),
							core.Show{
								When: func() bool {
									return !readOnly && app.DiffReview.HasViewed() && app.DiffReview.ViewedChanged(checkout(), file())
								},
								Then: func(cx *core.Scope) core.Node {
									return motion.Badge{TextFunc: func() string { return locales.DiffFileChanged(cx) }, Variant: ui.BadgeWarn}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink},
						Children: []core.Node{
							motion.IconButton{
								TestID:     id("copy"),
								TestIDFunc: idFunc("copy"),
								Icon:       lucide.Copy,
								Size:       24,
								LabelFunc:  func() string { return locales.DiffCopyPath(cx) },
								OnPress:    func() { cx.SetClipboard(file().Path) },
							},
							core.Show{
								When: func() bool { return readOnly || app.DiffMode.Get() == protocol.DiffModeTurn },
								Then: func(cx *core.Scope) core.Node {
									return motion.IconButton{
										TestID:     id("version"),
										TestIDFunc: idFunc("version"),
										Icon:       lucide.FileClock,
										Size:       24,
										LabelFunc:  func() string { return locales.DiffViewVersion(cx) },
										Disabled:   func() bool { return !hasVersion(file()) },
										OnPress:    func() { hooks.version(file()) },
									}
								},
							},
							core.Show{
								When: func() bool { return !readOnly },
								Then: func(cx *core.Scope) core.Node {
									return core.Group{
										motion.IconButton{
											TestID:     id("open"),
											TestIDFunc: idFunc("open"),
											Icon:       lucide.SquarePen,
											Size:       24,
											LabelFunc:  func() string { return locales.DiffOpenInEditor(cx) },
											Disabled:   func() bool { return file().Status == "deleted" },
											OnPress:    func() { app.OpenFile(app.WorkspacePath(file().Path)) },
										},
										core.Show{
											When: func() bool { return file().Staged },
											Then: func(cx *core.Scope) core.Node {
												return gitButton("unstage", lucide.Minus, func() string { return locales.DiffUnstageFile(cx) }, (*client.Client).UnstageFiles)
											},
											Else: func(cx *core.Scope) core.Node {
												return gitButton("stage", lucide.Plus, func() string { return locales.DiffStageFile(cx) }, (*client.Client).StageFiles)
											},
										},
										core.Show{
											When: func() bool {
												return hooks.Discard != nil && app.DiffMode.Get() == protocol.DiffModeWorkingTree && !file().Staged
											},
											Then: func(cx *core.Scope) core.Node {
												return motion.IconButton{
													TestID:     id("discard"),
													TestIDFunc: idFunc("discard"),
													Icon:       lucide.Undo2,
													Size:       24,
													LabelFunc:  func() string { return locales.DiffDiscard(cx) },
													OnPress:    func() { hooks.Discard(file()) },
												}
											},
										},
										motion.Checkbox{
											TestID:     id("viewed"),
											TestIDFunc: idFunc("viewed"),
											Checked:    func() bool { return app.DiffReview.HasViewed() && app.DiffReview.Viewed(checkout(), file()) },
											OnChange:   func(v bool) { app.DiffReview.SetViewed(checkout(), file(), v) },
											TextFunc:   func() string { return locales.DiffViewed(cx) },
										},
									}
								},
							},
						},
					},
				},
			}),
			motion.Reveal{
				When: func() bool { return !collapsed() },
				Then: func(cx *core.Scope) core.Node {
					if withheldOnly {
						return diffFileNotice(cx, file, hooks, recycled)
					}
					return diffFileBody(cx, app, file, slot, notes, hooks, recycled)
				},
			},
		},
	}
}

// diffFileBody is one stacked file's diff, with its inline review annotations. A uidiff.View has no height of its own: its rows scroll in an absolutely positioned core.Scroll (nsgo base/diff/view.go:453-455), so the body starts at an estimated height, takes the content height the view reports through OnScroll, and the pane's scroll view scrolls the whole stack (https://github.com/nsgo-dev/nsgo/issues/3021). Each file gets its own view, built from the file's whole old and new content, under the stack's own header with its viewed state, collapse and notices, rather than one multi-file Patch view. For large stacks, offscreen files hold their height with a lightweight placeholder until scrolled near the viewport.
func diffFileBody(cx *core.Scope, app *state.AppState, file func() protocol.CheckoutDiffFile, slot *diffSectionSlot, notes DiffNoteHooks, hooks DiffStackHooks, recycled bool) core.Node {
	at := core.NewMemo(cx, func() diffSectionKey {
		f := file()
		return diffSectionKey{staged: f.Staged, path: f.Path}
	})
	height := core.NewSignal(cx, core.Points(160))
	if recycled {
		cx.Effect(func() {
			k := at.Get()
			cx.Untrack(func() {
				if known := hooks.heights[k]; known > 0 {
					height.Set(known)
				} else {
					height.Set(160)
				}
			})
		})
	} else if known := hooks.heights[at.GetUntracked()]; known > 0 {
		height.Set(known)
	}
	sized := core.Style{Width: core.Pct(100)}
	styleFunc := func() core.Style { return core.Style{Height: core.Pt(height.Get())} }
	onScroll := func(e core.ScrollEvent) {
		if h := e.ContentSize.Height; h > 0 {
			height.Set(h)
			hooks.heights[at.GetUntracked()] = h
		}
	}
	fileFn := func() *protocol.CheckoutDiffFile { f := file(); return &f }
	withheld := core.NewMemo(cx, func() bool { return DiffWithheld(file()) }).Get
	showsImages := core.NewMemo(cx, func() bool { return DiffShowsImages(file()) }).Get
	renderMounted := func(cx *core.Scope) core.Node {
		path := core.NewMemo(cx, func() string { return file().Path }).Get
		lang := core.NewMemo(cx, func() string { return DiffLanguageForPath(path()) }).Get
		showsPatch := core.NewMemo(cx, func() bool { return DiffShowsPatch(app, file()) }).Get
		var annotations func() []basediff.Annotation
		if notes.anchored != nil {
			annotations = reviewNoteAnnotationsWith(cx, notes.anchored, path)
		} else {
			annotations = core.NewMemoFunc(cx, ReviewNoteAnnotations(app, path), slices.Equal).Get
		}
		selectLines := func(lines *basediff.LineRange) { notes.SelectLines(file().Path, lines) }
		renderAnnotation := func(cx *core.Scope, a basediff.Annotation) core.Node {
			return reviewNoteCardWith(cx, app, notes.anchored, path, a.ID)
		}
		renderAdd := func(cx *core.Scope, lines basediff.LineRange) core.Node {
			return motion.IconButton{
				Icon:    lucide.MessageSquarePlus,
				Size:    20,
				Label:   locales.DiffReviewComment(cx),
				OnPress: func() { notes.Start(file().Path, lines) },
			}
		}
		// The notes and the whitespace choice belong to the review of the workspace's own changes.
		if hooks.commit != nil {
			showsPatch = core.NewMemo(cx, func() bool { return file().TooLarge }).Get
			annotations, selectLines, renderAnnotation, renderAdd = nil, nil, nil, nil
		}
		oldVal := core.NewMemo(cx, func() string { return file().OldContent }).Get
		newVal := core.NewMemo(cx, func() string { return file().NewContent }).Get
		// The view reports its changes' boxes, which n and p step through across the stack.
		hunks := &DiffFileHunks{path: core.Untracked(cx, file).Path, body: &core.Ref{}, view: &basediff.Ref{}}
		if recycled {
			cx.Effect(func() {
				p := path()
				cx.Untrack(func() {
					hunks.path = p
					// The row showed another file, which may have been scrolled sideways.
					hunks.view.SetSidewaysOffset(0)
				})
			})
		}
		hooks.Nav.Hunks[hunks] = true
		cx.Cleanup(func() { delete(hooks.Nav.Hunks, hunks) })
		onHunks := func(b []basediff.HunkBounds) {
			hunks.bounds = b
			if slot != nil && slot.jump != 0 && len(b) > 0 {
				cx.Post(func() { finishJump(app, slot) })
			}
		}
		return core.View{Ref: hunks.body, Children: []core.Node{core.Show{
			When: showsPatch,
			Then: func(cx *core.Scope) core.Node {
				return PatchDiffView(cx, app, fileFn, onScroll, styleFunc, hunks.view, onHunks)
			},
			Else: func(cx *core.Scope) core.Node {
				return uidiff.View{
					TestID:                "diff-viewer",
					OldValue:              oldVal,
					NewValue:              newVal,
					LanguageFunc:          lang,
					UnifiedFunc:           app.DiffUnified.Get,
					SoftWrapFunc:          app.DiffReview.WrapLines.Get,
					Selectable:            true,
					FontFamily:            app.CodeFamily(),
					FontSizeFunc:          app.CodeFontSize,
					Annotations:           annotations,
					RenderAnnotation:      renderAnnotation,
					RenderAddAnnotation:   renderAdd,
					OnLineSelectionChange: selectLines,
					OnScroll:              onScroll,
					OnHunkBoundsChange:    onHunks,
					Ref:                   hunks.view,
					Style:                 sized,
					StyleFunc:             styleFunc,
				}
			},
		}}}
	}
	return core.View{
		Children: []core.Node{
			diffFileNotice(cx, file, hooks, recycled),
			core.Show{When: showsImages, Then: func(cx *core.Scope) core.Node { return DiffImages(cx, app, file, false) }},
			core.Show{
				When: func() bool { return !withheld() },
				Then: func(cx *core.Scope) core.Node {
					if slot == nil {
						return renderMounted(cx)
					}
					return core.Show{
						When: slot.mounted.Get,
						Then: renderMounted,
						Else: func(cx *core.Scope) core.Node {
							w := &diffWaiting{slot: slot, file: file, body: &core.Ref{}}
							hooks.Nav.waiting[w] = true
							cx.Cleanup(func() { delete(hooks.Nav.waiting, w) })
							return core.View{Ref: w.body, Style: sized, StyleFunc: styleFunc}
						},
					}
				},
			},
		},
	}
}

// turnDiffChip is the compact "+N −M · K files" summary under a finished turn's reply; pressing it opens the diff pane scoped to that turn (t3code DiffStatLabel in the chat timeline).
func turnDiffChip(cx *core.Scope, app *state.AppState, turnID func() string) core.Node {
	colors := ui.ColorsOf(cx)
	turn := func() *state.TurnDiff {
		id := turnID()
		if id == "" {
			return nil
		}
		return app.DiffReview.TurnByID(id)
	}
	return core.Show{
		When: func() bool { t := turn(); return t != nil && !t.Running() && t.Stat != nil && t.Stat.Files > 0 },
		Then: func(cx *core.Scope) core.Node {
			return motion.Button{
				TestID:    "turn-diff-chip-" + core.Untracked(cx, turnID),
				LabelFunc: func() string { return locales.DiffViewTurnChanges(cx) },
				OnPress:   func(core.PressEvent) { app.DiffReview.OpenTurn(turnID()) },
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(2, 8), CornerRadius: 999, BorderWidth: 1},
				StyleFunc: func() core.Style {
					return core.Style{BorderColor: colors.Line(), Hover: &core.Style{Background: colors.Hover()}}
				},
				Children: []core.Node{
					theme.Icon(lucide.FileDiff, 12, colors.Muted),
					theme.Textf(func() string {
						if t := turn(); t != nil {
							return TurnStatLabel(cx, *t)
						}
						return ""
					}, 11, ui.Regular, colors.Muted),
					core.Show{
						When: func() bool { t := turn(); return t != nil && t.Stat != nil && t.Stat.SharedWorktree },
						Then: func(cx *core.Scope) core.Node {
							return theme.Icon(lucide.Users, 12, func() core.Color { return theme.StatusWarning(cx.Dark()) })
						},
					},
				},
			}
		},
	}
}
