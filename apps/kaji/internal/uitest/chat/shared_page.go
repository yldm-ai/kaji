//go:build !js

package chat

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// pagesServer holds one page, as apps/pages would answer for it.
type pagesServer struct {
	*httptest.Server
	mu   sync.Mutex
	page map[string]any
	// sent is the last upload.
	sent string
}

func newPagesServer(t *testing.T, key string) *pagesServer {
	p := &pagesServer{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"code":"unauthorized","message":"the key is not valid on this server"}}`)
			return
		}
		switch r.Method {
		case http.MethodPost:
			raw, _ := io.ReadAll(r.Body)
			p.sent = string(raw)
			now := time.Now()
			p.page = map[string]any{"id": "q3Jm8Zt0vXbYc5RkLw2HsA", "address": p.URL + "/p/q3Jm8Zt0vXbYc5RkLw2HsA", "views": 0, "passcode": true, "createdAt": now, "updatedAt": now, "expiresAt": now.AddDate(0, 0, 7)}
			_ = json.NewEncoder(w).Encode(p.page)
		case http.MethodDelete:
			p.page = nil
			_, _ = io.WriteString(w, `{"deleted":true}`)
		default:
			pages := []map[string]any{}
			if p.page != nil {
				pages = append(pages, p.page)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"pages": pages, "limits": map[string]any{"days": 90}})
		}
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *pagesServer) upload() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sent
}

// drawn is the share of the pixels of a view that differ from the color of its corner, 0 for an empty one, in a window as wide as windowWidth.
func drawn(app *nsgotest.App, windowWidth float64, selector string) float64 {
	img, f := app.Capture(), app.Find(selector).WindowFrame()
	scale := float64(img.Bounds().Dx()) / windowWidth
	x0, y0 := int(float64(f.Origin.X)*scale)+4, int(float64(f.Origin.Y)*scale)+4
	x1, y1 := min(int(float64(f.Origin.X+f.Size.Width)*scale)-4, img.Bounds().Dx()), min(int(float64(f.Origin.Y+f.Size.Height)*scale)-4, img.Bounds().Dy())
	empty, other, all := img.At(x0, y0), 0, 0
	for y := y0; y < y1; y += 2 {
		for x := x0; x < x1; x += 2 {
			if img.At(x, y) != empty {
				other++
			}
			all++
		}
	}
	return float64(other) / float64(max(all, 1))
}

// SharedPageVisualAcceptance sets a server up, makes a visual public with a passcode, and stops it.
func SharedPageVisualAcceptance(t *testing.T) {
	const key = "kjp_the-key-of-the-test"
	pages := newPagesServer(t, key)
	app, d := startVisualTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	res, ids := seedVisualReplies(t, d, "Show a chart of test time by package")
	id := ids[0]
	open := func() {
		app.WaitFor("id:ws-row-"+res.Workspace.ID, 5*time.Second)
		app.Press("id:ws-row-" + res.Workspace.ID)
		app.WaitFor("id:visual-webview-"+id, 5*time.Second)
		app.ScrollIntoView("id:timeline-visual-" + id)
		// The card is there before its page is. Where there are pixels, the chart itself has to come, also when the view is built anew.
		if !fixture.Headless() {
			app.WaitUntil(10*time.Second, func() bool { return drawn(app, 1280, "id:visual-webview-"+id) > 0.02 })
		}
	}
	open()
	if app.Exists("id:visual-share-" + id) {
		t.Fatal("a visual can be shared without a server")
	}

	fixture.OpenSettingsSection(app, state.SettingsSharedPages)
	app.WaitFor("id:shared-pages-add", 5*time.Second)
	app.Press("id:shared-pages-add")
	app.WaitFor("id:shared-pages-address", 3*time.Second)
	app.Type("id:shared-pages-address", pages.URL)
	app.Type("id:shared-pages-key", key)
	app.Settle()
	app.Screenshot("shared-page/server")
	app.Press("id:shared-pages-save")
	app.WaitFor("id:shared-pages-empty", 5*time.Second)
	fixture.LeaveSettings(app)

	open()
	app.WaitFor("id:visual-share-"+id, 5*time.Second)
	app.Settle()
	app.Screenshot("shared-page/card")
	app.Press("id:visual-share-" + id)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:visual-share-press") && app.Enabled("id:visual-share-press") })
	app.Press("id:visual-share-lock")
	app.WaitFor("id:visual-share-passcode", 3*time.Second)
	app.Clear("id:visual-share-passcode")
	app.Type("id:visual-share-passcode", "correct horse")
	app.Settle()
	app.Screenshot("shared-page/dialog")
	if pages.upload() != "" {
		t.Fatal("the visual left the computer before the press")
	}
	app.Press("id:visual-share-press")
	app.WaitFor("id:visual-share-address", 5*time.Second)
	app.Settle()
	app.Screenshot("shared-page/public")
	sent := pages.upload()
	if !strings.Contains(sent, "Test time by package") || !strings.Contains(sent, `"passcode":"correct horse"`) || strings.Contains(sent, res.Workspace.Cwd) || strings.Contains(sent, res.Session.ID) {
		t.Fatalf("sent %.400s", sent)
	}
	app.Press("id:visual-share-close")
	app.WaitForGone("id:visual-share-dialog", 3*time.Second)

	fixture.OpenSettingsSection(app, state.SettingsSharedPages)
	app.WaitFor("id:shared-page-q3Jm8Zt0vXbYc5RkLw2HsA", 5*time.Second)
	app.Settle()
	app.Screenshot("shared-page/list")
	app.Press("id:shared-page-stop-q3Jm8Zt0vXbYc5RkLw2HsA")
	app.WaitFor("id:shared-page-stop-confirm", 3*time.Second)
	app.Settle()
	app.Screenshot("shared-page/stop")
	app.Press("id:shared-page-stop-confirm")
	app.WaitFor("id:shared-pages-empty", 5*time.Second)
}
