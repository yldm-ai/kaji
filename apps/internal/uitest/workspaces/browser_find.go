//go:build !js

package workspaces

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
)

// BrowserFind looks for a text in a page beside the conversation, which finds with the same key.
func BrowserFind(t *testing.T) {
	const words = "Invoice 1, invoice 2, receipt"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><title>Orders</title><p>` + words + `</p>`))
	}))
	t.Cleanup(server.Close)

	app, _ := fixture.StartTestApp(t, 1280, 820, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, HasWebView: true}))
	// On a platform its web view answers instead, and what the bar says is what the page has.
	var last core.WebFind
	app.FindWeb = func(_ *nsgotest.View, f core.WebFind) (core.WebFindResult, error) {
		last = f
		if f.Text == "" {
			return core.WebFindResult{}, nil
		}
		n := strings.Count(strings.ToLower(words), strings.ToLower(f.Text))
		return core.WebFindResult{Found: n > 0, Matches: n}, nil
	}
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	fixture.ShowToolPane(app, "browser")
	app.WaitFor("id:browser-url-input", 3*time.Second)
	app.Type("id:browser-url-input", server.URL)
	app.Press("id:browser-go-btn")
	app.WaitFor("id:browser-devtools-toggle", 5*time.Second)
	page := func() *nsgotest.View { return pageView(app.FindMounted("id:browser-tab-stack")) }
	app.WaitUntil(5*time.Second, func() bool { return page() != nil && strings.HasPrefix(page().Web.Source.Src, server.URL) })
	app.Settle()
	app.Screenshot("browser-find/page")

	app.Focus("id:browser-url-input")
	app.Key("mod+f")
	app.WaitFor("id:browser-find-input", 3*time.Second)
	if app.Exists("id:chat-find") {
		t.Error("the conversation opened its search as well")
	}
	says := func(want string) {
		t.Helper()
		app.WaitUntil(3*time.Second, func() bool { return app.Find("id:browser-find-count").Text == want })
	}
	app.Type("id:browser-find-input", "invoice")
	says("2 matches")
	app.Settle()
	app.Screenshot("browser-find/matches")
	app.Key("shift+enter")
	app.Settle()
	if fixture.Headless() && last != (core.WebFind{Text: "invoice", Backward: true}) {
		t.Errorf("Shift+Enter asked the page for %+v", last)
	}
	app.Key("mod+a")
	app.Type("id:browser-find-input", "refund")
	says("No matches")
	app.Settle()
	app.Screenshot("browser-find/none")
	app.Key("escape")
	app.Settle()
	if app.Exists("id:browser-find-bar") {
		t.Error("Escape left the bar open")
	}
	if fixture.Headless() && last != (core.WebFind{}) {
		t.Errorf("the marks stay on the page: the last search was %+v", last)
	}
	if !page().Focused {
		t.Error("the page has not got the keyboard")
	}
}
