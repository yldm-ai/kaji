//go:build !js

package workspaces

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// BrowserSearch: the address bar searches only once the user has chosen a service, here one of their own.
func BrowserSearch(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><title>Results</title><h1>Results</h1>`))
	}))
	t.Cleanup(page.Close)

	app, _ := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	fixture.OpenSettingsSection(app, "general")
	app.ScrollIntoView("id:settings-browser-search")
	if app.Exists("id:settings-browser-search-address") {
		t.Fatal("a service is set before the user chose one")
	}
	app.Press("id:settings-browser-search")
	app.WaitFor("id:settings-browser-search-own", 3*time.Second)
	app.Settle()
	app.Screenshot("browser-search/services")
	app.Press("id:settings-browser-search-own")
	app.WaitFor("id:settings-browser-search-address", 3*time.Second)
	app.Type("id:settings-browser-search-address", page.URL+"/find?q=%s")
	app.Settle()
	app.Screenshot("browser-search/own")
	app.Press("id:btn-settings-back")

	app.WaitFor("id:workspace-surface", 3*time.Second)
	fixture.ShowToolPane(app, "browser")
	app.WaitFor("id:browser-url-input", 3*time.Second)
	app.Settle()
	app.Screenshot("browser-search/address-bar")
	app.Type("id:browser-url-input", "three invoices")
	app.Press("id:browser-go-btn")
	app.WaitFor("id:browser-devtools-toggle", 5*time.Second)
	want := page.URL + "/find?q=three+invoices"
	app.WaitUntil(5*time.Second, func() bool {
		return pageView(app.FindMounted("id:browser-tab-stack")) != nil && pageView(app.FindMounted("id:browser-tab-stack")).Web.Source.Src == want
	})
}
