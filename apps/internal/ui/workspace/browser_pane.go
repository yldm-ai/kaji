package workspace

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// BrowserInspectJS sums up the page's document, and browserLinksJS lists its first links.
	BrowserInspectJS = `JSON.stringify({title: document.title, url: location.href, elements: document.querySelectorAll('*').length, headings: Array.from(document.querySelectorAll('h1,h2')).slice(0,5).map(e=>e.textContent.trim())})`
	BrowserLinksJS   = `JSON.stringify(Array.from(document.querySelectorAll('a[href]')).slice(0,10).map(a=>({text:a.textContent.trim().slice(0,40),href:a.href})))`
)

// BrowserModel is the browser of the selected workspace without its look: its tabs, their address, design mode and the console.
type BrowserModel struct {
	App         *state.AppState
	Bar         *addressBar
	Console     *browserConsole
	Find        *BrowserFind
	WorkspaceID func() string
	ActiveID    func() string
	ActiveTab   func() (state.BrowserTab, bool)
	// activeRef is the shown tab's web view (untracked); nil until it mounts.
	ActiveRef func() *core.Ref
	Navigate  func(raw string)
	AddTab    func(url string)
	EvalJS    func(expr string)
	Selected  func() bool
	Quote     func()
	// Empty reports a shown tab nobody has opened a page in.
	Empty                func() bool
	ToggleDesignMode     func()
	CaptureActiveElement func()
	handleWebMessage     func(id, raw string)
	// loaded turns design mode on in the page tab id has loaded.
	loaded func(id string)
}

// samePage reports whether two addresses name one page, whatever part of it they point to.
func samePage(a, b string) bool {
	a, _, _ = strings.Cut(a, "#")
	b, _, _ = strings.Cut(b, "#")
	return strings.TrimSuffix(a, "/") == strings.TrimSuffix(b, "/")
}

// designMark is one pick as the page draws it, in the page's coordinates.
type designMark struct {
	N int     `json:"n"`
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

func NewBrowserModel(cx *core.Scope, app *state.AppState) *BrowserModel {
	br := app.Browser
	wsID := func() string { return app.SelectedWorkspaceID.Get() }
	activeID := func() string { return br.ActiveTabID(wsID()) }
	activeTab := func() (state.BrowserTab, bool) {
		id := activeID()
		for _, t := range br.Tabs.Get() {
			if t.ID == id {
				return t, true
			}
		}
		return state.BrowserTab{}, false
	}
	// activeRef is the shown tab's web view (untracked); nil until it mounts.
	activeRef := func() *core.Ref {
		return br.WebViewRef(core.Untracked(cx, activeID))
	}
	evalActive := func(script string, done func(string, error)) {
		if ref := activeRef(); ref != nil {
			ref.Evaluate(script, done)
			return
		}
		done("", errors.New("no browser tab is shown"))
	}
	pageURL := func() string {
		if t, ok := activeTab(); ok && t.URL != "about:blank" {
			return t.URL
		}
		return ""
	}
	bar := newAddressBar(cx, app.BrowserURL.GetUntracked(), func() string { return core.Untracked(cx, pageURL) })
	console := newBrowserConsole(cx, app, activeID)

	const designModeEnableJS = `(function(){
if(window.__kajiDesignOn){return 'already-on';}
window.__kajiDesignOn=true;
var box=document.createElement('div');
box.id='__kaji_design_box';
box.style.cssText='position:fixed;pointer-events:none;z-index:2147483647;border:2px solid #6366f1;background:rgba(99,102,241,0.12);border-radius:4px;transition:all 60ms ease;';
document.documentElement.appendChild(box);
function cssPath(el){
  if(!el||el.nodeType!==1)return '';
  if(el.id)return '#'+el.id;
  var parts=[];
  while(el&&el.nodeType===1&&parts.length<5){
    var s=el.tagName.toLowerCase();
    if(el.className&&typeof el.className==='string'){
      var cls=el.className.trim().split(/\s+/).slice(0,2).join('.');
      if(cls)s+='.'+cls;
    }
    parts.unshift(s);
    el=el.parentElement;
  }
  return parts.join(' > ');
}
function snapshot(el){
  var r=el.getBoundingClientRect();
  var cs=window.getComputedStyle(el);
  return {
    type:'kaji-design-pick',
    tag:el.tagName.toLowerCase(),
    id:el.id||'',
    classes:typeof el.className==='string'?el.className:'',
    selector:cssPath(el),
    text:(el.innerText||'').trim().slice(0,180),
    html:(el.outerHTML||'').slice(0,500),
    styles:{
      display:cs.display,
      color:cs.color,
      backgroundColor:cs.backgroundColor,
      fontSize:cs.fontSize,
      fontWeight:cs.fontWeight,
      padding:cs.padding,
      borderRadius:cs.borderRadius
    },
    rect:{x:r.x,y:r.y,w:r.width,h:r.height},
    view:{w:innerWidth,h:innerHeight},
    scroll:{x:scrollX,y:scrollY},
    url:location.href
  };
}
function send(pick){
  if(window.nsgo&&window.nsgo.postMessage){window.nsgo.postMessage(JSON.stringify(pick));}
}
function outline(x,y,w,h){
  box.style.left=x+'px';box.style.top=y+'px';box.style.width=w+'px';box.style.height=h+'px';
}
// An area is found in the code by the innermost element around it.
function area(a){
  var el=document.elementFromPoint(a.x+a.w/2,a.y+a.h/2)||document.body;
  while(el.parentElement){
    var r=el.getBoundingClientRect();
    if(r.left<=a.x&&r.top<=a.y&&r.right>=a.x+a.w&&r.bottom>=a.y+a.h)break;
    el=el.parentElement;
  }
  return {type:'kaji-design-pick',kind:'area',tag:el.tagName.toLowerCase(),selector:cssPath(el),rect:a,view:{w:innerWidth,h:innerHeight},scroll:{x:scrollX,y:scrollY},url:location.href};
}
var from=null,drawn=null,swallow=false;
window.__kajiDesignCapture=function(){
  var el=window.__kajiDesignOver;
  if(!el||!el.isConnected)el=document.querySelector('h1,button,a,main,section')||document.body;
  return JSON.stringify(snapshot(el));
};
window.__kajiDesignMove=function(e){
  if(from){
    var a={x:Math.min(from.x,e.clientX),y:Math.min(from.y,e.clientY),w:Math.abs(e.clientX-from.x),h:Math.abs(e.clientY-from.y)};
    if(drawn||a.w>6||a.h>6){drawn=a;e.preventDefault();e.stopPropagation();outline(a.x,a.y,a.w,a.h);return;}
  }
  var el=document.elementFromPoint(e.clientX,e.clientY);
  if(!el||el.id==='__kaji_design_box')return;
  window.__kajiDesignOver=el;
  var r=el.getBoundingClientRect();
  outline(r.left,r.top,r.width,r.height);
};
window.__kajiDesignDown=function(e){
  if(e.button!==0)return;
  e.preventDefault();e.stopPropagation();
  from={x:e.clientX,y:e.clientY};drawn=null;swallow=false;
};
window.__kajiDesignUp=function(e){
  if(!from)return;
  e.preventDefault();e.stopPropagation();
  var a=drawn;from=drawn=null;
  if(!a)return;
  // The click that ends the drawing picks no element.
  swallow=true;
  if(a.w>6&&a.h>6)send(area(a));
};
window.__kajiDesignMark=function(marks){
  document.querySelectorAll('[data-kaji-design-mark]').forEach(function(m){m.remove();});
  marks.forEach(function(p){
    var m=document.createElement('div'),n=document.createElement('span');
    m.setAttribute('data-kaji-design-mark','');
    m.style.cssText='position:absolute;pointer-events:none;box-sizing:border-box;z-index:2147483646;border:2px dashed #6366f1;border-radius:4px;';
    m.style.left=p.x+'px';m.style.top=p.y+'px';m.style.width=p.w+'px';m.style.height=p.h+'px';
    n.textContent=p.n;
    n.style.cssText='position:absolute;left:-2px;top:-2px;min-width:18px;padding:0 5px;box-sizing:border-box;border-radius:4px;background:#6366f1;color:#fff;font:600 12px/18px sans-serif;text-align:center;';
    m.appendChild(n);
    document.documentElement.appendChild(m);
  });
};
window.__kajiDesignClick=function(e){
  e.preventDefault();e.stopPropagation();
  if(swallow){swallow=false;return;}
  var el=document.elementFromPoint(e.clientX,e.clientY);
  if(!el||el.id==='__kaji_design_box')return;
  send(snapshot(el));
};
document.addEventListener('mousemove',window.__kajiDesignMove,true);
document.addEventListener('mousedown',window.__kajiDesignDown,true);
document.addEventListener('mouseup',window.__kajiDesignUp,true);
document.addEventListener('click',window.__kajiDesignClick,true);
return 'design-mode-enabled';
})()`

	const designModeDisableJS = `(function(){
window.__kajiDesignOn=false;
if(window.__kajiDesignMove)document.removeEventListener('mousemove',window.__kajiDesignMove,true);
if(window.__kajiDesignDown)document.removeEventListener('mousedown',window.__kajiDesignDown,true);
if(window.__kajiDesignUp)document.removeEventListener('mouseup',window.__kajiDesignUp,true);
if(window.__kajiDesignClick)document.removeEventListener('click',window.__kajiDesignClick,true);
if(window.__kajiDesignMark)window.__kajiDesignMark([]);
var b=document.getElementById('__kaji_design_box');if(b)b.remove();
return 'design-mode-disabled';
})()`

	handleWebMessage := func(id, raw string) {
		if br.NoteConsole(id, raw) {
			return
		}
		if !app.BrowserDesignMode.GetUntracked() || id != core.Untracked(cx, activeID) || gjson.Get(raw, "type").String() != "kaji-design-pick" {
			return
		}
		var pick state.BrowserElementPick
		if jsonv2.Unmarshal([]byte(raw), &pick, jsonv1.DefaultOptionsV1()) == nil && pick.Selector != "" {
			pick.URL = br.PageURL(core.Untracked(cx, activeID), pick.URL)
			cx.Capture(activeRef(), func(png []byte, err error) {
				if !app.BrowserDesignMode.GetUntracked() {
					return
				}
				if err != nil || len(png) == 0 {
					app.AddBrowserPick(pick)
					return
				}
				pick.ScreenshotData = base64.StdEncoding.EncodeToString(png)
				key := app.AddBrowserPick(pick)
				go func() {
					cut := base64.StdEncoding.EncodeToString(state.CropBrowserPick(png, pick))
					cx.Post(func() { app.PictureBrowserPick(key, cut) })
				}()
			})
		}
	}

	toggleDesignMode := func() {
		next := !app.BrowserDesignMode.GetUntracked()
		app.BrowserDesignMode.Set(next)
		if !next {
			app.BrowserSelectedPicks.Set(nil)
		}
	}
	// Design mode takes every click of its page, so only the shown tab has it: another tab and the end of the mode, which sending a pick is too, give the page back.
	designTab := ""
	cx.Effect(func() {
		tab := ""
		if app.BrowserDesignMode.Get() {
			tab = activeID()
		}
		if tab == designTab {
			return
		}
		cx.Untrack(func() {
			run := func(id, script string) {
				if ref := br.WebViewRef(id); ref != nil {
					ref.Evaluate(script, func(string, error) {})
				}
			}
			run(designTab, designModeDisableJS)
			run(tab, designModeEnableJS)
			designTab = tab
		})
	})

	// The page shows what waits to be sent with the numbers of the list. A page without marks is not asked to draw none.
	marked := map[string]string{}
	mark := func(id string, loaded bool) {
		ref := br.WebViewRef(id)
		if ref == nil {
			return
		}
		marks := []designMark{}
		page := core.Untracked(cx, pageURL)
		for i, p := range app.BrowserSelectedPicks.GetUntracked() {
			if p.URL == "" || samePage(p.URL, page) {
				marks = append(marks, designMark{N: i + 1, X: p.Rect.X + p.Scroll.X, Y: p.Rect.Y + p.Scroll.Y, W: p.Rect.W, H: p.Rect.H})
			}
		}
		list, _ := jsonv2.Marshal(marks, jsonv1.DefaultOptionsV1())
		// Writing a note changes no mark.
		if _, known := marked[id]; loaded || !known {
			marked[id] = "[]"
		}
		if marked[id] == string(list) {
			return
		}
		marked[id] = string(list)
		ref.Evaluate("window.__kajiDesignMark&&window.__kajiDesignMark("+string(list)+")", func(string, error) {})
	}
	cx.Effect(func() {
		app.BrowserSelectedPicks.Get()
		if id := activeID(); app.BrowserDesignMode.Get() && id != "" {
			pageURL()
			cx.Untrack(func() { mark(id, false) })
		}
	})

	captureActiveElement := func() {
		var done atomic.Bool
		nothing := func() {
			if done.CompareAndSwap(false, true) {
				app.NotifyInfo(locales.BrowserDesignNothing(cx))
			}
		}
		// A page that hangs never answers.
		cx.AfterFunc(5*time.Second, nothing)
		// A page that was opened after design mode came on does not have the script yet.
		evalActive("(function(){ "+designModeEnableJS+"; return window.__kajiDesignCapture(); })()", func(out string, err error) {
			// Evaluate answers with the result as JSON, and the capture returns its message already stringified: the message is the JSON string's value.
			var msg string
			if err != nil || jsonv2.Unmarshal([]byte(out), &msg, jsonv1.DefaultOptionsV1()) != nil || !strings.Contains(msg, "kaji-design-pick") {
				cx.Post(nothing)
				return
			}
			if done.CompareAndSwap(false, true) {
				cx.Post(func() { handleWebMessage(core.Untracked(cx, activeID), msg) })
			}
		})
	}

	evalJS := func(expr string) {
		script := strings.TrimSpace(expr)
		if script == "" {
			return
		}
		console.add("", "> "+script)
		evalActive(script, func(out string, err error) {
			if err != nil {
				console.add("error", "ERR: "+err.Error())
				return
			}
			if strings.TrimSpace(out) == "" {
				console.add("", "undefined")
			} else {
				console.add("", out)
			}
		})
	}

	// lastURL is the app-wide BrowserURL the pane last applied, so a change from elsewhere (Open in Browser, legacy navigate) loads in the shown tab.
	lastURL := app.BrowserURL.GetUntracked()

	navigate := func(raw string) {
		u := state.BrowserAddress(raw, app.BrowserSearch.GetUntracked())
		if u == "" {
			return
		}
		bar.sent(u)
		lastURL = u
		app.BrowserURL.Set(u)
		if id := core.Untracked(cx, activeID); id != "" {
			br.Navigate(id, u)
		}
	}

	bar.open = navigate
	bar.recent = func(query string) []state.RecentPage {
		t, _ := activeTab()
		return br.RecentPages(t.Profile, query, t.URL)
	}
	bar.forget = br.ForgetPage

	addTab := func(targetURL string) {
		if ws := app.SelectedWorkspaceID.GetUntracked(); ws != "" {
			// A tab beside one of a profile is most likely about the same account.
			profile := ""
			if t, ok := br.Tab(br.Active.GetUntracked()[ws]); ok && !t.BySession {
				profile = t.Profile
			}
			br.OpenTabIn(profile, ws, targetURL, true, false)
		}
	}

	// Every workspace shows at least one tab, once its browser is looked at: the pages of others may only be waiting under another pane.
	cx.Effect(func() {
		ws := wsID()
		if ws == "" || app.ActivePane.Get() != state.PaneBrowser && app.SplitPane.Get() != state.PaneBrowser {
			return
		}
		cx.Untrack(func() {
			if len(br.WorkspaceTabs(ws)) == 0 {
				initial := app.BrowserURL.GetUntracked()
				br.OpenTab(ws, initial, true, false)
			}
		})
	})

	// The address bar follows the shown tab.
	cx.Effect(func() {
		if t, ok := activeTab(); ok {
			u := pageURL()
			cx.Untrack(func() { bar.follow(t.ID, u) })
		}
	})

	cx.Effect(func() {
		u := app.BrowserURL.Get()
		cx.Untrack(func() {
			if u == "" || u == lastURL {
				return
			}
			lastURL = u
			// OpenURLInBrowser has loaded it already.
			if t, ok := activeTab(); ok && t.URL != u {
				br.Navigate(t.ID, u)
			}
		})
	})

	// Execute incoming MCP browser automation commands directly on the live NSGo WebView.
	cx.Effect(func() {
		cmd := app.ActiveBrowserCmd.Get()
		if cmd == nil {
			return
		}
		cx.Untrack(func() {
			app.ActiveBrowserCmd.Set(nil)
			reply := func(ok bool, res, errMsg string) {
				cl := app.Client()
				if cl == nil {
					return
				}
				url := app.BrowserURL.GetUntracked()
				go func() {
					rctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					_ = cl.SendBrowserResult(rctx, protocol.BrowserCommandResult{
						ID:     cmd.ID,
						OK:     ok,
						Result: res,
						URL:    url,
						Error:  errMsg,
					})
				}()
			}
			webRef := activeRef()
			if webRef == nil {
				reply(false, "", "no browser tab is shown")
				return
			}
			switch cmd.Action {
			case "navigate":
				navigate(cmd.URL)
				reply(true, app.BrowserURL.GetUntracked(), "")
			case "reload":
				app.Browser.Reload(core.Untracked(cx, activeID))
				reply(true, "reloaded", "")
			case "click":
				webRef.SendInput(core.WebClick(core.Points(cmd.X), core.Points(cmd.Y)))
				reply(true, "clicked", "")
			case "type":
				webRef.SendInput(core.WebText(cmd.Text))
				reply(true, "typed", "")
			case "key":
				webRef.SendInput(core.WebKey(cmd.Key))
				reply(true, "keyed", "")
			case "evaluate":
				webRef.Evaluate(cmd.Script, func(out string, err error) {
					if err != nil {
						reply(false, "", err.Error())
						return
					}
					reply(true, out, "")
				})
			default:
				reply(false, "", "unsupported browser action: "+cmd.Action)
			}
		})
	})

	empty := func() bool {
		t, ok := activeTab()
		return ok && t.SourceURL == "" && (t.URL == "" || t.URL == "about:blank") && !t.BySession
	}
	find := newBrowserFind(cx, br, func() string {
		// A page that could not be loaded leaves the one before behind the message.
		if t, ok := activeTab(); ok && !empty() && t.Failed == "" {
			return t.ID
		}
		return ""
	})
	return &BrowserModel{
		App: app, Bar: bar, Console: console, Find: find, WorkspaceID: wsID, ActiveID: activeID, ActiveTab: activeTab, ActiveRef: activeRef,
		Navigate: navigate, AddTab: addTab, EvalJS: evalJS, ToggleDesignMode: toggleDesignMode, CaptureActiveElement: captureActiveElement, handleWebMessage: handleWebMessage,
		Empty: empty,
		// The web view selects the match of a search, which the user did not choose to quote.
		Selected: func() bool { return !empty() && !find.open.Get() && br.Console.Get()[activeID()].Selected },
		Quote:    func() { br.QuoteSelection(core.Untracked(cx, activeID)) },
		loaded: func(id string) {
			find.loaded(id)
			if app.BrowserDesignMode.GetUntracked() && core.Untracked(cx, activeID) == id {
				evalActive(designModeEnableJS, func(_ string, _ error) {})
				mark(id, true)
			}
		},
	}
}

// stack is every tab's page.
func (b *BrowserModel) Stack(cx *core.Scope) core.Node {
	app, br := b.App, b.App.Browser
	empty, wsID, activeID := b.Empty, b.WorkspaceID, b.ActiveID
	// The tabs that are awake keep a live web view, so that sessions can drive background tabs; only the workspace's shown tab is visible.
	return core.View{
		TestID: "browser-tab-stack",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Overflow: core.Hidden},
		Children: []core.Node{
			core.Each(br.Tabs.Get, func(t state.BrowserTab) string { return t.ID },
				func(cx *core.Scope, item func() state.BrowserTab, _ func() int) core.Node {
					return BrowserTabLayer(cx, app, core.Untracked(cx, item).ID, BrowserTabLayerHooks{
						Visible:   func() bool { return !empty() && item().WorkspaceID == wsID() && activeID() == item().ID },
						OnMessage: func(raw string) { b.handleWebMessage(core.Untracked(cx, item).ID, raw) },
						OnLoad:    func() { b.loaded(item().ID) },
					})
				}),
		},
	}
}
