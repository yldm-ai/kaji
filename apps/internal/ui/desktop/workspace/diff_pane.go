package workspace

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	basediff "github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// diffPane is the Review pane, Paseo's Diff & Code Review workflow powered by NSGo's ui/diff.View: the branch, a turn, the uncommitted or staged changes or the branch's commits compared, Unified vs Split view, Stage/Unstage/Discard, durable inline review notes, and the comment column (diff_notes.go) that lists them with the pull request's threads and sends them to a session. Its keys (shortcuts_review.go) step through files and changes, write a note and send the comments. Commits go through Ship's Commit… dialog.
func diffPane(cx *core.Scope, app *state.AppState) core.Node {
	// body holds the tree, the diffs and the comments, which all change with these.
	body := &core.Ref{}
	motion.Reflow(cx, body, func() {
		app.DiffReview.HideTests.Get()
		app.DiffReview.Order.Get()
		app.ReviewNotes.Filter.Get()
		app.DiffIgnoreWhitespace.Get()
	})
	colors := ui.ColorsOf(cx)
	draft := app.ReviewNotes.Draft
	// focusNote puts the keyboard in the note the user starts, but not in one that comes back with its checkout.
	focusNote := false
	// selectedLines are the lines last selected on a file's numbers, which the 'c' key writes a note on.
	selectedLines := core.NewSignal[*workspace.DiffNoteDraft](cx, nil)
	revealFile := core.NewSignal(cx, "")
	// The pane stays mounted across workspaces, so a line selection made in one checkout must not write a note into the next.
	cx.Effect(func() {
		app.CheckoutID()
		cx.Untrack(func() { selectedLines.Set(nil) })
	})

	// discarding is the file whose changes wait for an answer, with no path while none does.
	discarding := core.NewSignal(cx, protocol.CheckoutDiffFile{})
	generatedLoads := workspace.NewGeneratedLoads(cx)
	nav := &workspace.DiffNav{Stack: &core.Ref{}, Hunks: map[*workspace.DiffFileHunks]bool{}}
	stackHooks := workspace.DiffStackHooks{
		Nav:      nav,
		Scrolled: core.NewSignal(cx, false),
		Top:      &core.Ref{},
		Load:     func(f protocol.CheckoutDiffFile) { generatedLoads.Load(app, f) },
		Loading:  func(f protocol.CheckoutDiffFile) bool { return generatedLoads.IsLoading(app, f) },
		Discard:  func(f protocol.CheckoutDiffFile) { discarding.Set(f) },
	}
	workspace.RequestDiffRanking(cx, app, stackHooks.Scrolled)

	visibleFiles := workspace.VisibleDiffFiles(cx, app, generatedLoads)
	selectedFile := core.NewMemoFunc(cx, func() *protocol.CheckoutDiffFile {
		files := visibleFiles.Get()
		if len(files) == 0 {
			return nil
		}
		path := app.SelectedDiffPath.Get()
		for i := range files {
			if files[i].Path == path {
				cp := files[i]
				return &cp
			}
		}
		cp := files[0]
		return &cp
	}, func(a, b *protocol.CheckoutDiffFile) bool {
		if a == b {
			return true
		}
		if a == nil || b == nil {
			return false
		}
		return *a == *b
	})
	hasVisibleFiles := core.NewMemo(cx, func() bool { return len(visibleFiles.Get()) > 0 }).Get

	refreshDiff := func() { workspace.RefreshCheckout(app) }
	workspace.SubscribeLiveDiff(cx, app)

	// writeNote opens the note composer on d's lines. What was typed for other lines moves along.
	writeNote := func(d workspace.DiffNoteDraft) {
		app.SelectedDiffPath.Set(d.Path)
		cx.Untrack(func() {
			typed, _ := draft()
			focusNote = true
			n := workspace.NewReviewNote(visibleFiles.Get(), d, typed.Note.Body)
			n.ID = typed.Note.ID
			app.ReviewNotes.SetDraft(n)
		})
	}
	startNote := func(path string, lines basediff.LineRange) {
		writeNote(workspace.DiffNoteDraft{Path: path, Side: workspace.NoteSide(lines.Side), Start: min(lines.Start, lines.End), End: max(lines.Start, lines.End)})
	}
	noteHooks := workspace.DiffNoteHooks{
		Start: startNote,
		SelectLines: func(path string, lines *basediff.LineRange) {
			if lines == nil {
				if cur := selectedLines.GetUntracked(); cur != nil && cur.Path == path {
					selectedLines.Set(nil)
				}
				return
			}
			selectedLines.Set(&workspace.DiffNoteDraft{Path: path, Side: workspace.NoteSide(lines.Side), Start: lines.Start, End: lines.End})
		},
		Reveal: revealFile,
	}
	// addNoteHere opens the note composer on the selected lines, else on the first line of the selected file (Orca's 'c' on the focused line).
	addNoteHere := func() {
		if sel := selectedLines.GetUntracked(); sel != nil && slices.ContainsFunc(visibleFiles.GetUntracked(), func(f protocol.CheckoutDiffFile) bool { return f.Path == sel.Path }) {
			writeNote(*sel)
			return
		}
		if sf := selectedFile.GetUntracked(); sf != nil {
			writeNote(workspace.DiffNoteDraft{Path: sf.Path, Side: workspace.FirstNoteSide(*sf)})
		}
	}
	saveNote := func() {
		cx.Untrack(func() {
			d, _ := draft()
			n := d.Note
			if n.Body = strings.TrimSpace(n.Body); n.Body == "" {
				app.ReviewNotes.DropDraft()
				return
			}
			if d.Saving {
				return
			}
			if n.AnchorText == "" {
				id := n.ID
				n = workspace.NewReviewNote(visibleFiles.Get(), workspace.DiffNoteDraft{Path: n.File, Side: n.Side, Start: n.StartLine, End: n.EndLine}, n.Body)
				n.ID = id
			}
			app.ReviewNotes.SetDraft(n)
			app.ReviewNotes.SaveDraft()
		})
	}
	// The Review keys: j/k step through the files, n/p through the changes, whose first line c then writes a note on.
	runKey := func(id string) bool {
		switch id {
		case "review.file.next", "review.file.prev":
			step := 1
			if id == "review.file.prev" {
				step = -1
			}
			if nav.File == nil || !nav.File(step) {
				return false
			}
			// Lines picked on the file left behind are no longer where c writes.
			if sel := selectedLines.GetUntracked(); sel != nil && sel.Path != app.SelectedDiffPath.GetUntracked() {
				selectedLines.Set(nil)
			}
			return true
		case "review.hunk.next", "review.hunk.prev":
			step := 1
			if id == "review.hunk.prev" {
				step = -1
			}
			m, ok := nav.Hunk(step)
			if ok {
				app.SelectedDiffPath.Set(m.Path)
				selectedLines.Set(&workspace.DiffNoteDraft{Path: m.Path, Side: m.Side, Start: m.Line, End: m.Line})
			}
			return ok || nav.Far(step)
		case "review.comment":
			cx.Untrack(func() {
				if _, writing := draft(); !writing {
					addNoteHere()
				}
			})
			return true
		}
		return false
	}
	cx.Cleanup(app.DiffReview.BindKeys(runKey))
	bodyWidth := core.NewSignal(cx, core.Points(0))
	bodyHeight := core.NewSignal(cx, core.Points(0))
	columnBeside := func() bool { return bodyWidth.Get() >= reviewCommentColumnMinPane }
	comments := reviewCommentsRoom{app: app, beside: columnBeside, height: bodyHeight.Get}
	motion.Fold(cx, body, comments.lists)

	runGitOp := workspace.DiffGitOp(app)

	instrumentOpen, toggleInstrument := instrumentState(cx)
	return core.View{
		TestID: "pane-diff",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Diff toolbar
			equipment(cx, app, state.PaneDiff, instrumentOpen, toggleInstrument, core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(5, 10),
					Borders:        core.Edges{Bottom: 1},
					Gap:            5,
					Wrap:           core.Wrap,
					FlexShrink:     core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							diffScopeSelect(cx, app, refreshDiff),
							diffOrderSelect(cx, app),
							diffApplyOrderButton(cx, app, app.DiffFiles.Get, stackHooks),
							core.Show{When: func() bool { return len(visibleFiles.Get()) > 1 }, Then: func(cx *core.Scope) core.Node {
								return diffPathPicker(cx, visibleFiles.Get, func(path string) {
									selectedLines.Set(nil)
									revealFile.Set(path)
								})
							}},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 3, Wrap: core.Wrap, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							motion.IconButton{
								TestID: "diff-ignore-whitespace", Icon: lucide.Space,
								LabelFunc: func() string { return locales.DiffIgnoreWhitespace(cx) },
								Selected:  app.DiffIgnoreWhitespace.Get,
								OnPress:   func() { app.DiffIgnoreWhitespace.Update(func(v bool) bool { return !v }); refreshDiff() },
							},
							motion.IconButton{
								TestID: "diff-hide-tests", Icon: lucide.TestTube,
								LabelFunc: func() string { return locales.DiffHideTests(cx) },
								Selected:  app.DiffReview.HideTests.Get,
								OnPress:   func() { _ = app.DiffReview.HideTests.Set(!app.DiffReview.HideTests.Get()) },
							},
							motion.IconButton{
								TestID: "diff-toggle-unified",
								Icon: func() *core.SVG {
									if app.DiffUnified.Get() {
										return lucide.Rows2()
									}
									return lucide.Columns2()
								},
								LabelFunc: func() string {
									if app.DiffUnified.Get() {
										return locales.DiffSplit(cx)
									}
									return locales.DiffUnified(cx)
								},
								OnPress: func() { app.DiffUnified.Update(func(v bool) bool { return !v }) },
							},
							core.View{Style: core.Style{Width: core.Pt(1), Height: core.Pt(16), Margin: core.Symmetric(0, 3)}, StyleFunc: theme.Filled(colors.Line)},
							motion.IconButton{
								TestID: "diff-stage-all", Icon: lucide.SquarePlus,
								LabelFunc: func() string { return locales.DiffStageAll(cx) },
								OnPress: func() {
									cl := app.AskedClient()
									if cl == nil {
										return
									}
									runGitOp(func(ctx context.Context, cwd string) error { return cl.StageFiles(ctx, cwd, nil) }, locales.DiffStageAll(cx))
								},
							},
							motion.IconButton{
								TestID: "diff-unstage-all", Icon: lucide.SquareMinus,
								LabelFunc: func() string { return locales.DiffUnstageAll(cx) },
								OnPress: func() {
									cl := app.AskedClient()
									if cl == nil {
										return
									}
									runGitOp(func(ctx context.Context, cwd string) error { return cl.UnstageFiles(ctx, cwd, nil) }, locales.DiffUnstageAll(cx))
								},
							},
							motion.IconButton{
								TestID: "btn-diff-add-comment", Icon: lucide.MessageSquarePlus,
								LabelFunc: func() string { return locales.DiffReviewComment(cx) },
								Disabled:  func() bool { return !hasVisibleFiles() },
								OnPress:   addNoteHere,
							},
							reviewSessionMenu(cx, app),
							wrapLinesButton(cx, app, "diff-wrap-lines", nil),
							motion.IconButton{
								Icon:      lucide.RefreshCw,
								Size:      26,
								LabelFunc: func() string { return locales.ExplorerRefresh(cx) },
								OnPress:   refreshDiff,
							},
						},
					},
				},
			}),
			diffSharedWorktreeHint(cx, app),
			workspace.DiffKindsBar(cx, app.DiffFiles.Get),

			// Changed file tree + stacked diffs, with the comment column beside them, or under them in a narrow pane
			core.View{
				Ref:      body,
				Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				OnLayout: func(b core.Bounds) { bodyWidth.Set(b.Size.Width); bodyHeight.Set(b.Size.Height) },
				StyleFunc: func() core.Style {
					if columnBeside() {
						return core.Style{Direction: core.Row}
					}
					return core.Style{Direction: core.Column}
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return len(visibleFiles.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node { return diffEmptyState(cx, app) },
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
								Children: []core.Node{
									// Inline comment composer bar when user clicked "+" on a diff line
									motion.Reveal{
										When: func() bool { _, writing := draft(); return writing },
										Then: func(cx *core.Scope) core.Node {
											// Return breaks a line in the note; mod+enter saves it from inside the field.
											cx.OnKeyWith("mod+enter", core.KeyOptions{When: core.KeyAlways}, saveNote)
											focus := focusNote
											focusNote = false
											return core.View{
												Style: core.Style{
													Direction:  core.Row,
													AlignItems: core.AlignCenter,
													Gap:        8,
													Padding:    core.Symmetric(8, 12),
													Borders:    core.Edges{Bottom: 1},
													FlexShrink: core.NoShrink,
												},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
												},
												Children: []core.Node{
													theme.Textf(func() string {
														if d, ok := draft(); ok {
															return d.Note.File + " " + workspace.NoteLines(d.Note.StartLine, d.Note.EndLine)
														}
														return ""
													}, 12, ui.Medium, colors.Muted),
													core.View{
														Style: core.Style{FlexGrow: 1},
														Children: []core.Node{
															motion.Input{
																TestID: "diff-comment-input",
																Value:  func() string { d, _ := draft(); return d.Note.Body },
																OnChange: func(text string) {
																	cx.Untrack(func() {
																		if d, ok := draft(); ok {
																			d.Note.Body = text
																			app.ReviewNotes.SetDraft(d.Note)
																		}
																	})
																},
																PlaceholderFunc: func() string { return locales.DiffReviewComment(cx) },
																LabelFunc:       func() string { return locales.DiffReviewComment(cx) },
																Multiline:       true,
																AutoFocus:       focus,
																Style:           core.Style{MinHeight: core.Pt(44), MaxHeight: core.Pt(140)},
															},
														},
													},
													theme.Text(cx.KeyLabel("mod+enter"), 11, ui.Regular, colors.Faint),
													motion.Action{
														TestID:   "diff-comment-save",
														TextFunc: func() string { return locales.ActionSave(cx) },
														Variant:  ui.ButtonPrimary,
														Size:     ui.SizeSmall,
														Busy:     func() bool { d, _ := draft(); return d.Saving },
														OnPress:  saveNote,
													},
													motion.Action{
														TestID:   "diff-comment-cancel",
														TextFunc: func() string { return locales.ActionCancel(cx) },
														Variant:  ui.ButtonGhost,
														Size:     ui.SizeSmall,
														// A cancelled note is dropped, so the next one starts empty.
														OnPress: app.ReviewNotes.DropDraft,
													},
												},
											}
										},
									},

									workspace.DiffFilesView(cx, app, visibleFiles.Get, runGitOp, noteHooks, stackHooks),
								},
							}
						},
					},
					core.View{
						StyleFunc: func() core.Style {
							if !instrumentOpen() && len(app.ReviewNotes.Listed()) == 0 && app.ReviewNotes.PR() == nil && app.ReviewNotes.Filter.Get() == state.ReviewCommentsAll {
								return core.Style{Display: core.DisplayNone}
							}
							if columnBeside() {
								return core.Style{Width: core.Pt(reviewCommentColumnWidth), FlexShrink: core.NoShrink, MinHeight: core.Pt(0), Borders: core.Edges{Left: 1}, BorderColors: core.EdgeColors{Left: colors.Line()}}
							}
							under := core.Style{FlexShrink: core.NoShrink, Borders: core.Edges{Top: 1}, BorderColors: core.EdgeColors{Top: colors.Line()}}
							if comments.lists() {
								under.Height, under.MinHeight = core.Pct(reviewCommentsShare*100), core.Pt(reviewCommentsMinHeight)
							}
							return under
						},
						Children: []core.Node{reviewCommentColumn(cx, app, comments, revealFile.Set)},
					},
				},
			},

			// Neither git nor Kaji keeps what was never committed or stashed, so throwing it away asks first.
			motion.AlertDialog{
				TestID:    "diff-discard-confirm",
				Open:      func() bool { return discarding.Get().Path != "" },
				TitleFunc: func() string { return locales.DiffDiscardAsk(cx, path.Base(discarding.Get().Path)) },
				DescriptionFunc: func() string {
					warning := locales.ConfirmDeleteDesc(cx)
					if discarding.Get().Status == "untracked" {
						warning = locales.DiffDiscardNewFile(cx)
					}
					return discarding.Get().Path + "\n" + warning
				},
				OnOpenChange: func(open bool, _ base.Reason) {
					if !open {
						discarding.Set(protocol.CheckoutDiffFile{})
					}
				},
				Actions: []ui.AlertAction{
					{
						TextFunc: func() string { return locales.ActionCancel(cx) },
						Role:     core.AlertCancel,
						Variant:  ui.ButtonGhost,
						OnPress:  func() { discarding.Set(protocol.CheckoutDiffFile{}) },
					},
					{
						TestID:   "diff-discard-confirm-run",
						TextFunc: func() string { return locales.DiffDiscard(cx) },
						Role:     core.AlertDestructive,
						Variant:  ui.ButtonDanger,
						OnPress: func() {
							file := discarding.GetUntracked().Path
							discarding.Set(protocol.CheckoutDiffFile{})
							cl := app.AskedClient()
							if cl == nil || file == "" {
								return
							}
							at := app.CheckoutPath(file)
							runGitOp(func(ctx context.Context, cwd string) error { return cl.DiscardFiles(ctx, cwd, []string{at}) }, "")
						},
					},
				},
			},

			shortcuts.ScopedBindings(app, state.ScopeReview, func(id string) {
				if a, ok := state.ShortcutActionByID(id); ok && a.Run != nil {
					a.Run(app)
				}
			}),
		},
	}
}

// Searching changes only the jump target. The stack, its order and the scope of Git actions stay intact.
func diffPathPicker(cx *core.Scope, files func() []protocol.CheckoutDiffFile, reveal func(string)) core.Node {
	paths := core.NewMemoFunc(cx, func() []string {
		list := files()
		paths := make([]string, 0, len(list))
		for _, f := range list {
			paths = append(paths, f.Path)
		}
		// The stack keeps the staged and unstaged entries for a path together.
		return slices.Compact(paths)
	}, slices.Equal[[]string])
	// Select reads its options once per row. Build them only when the ordered paths change.
	options := core.NewMemoFunc(cx, func() []ui.Option[string] {
		out := make([]ui.Option[string], 0, len(paths.Get()))
		for _, path := range paths.Get() {
			out = append(out, ui.Option[string]{TestID: "diff-path-" + path, Value: path, Label: path})
		}
		return out
	}, nil)
	picker := &core.Ref{}
	return motion.Select[string]{
		TestID: "diff-path-picker", Ref: picker, Searchable: true,
		Style:           core.Style{Width: core.Pt(178), Height: core.Pt(28), FontSize: 12},
		PlaceholderFunc: func() string { return locales.ShellSearchFiles(cx) },
		LabelFunc:       func() string { return locales.DiffChangedFiles(cx) },
		OptionsFunc:     options.Get,
		OnChange: func(path string) {
			reveal(path)
			// The closed select handles letters for typeahead. Give c, j and k back to Review after the popup returns focus.
			cx.Post(picker.Blur)
		},
	}
}
