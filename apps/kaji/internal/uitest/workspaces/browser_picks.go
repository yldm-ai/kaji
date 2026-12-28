//go:build !js

package workspaces

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// browserPicksPage clicks its button and draws a frame around its summary once design mode is on, as a user would: a test cannot press inside a web view.
const browserPicksPage = `<!doctype html><title>Order</title><body style="font:16px sans-serif;margin:32px;background:#fff;color:#111"><h1>Your order</h1>
<div id="summary" style="width:320px"><p>Two shirts</p><p>Total: 48.00</p></div><button id="pay" style="padding:10px 18px">Pay now</button>
<script>const at=(type,x,y)=>(document.elementFromPoint(x,y)||document.body).dispatchEvent(new MouseEvent(type,{bubbles:true,cancelable:true,button:0,clientX:x,clientY:y}));
document.getElementById("pay").addEventListener("click",()=>{document.title="Paid"});
const wait=setInterval(()=>{if(!window.__kajiDesignOn)return;clearInterval(wait);
const b=document.getElementById("pay").getBoundingClientRect(),x=b.x+b.width/2,y=b.y+b.height/2;["mousedown","mouseup","click"].forEach(t=>at(t,x,y));
setTimeout(()=>{const r=document.getElementById("summary").getBoundingClientRect();at("mousedown",r.x+2,r.y+4);at("mousemove",r.x+120,r.y+40);at("mousemove",r.right-4,r.bottom-4);at("mouseup",r.right-4,r.bottom-4);at("click",r.right-4,r.bottom-4)},1500)},100)</script>`

// BrowserPicks covers design mode with more than one place: an element and an area of a page, a note for each, and one message for both.
func BrowserPicks(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(browserPicksPage))
	}))
	t.Cleanup(page.Close)

	app, _ := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	fixture.ShowToolPane(app, "browser")
	app.WaitFor("id:browser-url-input", 3*time.Second)
	app.Type("id:browser-url-input", page.URL)
	app.Press("id:browser-go-btn")
	if !fixture.Headless() {
		app.WaitFor("text:Order", 15*time.Second)
	}
	app.Settle()
	app.Press("id:btn-browser-design-mode")
	app.WaitFor("id:browser-design-bar", 3*time.Second)
	if fixture.Headless() {
		view := pageView(app.FindMounted("id:browser-tab-stack"))
		app.PostMessage("id:"+view.Props.TestID, `{"type":"kaji-design-pick","kind":"element","tag":"button","selector":"#pay","rect":{"x":32,"y":200,"w":90,"h":38},"url":"`+page.URL+`/"}`)
		app.Settle()
		app.PostMessage("id:"+view.Props.TestID, `{"type":"kaji-design-pick","kind":"area","tag":"div","selector":"#summary","rect":{"x":34,"y":96,"w":312,"h":80},"url":"`+page.URL+`/"}`)
	}
	app.WaitFor("id:browser-design-pick-1 >> text:/#pay/", 10*time.Second)
	app.WaitFor("id:browser-design-pick-2 >> text:/^Area .*#summary/", 10*time.Second)
	app.Type("id:browser-design-note-1", "Make the button as wide as the summary")
	app.Type("id:browser-design-note-2", "Align the prices to the right")
	app.Settle()
	app.Screenshot("browser-picks/collected")
	app.Press("id:btn-browser-design-send")
	app.WaitForGone("id:browser-design-bar", 3*time.Second)
	app.WaitFor("id:user-message >> text:/Align the prices to the right/", 10*time.Second)
	if app.Exists("text:Paid") {
		t.Fatal("picking the button pressed it")
	}
	app.Settle()
	app.Screenshot("browser-picks/sent")
}
