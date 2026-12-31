package workspace

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/modelview"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/pictures"
	"github.com/yldm-ai/kaji/apps/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Viewer surfaces of the editor pane (Paseo file panels: builtin:markdown, builtin:html, builtin:image and builtin:source), and the viewers of tables, 3D models, Office documents and media (state.MediaKind).
const (
	viewSource   = "source"
	viewMarkdown = "markdown"
	viewHTML     = "html"
	viewImage    = "image"
	viewTable    = "table"
	viewModel    = "model"
	viewBinary   = "binary"
	viewLarge    = "large"    // a text over the size for editing, until the user asks to see it
	viewWhole    = "whole"    // such a text, to read
	viewOffice   = "office"   // the editor of an Office document
	viewDocument = "document" // its pages
	viewMedia    = "media"
)

// RasterImage reports image tabs that have no text source to edit.
func RasterImage(t state.OpenFileTab) bool {
	return t.Kind == protocol.FileKindImage && !strings.EqualFold(filepath.Ext(t.Path), ".svg")
}

// activeView picks the surface for the active tab.
func activeView(app *state.AppState) string {
	t, ok := app.ActiveOpenFileTab()
	if !ok {
		return viewSource
	}
	if (runtime.GOOS == "darwin" || runtime.GOOS == "windows" || runtime.GOOS == "linux") && strings.EqualFold(filepath.Ext(t.Path), ".glb") {
		return viewModel
	}
	if RasterImage(t) {
		return viewImage
	}
	if t.Office() {
		if documentViews && app.FileViewer(t.Path, t.Kind) == state.FileViewerPreview {
			return viewDocument
		}
		return viewOffice
	}
	if state.MediaKind(t.Path) != "" {
		return viewMedia
	}
	if t.Whole {
		return viewWhole
	}
	if t.LargeText() {
		return viewLarge
	}
	if t.Binary {
		return viewBinary
	}
	pk := state.PreviewKind(t.Path, t.Kind)
	if pk != "" && app.FileViewer(t.Path, t.Kind) == state.FileViewerPreview {
		return pk
	}
	return viewSource
}

// MarkdownFindAvailable is true only in the standalone editor's rendered Markdown view.
func MarkdownFindAvailable(app *state.AppState) bool {
	return app.Workbench() && activeView(app) == viewMarkdown
}

// DocumentOpen reports whether the pages of a PDF or an Office document show, which have a search of their own (tracked).
func DocumentOpen(app *state.AppState) bool {
	if !documentViews {
		return false
	}
	view := activeView(app)
	return view == viewDocument || view == viewMedia && state.MediaKind(app.OpenFilePath.Get()) == state.MediaDocument
}

// TwoViewers reports whether t can be shown rendered and as its source, or for an Office document as pages and in its editor.
func TwoViewers(t state.OpenFileTab) bool {
	if t.Office() {
		return documentViews
	}
	return !t.Binary && !RasterImage(t) && state.PreviewKind(t.Path, t.Kind) != ""
}

// OfflineCopyTime names when an offline copy was fetched: a clock time today, else its date and time.
func OfflineCopyTime(cx *core.Scope, at, now time.Time) string {
	at = at.In(now.Location())
	clock := at.Format("15:04")
	y, m, d := at.Date()
	if ny, nm, nd := now.Date(); y == ny && m == nm && d == nd {
		return clock
	}
	return locales.InboxWakeDate(cx, fmt.Sprint(int(m)), fmt.Sprint(d), clock)
}

// Remount only when the file or its source changes, not on unrelated workspace updates.
func editorModel(cx *core.Scope, app *state.AppState) core.Node {
	type source struct {
		client              *client.Client
		cwd, path, revision string
		size                int64
	}
	file := core.NewMemo(cx, func() source {
		tab, ok := app.ActiveOpenFileTab()
		ws := app.SelectedWorkspace()
		if !ok || ws == nil {
			return source{}
		}
		return source{app.Client(), ws.Cwd, tab.Path, tab.Revision, tab.Size}
	})
	return core.Dynamic(func(sc *core.Scope) core.Node {
		src := file.Get()
		if src.size > protocol.MaxFileDownloadBytes {
			return modelview.Status(sc, locales.ModelWorkspaceLimit(sc))
		}
		return modelview.View(sc, func(ctx context.Context) ([]byte, error) {
			if src.client == nil {
				return nil, errors.New("workspace unavailable")
			}
			return src.client.DownloadFile(ctx, src.cwd, src.path)
		})
	})
}

// largeText stands in for a text that is too large to edit and offers to show it.
func largeText(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	// loading holds the files on their way: the view stays while another large file is opened.
	loading := core.NewSignalFunc(cx, map[string]bool{}, nil)
	file := func() string { return app.CheckoutID() + "/" + app.OpenFilePath.Get() }
	size := func() int64 {
		t, _ := app.ActiveOpenFileTab()
		return t.Size
	}
	shows := func() bool { return size() <= protocol.MaxFileDownloadBytes }
	return core.View{
		TestID: "editor-large-notice",
		Style:  core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8, Padding: core.All(24)},
		Children: []core.Node{
			theme.Icon(lucide.FileText, 24, colors.Muted),
			theme.Textf(func() string {
				if shows() {
					return locales.EditorLargeFile(cx)
				}
				return locales.EditorFileTooLarge(cx)
			}, 13, ui.Regular, colors.Muted),
			theme.Textf(func() string { return protocol.FormatBytes(uint64(size())) }, 12, ui.Regular, colors.Muted),
			core.Show{When: shows, Then: func(cx *core.Scope) core.Node {
				return motion.Action{
					TestID:   "editor-large-show",
					TextFunc: func() string { return locales.EditorShowAnyway(cx) },
					Variant:  ui.ButtonOutline,
					Size:     ui.SizeSmall,
					Busy:     func() bool { return loading.Get()[file()] },
					OnPress: func() {
						id := core.Untracked(cx, file)
						set := func(on bool) {
							next := maps.Clone(loading.GetUntracked())
							next[id] = on
							loading.Set(next)
						}
						set(true)
						app.ShowLargeText(app.OpenFilePath.GetUntracked(), func() { set(false) })
					},
				}
			}},
		},
	}
}

// EditorSurface renders the active tab with its viewer. With edits, a source and a document can be changed, and text selected in a source or a Markdown document can go to the composer; the phone's app only reads files. outline is that of a Markdown document, which stands beside it unless the page is a phone's. With find, the source shows its matches.
func EditorSurface(cx *core.Scope, app *state.AppState, outline *DocumentOutline, edits bool, find *EditorFind) core.Node {
	colors := ui.ColorsOf(cx)
	fill := core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}
	view := core.NewMemo(cx, func() string { return activeView(app) })
	notice := func(cx *core.Scope, testID string, icon func() *core.SVG, text func() string) core.Node {
		return core.View{
			TestID: testID,
			Style:  core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8, Padding: core.All(24)},
			Children: []core.Node{
				theme.Icon(icon, 24, colors.Muted),
				theme.Textf(text, 13, ui.Regular, colors.Muted),
			},
		}
	}
	activeContent := func() string {
		t, _ := app.ActiveOpenFileTab()
		return t.Content
	}
	activePath := func() string {
		t, _ := app.ActiveOpenFileTab()
		return t.Path
	}
	file := core.NewMemo(cx, app.EditorFile)
	documentLink := func(url string) chatview.Link {
		return chatview.ClassifyDocumentLink(url, activePath(), reviewdata.WorkspaceRoot(app))
	}
	return core.Dynamic(func(cx *core.Scope) core.Node {
		switch view.Get() {
		case viewModel:
			return editorModel(cx, app)
		case viewOffice:
			return editorOffice(cx, app, false, edits)
		case viewDocument:
			return editorOffice(cx, app, true, edits)
		case viewTable:
			return editorTable(cx, app)
		case viewMedia:
			return editorMedia(cx, app, !edits)
		case viewMarkdown:
			var search *textview.Search
			var findBar core.Node = core.Group{}
			if app.Workbench() {
				search, findBar = markdownFind(cx, app)
			}
			var selected func(core.TextSelection)
			var quote, bar core.Node = core.Group{}, nil
			drawBar := QuoteBar.Use(cx)
			if edits || drawBar != nil {
				selection := core.NewSignalFunc(cx, core.TextSelection{}, nil)
				selected = selection.Set
				cx.Effect(func() {
					app.OpenFilePath.Get()
					selection.Set(core.TextSelection{})
				})
				if edits {
					// Another document starts without the text kept from the one before.
					quote = core.Dynamic(func(cx *core.Scope) core.Node {
						app.OpenFilePath.Get()
						return quoteSelectionButton(cx, app, selection, func(text string) { app.QuoteOpenFile(text, 0) }, nil)
					})
				} else {
					text := func() string { s := selection.Get(); return cmp.Or(s.Markdown, s.Text) }
					bar = drawBar(func() bool { return strings.TrimSpace(text()) != "" }, func() {
						app.QuoteOpenFile(core.Untracked(cx, text), 0)
						selection.Set(core.TextSelection{})
					})
				}
			}
			over := func(document core.Node) core.Node {
				if bar == nil {
					return document
				}
				return core.View{Style: fill, Children: []core.Node{document, bar}}
			}
			// Another document starts at its first section.
			cx.Effect(func() {
				app.OpenFilePath.Get()
				outline.Current.Set("")
			})
			document := core.Scroll{
				TestID:   "editor-markdown-preview",
				Ref:      outline.scroll,
				Style:    fill,
				OnScroll: outline.follow,
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.Symmetric(16, 24), MaxWidth: core.Pt(860)},
						Children: []core.Node{core.View{Style: core.Style{Position: core.Relative}, Children: []core.Node{
							reading.Document(cx, app, ui.TextView{
								TestID:          "editor-markdown-text",
								Search:          search,
								MarkdownFunc:    activeContent,
								Selectable:      true,
								OnTextSelection: selected,
								Headings:        outline.Headings,
								OnLinkPress: func(e textview.LinkPressEvent) {
									if anchor, ok := strings.CutPrefix(e.URL, "#"); ok {
										outline.Open(anchor)
										return
									}
									reviewdata.OpenLink(app, documentLink(e.URL))
								},
								LinkMenu: referenceLinkMenu(cx, app, documentLink),
								RenderImage: func(cx *core.Scope, img textview.Image) core.Node {
									return documentImage(cx, app, core.Untracked(cx, activePath), img)
								},
								OnImagePress: func(img textview.Image) {
									openDocumentImage(app, core.Untracked(cx, activePath), core.Untracked(cx, activeContent), img)
								},
							}),
							quote,
						}}},
					},
				},
			}
			var content core.Node = document
			if !outline.Separate {
				content = outline.beside(cx, document)
			}
			return core.Group{findBar, over(content)}
		case viewHTML:
			return core.Show{
				When: func() bool { return cx.Env().HasWebView() },
				Then: func(cx *core.Scope) core.Node {
					// Scripts are off and the session is incognito, as Paseo sandboxes HTML previews with a restrictive CSP.
					return core.WebView{
						TestID:       "editor-html-preview",
						NoJavaScript: true,
						Incognito:    true,
						SourceFunc:   func() core.WebSource { return core.WebSource{HTML: activeContent()} },
						Style:        core.Style{Background: PageCanvas, FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return notice(cx, "editor-html-preview", lucide.Globe, func() string { return locales.EditorWebPreviewUnavailable(cx) })
				},
			}
		case viewImage:
			return core.View{
				TestID: "editor-image-preview",
				Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset()}
				},
				Children: []core.Node{pictures.File(cx, app)},
			}
		case viewBinary:
			return notice(cx, "editor-binary-notice", lucide.FileX, func() string { return locales.EditorBinaryFile(cx) })
		case viewLarge:
			return largeText(cx, app)
		default:
			// Each file has an editor of its own: undo in one would take back what was typed in another.
			return sourceEditor(cx, app, file.Get(), fill, edits, view.Get() == viewWhole, find)
		}
	})
}
