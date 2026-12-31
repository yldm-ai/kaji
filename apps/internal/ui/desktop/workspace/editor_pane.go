package workspace

import (
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
)

// editorPane renders NSGo's native syntax-highlighted multi-tab code editor for workspace files.
func editorPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	isDirty := core.NewMemo(cx, func() bool {
		return app.OpenFilePath.Get() != "" && app.OpenFileContent.Get() != app.OpenFileOriginal.Get()
	}).Get
	anyDirty := core.NewMemo(cx, func() bool {
		tabs := app.OpenFiles.Get()
		for i := range tabs {
			if tabs[i].Dirty() {
				return true
			}
		}
		return false
	}).Get
	isOpenFile := core.NewSelector(cx, app.OpenFilePath.Get)

	outline := workspace.NewDocumentOutline(cx, app)
	find := newEditorFind(cx, app)
	tabRoom := core.NewSignal(cx, core.Points(0))
	canFind := func() bool {
		return find.Available() || workspace.DocumentOpen(app) || workspace.MarkdownFindAvailable(app)
	}
	instrumentOpen, toggleInstrument := instrumentState(cx)
	return core.View{
		TestID: "pane-editor",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Multi-tab strip + Save/Revert actions
			equipment(cx, app, state.PaneEditor, instrumentOpen, toggleInstrument, core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(5, 10),
					Borders:        core.Edges{Bottom: 1},
					Gap:            8,
					FlexShrink:     core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.Scroll{
						Horizontal: true,
						OnLayout:   func(b core.Bounds) { tabRoom.Set(b.Size.Width) },
						Style:      core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
								Children: []core.Node{
									core.Show{
										When: func() bool { return len(app.OpenFiles.Get()) > 0 },
										Then: func(cx *core.Scope) core.Node {
											return core.EachFunc(app.OpenFiles.Get, func(t state.OpenFileTab) string { return t.Path }, state.EqualOpenFileTab,
												func(cx *core.Scope, item func() state.OpenFileTab, _ func() int) core.Node {
													tabPath := core.Untracked(cx, item).Path
													active := func() bool { return isOpenFile(tabPath) }
													closeTab := func() { app.Shell.RequestCloseFiles([]string{item().Path}) }
													chip := core.View{
														Ref:        shownTab(cx, tabRoom.Get, active),
														OnAuxClick: middleCloses(closeTab),
														Style: core.Style{
															Direction:    core.Row,
															AlignItems:   core.AlignCenter,
															Gap:          4,
															Padding:      core.Symmetric(3, 8),
															CornerRadius: 6,
															BorderWidth:  1,
														},
														StyleFunc: func() core.Style {
															if active() {
																return core.Style{Background: colors.Raised(), BorderColor: colors.Border()}
															}
															return core.Style{BorderColor: colors.Line()}
														},
														Children: []core.Node{
															motion.Button{
																TestID:  "editor-tab-" + filepath.Base(item().Path),
																Label:   item().Path,
																OnPress: func(core.PressEvent) { app.SwitchOpenFile(item().Path) },
																Desktop: app.DragOut(func() string { return item().Path }),
																Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5},
																Children: []core.Node{
																	theme.Icon(lucide.FileCode, 12.5, colors.Muted),
																	core.Text{
																		ContentFunc: func() string {
																			t := item()
																			name := filepath.Base(t.Path)
																			if t.Dirty() {
																				return name + " •"
																			}
																			return name
																		},
																		MaxLines: 1,
																		Style:    core.Style{FontSize: 12, FontFamily: ui.Mono},
																		StyleFunc: func() core.Style {
																			if active() {
																				return core.Style{Color: colors.Text()}
																			}
																			return core.Style{Color: colors.Muted()}
																		},
																	},
																},
															},
															motion.IconButton{
																TestID:    "editor-tab-close-" + filepath.Base(item().Path),
																Icon:      lucide.X,
																Size:      16,
																LabelFunc: func() string { return locales.ShellCloseTab(cx) },
																OnPress:   closeTab,
															},
														},
													}
													return tabContextMenu(cx, chip, "editor-tab-menu-"+filepath.Base(item().Path),
														nil, closeTab,
														func(side string) { app.Shell.RequestCloseFiles(app.Shell.FileTabsBeside(item().Path, side)) },
														motion.MenuItem{
															TextFunc: func() string { return locales.ShellCopyFilePath(cx) },
															Icon:     lucide.Copy,
															OnSelect: func() {
																if ws := app.SelectedWorkspace(); ws != nil {
																	cx.SetClipboard(state.FullPath(*ws, item().Path))
																}
															},
														})
												})
										},
										Else: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
												Children: []core.Node{
													theme.Icon(lucide.FileCode, 14, colors.Muted),
													theme.Textf(func() string { return locales.PaneEditor(cx) }, 12.5, ui.Medium, colors.Muted),
												},
											}
										},
									},
								},
							},
						},
					},
					core.Show{
						When: func() bool { return app.OpenFilePath.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
								Children: []core.Node{
									editorViewerToggle(cx, app),
									outline.Toggle(cx),
									motion.IconButton{
										TestID:    "editor-reveal-in-files",
										Icon:      lucide.LocateFixed,
										Size:      26,
										LabelFunc: func() string { return locales.EditorRevealInFiles(cx) },
										OnPress:   func() { app.RevealInExplorer(app.OpenFilePath.GetUntracked()) },
									},
									core.Show{When: func() bool { return state.WebPageFile(app.OpenFilePath.Get()) && cx.Env().HasWebView() }, Then: func(cx *core.Scope) core.Node {
										return motion.IconButton{TestID: "editor-open-browser", Icon: lucide.Globe, Size: 26, LabelFunc: func() string { return locales.BrowserOpenFile(cx) }, OnPress: func() { app.OpenFileInBrowser(app.OpenFilePath.GetUntracked()) }}
									}},
									wrapLinesButton(cx, app, "editor-wrap-lines", func() bool { return !find.Available() }),
									motion.IconButton{
										TestID:    "editor-find-toggle",
										Icon:      lucide.Search,
										Size:      26,
										Selected:  func() bool { return app.PaneFindOpen.Get() && canFind() },
										Disabled:  func() bool { return !canFind() },
										LabelFunc: func() string { return shortcuts.Label(cx, "pane.find") },
										Tooltip:   shortcuts.Tooltip(cx, app, "pane.find"),
										OnPress:   func() { app.PaneFindOpen.Update(func(v bool) bool { return !v }) },
									},
									motion.Action{
										TestID:   "editor-revert",
										TextFunc: func() string { return locales.EditorRevert(cx) },
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										Disabled: func() bool { return !isDirty() },
										OnPress:  func() { app.UpdateOpenFileContent(app.OpenFileOriginal.GetUntracked()) },
									},
									motion.Action{
										TestID:   "editor-save",
										TextFunc: func() string { return locales.EditorSave(cx) },
										Icon:     lucide.Save,
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										Disabled: func() bool { return !anyDirty() },
										OnPress: func() {
											if len(app.OpenFiles.GetUntracked()) > 1 {
												app.SaveAllOpenFiles()
											} else {
												app.SaveOpenFile()
											}
										},
									},
								},
							}
						},
					},
				},
			}),
			editorConflictBanner(cx, app),
			editorOfflineBanner(cx, app),

			// In-pane Find & Replace bar (Cmd+F)
			motion.Reveal{
				When: func() bool { return app.PaneFindOpen.Get() && find.Available() },
				Then: find.Bar,
			},

			// Editor surface
			core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return app.OpenFilePath.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return workspace.EditorSurface(cx, app, outline, true, find)
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8},
								Children: []core.Node{
									motion.Button{TestID: "editor-book", LabelFunc: func() string { return locales.PaneFiles(cx) }, OnPress: func(core.PressEvent) { app.ExplorerTab.Set("files"); app.ExplorerOpen.Set(true) }, Children: []core.Node{motion.Dial(cx, "pane-editor")}},
									theme.Textf(func() string { return locales.EditorNoFile(cx) }, 14, ui.Regular, colors.Text),
									motion.Action{TestID: "editor-open-files", Icon: lucide.FolderOpen, TextFunc: func() string { return locales.PaneFiles(cx) }, OnPress: func() { app.ExplorerTab.Set("files"); app.ExplorerOpen.Set(true) }},
								},
							}
						},
					},
				},
			},
		},
	}
}

// wrapLinesButton is the one switch that wraps long lines in the editor and the diffs.
func wrapLinesButton(cx *core.Scope, app *state.AppState, id string, disabled func() bool) core.Node {
	return motion.IconButton{
		TestID:    id,
		Icon:      lucide.TextWrap,
		Size:      26,
		Selected:  app.DiffReview.WrapLines.Get,
		Disabled:  disabled,
		LabelFunc: func() string { return locales.WrapLongLines(cx) },
		OnPress:   func() { _ = app.DiffReview.WrapLines.Set(!app.DiffReview.WrapLines.GetUntracked()) },
	}
}

// countCaseInsensitiveMatches counts non-overlapping case-insensitive literal occurrences of q in text, matching len(findPattern(q).FindAllStringIndex(text, -1)) without compiling regexes or allocating match slices for ASCII queries.
func countCaseInsensitiveMatches(text, q string) int {
	if q == "" || len(text) < len(q) {
		return 0
	}
	if !workspace.IsASCIIString(q) {
		return len(workspace.FindPattern(q).FindAllStringIndex(text, -1))
	}
	// Note: ASCII 'k'/'K' and 's'/'S' can fold to Unicode Kelvin sign (U+212A) or long s (U+017F) in Go's (?i) regexp when text contains non-ASCII bytes; fall back only if text has non-ASCII bytes and q contains k/s.
	var hasKOrS bool
	for i := 0; i < len(q); i++ {
		c := workspace.AsciiLowerByte(q[i])
		if c == 'k' || c == 's' {
			hasKOrS = true
			break
		}
	}
	if hasKOrS && !workspace.IsASCIIString(text) {
		return len(workspace.FindPattern(q).FindAllStringIndex(text, -1))
	}
	var lowerBuf [64]byte
	var ql []byte
	if len(q) <= len(lowerBuf) {
		ql = lowerBuf[:len(q)]
	} else {
		ql = make([]byte, len(q))
	}
	for i := 0; i < len(q); i++ {
		ql[i] = workspace.AsciiLowerByte(q[i])
	}
	firstLo := ql[0]
	firstHi := firstLo
	if firstLo >= 'a' && firstLo <= 'z' {
		firstHi = firstLo - ('a' - 'A')
	}
	n := len(ql)
	lastLo := ql[n-1]
	count := 0
	for i := 0; i <= len(text)-n; {
		// Jump to the next candidate matching first byte (upper or lower) in O(N) total time:
		// search firstLo first, then search firstHi only within the prefix before iLo so an absent case never causes O(N^2) rescanning.
		rem := text[i : len(text)-n+1]
		var idx int
		if firstLo == firstHi {
			idx = strings.IndexByte(rem, firstLo)
		} else {
			iLo := strings.IndexByte(rem, firstLo)
			switch {
			case iLo == 0:
				idx = 0
			case iLo > 0:
				if iHi := strings.IndexByte(rem[:iLo], firstHi); iHi >= 0 {
					idx = iHi
				} else {
					idx = iLo
				}
			default:
				idx = strings.IndexByte(rem, firstHi)
			}
		}
		if idx < 0 {
			break
		}
		i += idx
		if n == 1 {
			count++
			i++
			continue
		}
		if workspace.AsciiLowerByte(text[i+n-1]) != lastLo {
			i++
			continue
		}
		matched := true
		for j := 1; j < n-1; j++ {
			if workspace.AsciiLowerByte(text[i+j]) != ql[j] {
				matched = false
				break
			}
		}
		if matched {
			count++
			i += n
		} else {
			i++
		}
	}
	return count
}
