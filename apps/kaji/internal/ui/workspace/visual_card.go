package workspace

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// visual is an HTML page a session published with render_visual, which the daemon stored in the workspace. The desktop's card and the phone's share it.
type visual struct {
	cx   *core.Scope
	app  *state.AppState
	item protocol.TimelineItem
	// session is the conversation the visual stands in.
	session string
	Height  core.Points
	// page is "" until it is read, and failed is on when its file is gone, as in an archived worktree.
	Page   *core.Signal[string]
	failed *core.Signal[bool]
	// link is what a press in the page asks to open.
	Link *core.Signal[string]
}

// NewVisual reads the page through file.read, so every client can show it.
func NewVisual(cx *core.Scope, app *state.AppState, row protocol.TimelineRow) visual {
	item := row.Item
	v := visual{cx: cx, app: app, item: item, session: row.SessionID, Height: core.Points(protocol.ClampVisualHeight(item.VisualHeight)), Page: core.NewSignal(cx, ""), failed: core.NewSignal(cx, false), Link: core.NewSignal(cx, "")}
	cwd := core.Untracked(cx, func() string { return reviewdata.SessionRoot(app, row.SessionID) })
	if cwd == "" || item.VisualID == "" {
		v.failed.Set(true)
		return v
	}
	reviewdata.FromHost(cx, app, 15*time.Second, func(ctx context.Context, cl *client.Client) (string, error) {
		res, err := cl.ReadFile(ctx, cwd, protocol.VisualPath(item.VisualID))
		if err == nil && (res.Binary || res.Content == "") {
			err = errors.New("the visual has no page")
		}
		return res.Content, err
	}, func(page string, err error) {
		v.failed.Set(err != nil)
		if err == nil {
			v.Page.Set(page)
		}
	})
	return v
}

func (v visual) ready() bool    { return v.Page.Get() != "" }
func (v visual) notReady() bool { return !v.ready() }

// shows reports whether the page can be on screen: it is read, and the platform has a web view.
func (v visual) Shows() bool { return v.ready() && v.cx.Env().HasWebView() }

// away says why the page never shows, "" while it loads.
func (v visual) Away() string {
	switch {
	case v.failed.Get():
		return locales.VisualUnavailable(v.cx)
	case v.ready():
		return locales.EditorWebPreviewUnavailable(v.cx)
	}
	return ""
}

// Posted takes what the page posts: a link to open, or words for the message box, for which it returns true. A page's own scripts can post too, so nothing happens without the user: every link waits for a confirmation, one at a time, and the words wait to be sent.
func (v visual) Posted(data string) bool {
	var msg visualMessage
	if jsonv2.Unmarshal([]byte(data), &msg, jsonv1.DefaultOptionsV1()) != nil {
		return false
	}
	if msg.Prompt != "" {
		return v.app.SuggestPrompt(v.session, msg.Prompt)
	}
	if v.Link.GetUntracked() != "" {
		return false
	}
	if u, err := url.Parse(msg.URL); err == nil && (u.Scheme == "https" || u.Scheme == "http" || u.Scheme == "mailto") {
		v.Link.Set(msg.URL)
	}
	return false
}

func (v visual) FollowLink() {
	u := v.Link.GetUntracked()
	v.Link.Set("")
	v.app.OpenWebLink(u)
}

// standalone is the page with the colours of Kaji's theme in it.
func (v visual) standalone() string {
	th := core.Untracked(v.cx, v.cx.Theme)
	return standaloneVisual(v.Page.GetUntracked(), th.Light, th.Dark)
}

func (v visual) Copy() {
	v.cx.SetClipboard(v.standalone())
	v.app.NotifyInfo(locales.VisualCopied(v.cx))
}

func (v visual) Save() {
	v.cx.SaveFile(core.SaveOptions{Name: visualFileName(v.item.Title), MIME: "text/html", Data: []byte(v.standalone())}, func(_ bool, _ string, err error) {
		if err != nil {
			v.app.NotifyError(err.Error())
		}
	})
}

// opensInBrowser reports whether this device hands a page of its own to a browser (tracked).
func (v visual) opensInBrowser() bool {
	return v.cx.Env().Desktop() && v.cx.Env().OS() != core.OSWeb
}

// openInBrowser shows the page in the program of this computer for web pages, held to the limits of the card.
func (v visual) openInBrowser() {
	th := core.Untracked(v.cx, v.cx.Theme)
	doc := browserVisual(v.item.Title, v.Page.GetUntracked(), th.Light, th.Dark)
	failed := func(err error) { v.app.NotifyError(err.Error()) }
	dir := filepath.Join(v.cx.CacheDir(), "visuals")
	// Under the app: the card may be scrolled away before the file is there.
	cx := v.app.Scope
	go func() {
		path, err := writeBrowserVisual(dir, v.item.Title, doc)
		cx.Post(func() {
			if err != nil {
				failed(err)
				return
			}
			cx.OpenFile(core.SharedFile{Path: path, MIME: "text/html"}, func(opened bool, err error) {
				switch {
				case err != nil:
					failed(err)
				case !opened:
					v.app.NotifyError(locales.VisualNoBrowser(cx))
				}
			})
		})
	}()
}

// visualTimelineCard shows a visual (t3code html-renders) in a sandboxed web view with expand, copy and save actions, and a placeholder when its file is gone.
func visualTimelineCard(cx *core.Scope, app *state.AppState, itemFn func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	row := itemFn()
	item := row.Item
	v := NewVisual(cx, app, row)
	expanded, sharing := core.NewSignal(cx, false), core.NewSignal(cx, false)
	posted := func(data string) {
		if v.Posted(data) {
			expanded.Set(false)
		}
	}
	height, title := v.Height, item.Title

	card := core.View{
		TestID:    "timeline-visual-" + item.VisualID,
		Style:     core.Style{CornerRadius: 8, BorderWidth: 1, Overflow: core.Hidden},
		StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Line(), Background: colors.Surface()} },
		Children: []core.Node{
			core.View{
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Edges{Left: 10, Right: 4, Top: 4, Bottom: 4}, Borders: core.Edges{Bottom: 1}},
				StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
				Children: []core.Node{
					theme.Icon(lucide.ChartColumn, 13, colors.Muted),
					core.Text{
						Content:   title,
						Style:     core.Style{FontSize: 12.5, FontWeight: ui.Medium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
						StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
					},
					motion.IconButton{
						TestID:    "visual-copy-" + item.VisualID,
						Icon:      lucide.Copy,
						Size:      26,
						LabelFunc: func() string { return locales.VisualCopyHtml(cx) },
						Disabled:  v.notReady,
						OnPress:   v.Copy,
					},
					motion.IconButton{
						TestID:    "visual-save-" + item.VisualID,
						Icon:      lucide.Download,
						Size:      26,
						LabelFunc: func() string { return locales.VisualSaveAs(cx) },
						Disabled:  v.notReady,
						OnPress:   v.Save,
					},
					core.Show{When: v.opensInBrowser, Then: func(cx *core.Scope) core.Node {
						return motion.IconButton{
							TestID:    "visual-browser-" + item.VisualID,
							Icon:      lucide.ExternalLink,
							Size:      26,
							LabelFunc: func() string { return locales.LinkOpenInSystem(cx) },
							Disabled:  v.notReady,
							OnPress:   v.openInBrowser,
						}
					}},
					core.Show{When: v.CanShare, Then: func(cx *core.Scope) core.Node {
						return motion.IconButton{TestID: "visual-share-" + item.VisualID, Icon: lucide.Share2, Size: 26, LabelFunc: func() string { return locales.VisualShare(cx) }, OnPress: func() { sharing.Set(true) }}
					}},
					motion.IconButton{
						TestID:    "visual-expand-" + item.VisualID,
						Icon:      lucide.Maximize2,
						Size:      26,
						LabelFunc: func() string { return locales.VisualExpand(cx) },
						Disabled:  v.notReady,
						OnPress:   func() { expanded.Set(true) },
					},
				},
			},
			core.Show{
				When: v.Shows,
				Then: func(cx *core.Scope) core.Node {
					return VisualWebView(cx, "visual-webview-"+item.VisualID, v.Page.Get, func() core.Style {
						return core.Style{Height: core.Pt(height), Width: core.Pct(100)}
					}, posted)
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 6, Padding: core.All(12)},
						StyleFunc: func() core.Style {
							if v.Away() != "" {
								return core.Style{Background: colors.Inset()}
							}
							// Hold the visual's height while it loads so the chat does not jump.
							return core.Style{Background: colors.Inset(), Height: core.Pt(height)}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool { return v.Away() != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "visual-unavailable-" + item.VisualID,
										Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											theme.Icon(lucide.ImageOff, 13, colors.Muted),
											core.Text{
												ContentFunc: v.Away,
												Style:       core.Style{FontSize: 12},
												StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
											},
										},
									}
								},
							},
						},
					}
				},
			},
		},
	}

	return core.Group{
		card,
		motion.Dialog{
			TestID:       "visual-expanded-" + item.VisualID,
			Open:         expanded.Get,
			Title:        title,
			OnOpenChange: func(open bool, _ base.Reason) { expanded.Set(open) },
			// The dialog takes most of the window; it keeps its inset from the edges.
			StyleFunc: func() core.Style {
				if win := cx.Env().Window(); win.Width > 0 {
					return core.Style{Width: core.Pt(min(win.Width-120, 1200))}
				}
				return core.Style{Width: core.Pt(960)}
			},
			Children: []core.Node{
				core.Show{
					When: v.Shows,
					Then: func(cx *core.Scope) core.Node {
						return VisualWebView(cx, "visual-expanded-webview-"+item.VisualID, v.Page.Get, func() core.Style {
							h := core.Points(640)
							if win := cx.Env().Window(); win.Height > 0 {
								h = max(win.Height-220, 200)
							}
							return core.Style{Width: core.Pct(100), Height: core.Pt(h), CornerRadius: 6}
						}, posted)
					},
				},
			},
			Footer: []core.Node{
				motion.Action{
					TextFunc: func() string { return locales.ActionClose(cx) },
					Variant:  ui.ButtonGhost,
					Size:     ui.SizeSmall,
					OnPress:  func() { expanded.Set(false) },
				},
			},
		},
		core.Show{When: sharing.Get, Then: func(cx *core.Scope) core.Node {
			return VisualShareDialog(cx, v.ShareForm(cx), func() { sharing.Set(false) })
		}},
		motion.AlertDialog{
			TestID:          "visual-link-dialog-" + item.VisualID,
			Open:            func() bool { return v.Link.Get() != "" },
			TitleFunc:       func() string { return locales.VisualOpenLinkTitle(cx) },
			DescriptionFunc: v.Link.Get,
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					v.Link.Set("")
				}
			},
			Actions: []ui.AlertAction{
				{
					TextFunc: func() string { return locales.ActionCancel(cx) },
					Role:     core.AlertCancel,
					Variant:  ui.ButtonGhost,
					OnPress:  func() { v.Link.Set("") },
				},
				{
					TextFunc: func() string { return locales.VisualOpenLink(cx) },
					Variant:  ui.ButtonPrimary,
					TestID:   "visual-link-open-" + item.VisualID,
					OnPress:  v.FollowLink,
				},
			},
		},
	}
}

// visualAccess holds a visual's page to its own document: it may not navigate anywhere at the top level or open windows, so links leave only through the link message and the user's confirmation. What the page loads is limited by the CSP the daemon put in it, which allows by kind of resource where core.WebView.Subresources allows by host alone (protocol.VisualCSP).
type visualAccess struct{}

func (visualAccess) Allows(core.AccessRequest) bool { return true }
func (visualAccess) WebHosts() []string             { return nil }
func (visualAccess) WebSchemes() []string           { return nil }

// visualMessage is what the script posts for a pressed link, or for words the page has for the message box.
type visualMessage struct {
	URL    string `json:"kajiVisualLink"`
	Prompt string `json:"kajiVisualPrompt"`
}

// VisualWebView shows a visual's page in an incognito web view held to visualAccess, with the theme and link script running before the page's own.
func VisualWebView(cx *core.Scope, testID string, page func() string, style func() core.Style, onMessage func(string)) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		cx.ProvideAccess(visualAccess{})
		return core.WebView{
			TestID:                              testID,
			Incognito:                           true,
			SourceFunc:                          func() core.WebSource { return core.WebSource{HTML: page()} },
			InjectedJavaScriptBeforeContentFunc: visualPageScript(cx),
			OnMessage:                           onMessage,
			StyleFunc:                           style,
		}
	})
}

// visualScript sets the root's data-theme, a viewport as wide as the view and a stylesheet of theme variables before the page's own markup, so the page's styles and its own viewport follow them and win over the defaults. Without a viewport a phone lays the page out for a desktop's width and shows it too small to read. The script also posts link presses to the app as visualMessage, as the page may not navigate or open windows itself, and gives the page kaji.prompt, which puts words into the message box when the user pressed something.
const visualScript = `(function(){var theme=%s,css=%s;
function apply(root){root.setAttribute('data-theme',theme);var s=document.createElement('style');s.textContent=css;root.insertBefore(s,root.firstChild);var v=document.createElement('meta');v.name='viewport';v.content='width=device-width, initial-scale=1';root.insertBefore(v,s);}
if(document.documentElement){apply(document.documentElement);}else{new MutationObserver(function(_,o){if(document.documentElement){o.disconnect();apply(document.documentElement);}}).observe(document,{childList:true});}
window.kaji={prompt:function(t){if(navigator.userActivation&&!navigator.userActivation.isActive)return;if(window.nsgo)window.nsgo.postMessage(JSON.stringify({kajiVisualPrompt:String(t)}));}};
document.addEventListener('click',function(e){var a=e.target&&e.target.closest?e.target.closest('a[href]'):null;if(!a)return;var h=a.getAttribute('href')||'';if(h.charAt(0)==='#'||/^javascript:/i.test(h))return;e.preventDefault();if(window.nsgo)window.nsgo.postMessage(JSON.stringify({kajiVisualLink:a.href}));},true);})();`

// visualPageScript follows the theme: when it changes, the web view loads the page again with the new script.
func visualPageScript(cx *core.Scope) func() string {
	return func() string {
		theme := "light"
		if cx.Dark() {
			theme = "dark"
		}
		var css strings.Builder
		css.WriteString(":root{color-scheme:" + theme + ";background:var(--kaji-surface);color:var(--kaji-text);")
		css.WriteString(visualVars(cx.Palette()))
		css.WriteString("}")
		themeJSON, _ := jsonv2.Marshal(theme, jsonv1.DefaultOptionsV1())
		cssJSON, _ := jsonv2.Marshal(css.String(), jsonv1.DefaultOptionsV1())
		return fmt.Sprintf(visualScript, themeJSON, cssJSON)
	}
}

// visualFileName suggests a file name for saving a visual from its title.
func visualFileName(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 60 {
			break
		}
	}
	name := strings.Trim(b.String(), "-")
	if name == "" {
		name = "visual"
	}
	return name + ".html"
}
