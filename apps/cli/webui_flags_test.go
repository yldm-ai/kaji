package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveWebUI(t *testing.T) {
	t.Setenv("KAJI_WEB_UI_ENABLED", "")
	t.Setenv("KAJI_WEB_UI_DIR", "")
	if web, err := resolveWebUI(false, ""); web.Handler != nil || web.Fetch || err != nil {
		t.Fatalf("off by default: %+v %v", web, err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<head></head>"), 0o644); err != nil {
		t.Fatal(err)
	}
	web, err := resolveWebUI(false, dir)
	if err != nil || web.Handler == nil || web.Dir != dir || web.Fetch {
		t.Fatalf("a web build directory enables the UI: %v", err)
	}
	rec := httptest.NewRecorder()
	web.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(rec.Body.String(), `name="kaji-daemon"`) {
		t.Fatalf("index without the same-origin hint: %q", rec.Body.String())
	}
	// Another process that starts the next daemon may work in another folder.
	t.Chdir(filepath.Dir(dir))
	if web, err := resolveWebUI(false, filepath.Base(dir)); err != nil || !filepath.IsAbs(web.Dir) {
		t.Fatalf("a relative folder: %q %v", web.Dir, err)
	}
	if _, err := resolveWebUI(false, t.TempDir()); err == nil {
		t.Fatal("a directory without index.html must be refused")
	}
	if _, embedded := embeddedWebUI(); !embedded {
		t.Setenv("KAJI_WEB_UI_ENABLED", "true")
		if web, err := resolveWebUI(false, ""); web.Handler != nil || !web.Fetch || err != nil {
			t.Fatalf("a binary without a web build fetches one: %+v %v", web, err)
		}
	}
	t.Setenv("KAJI_WEB_UI_ENABLED", "maybe")
	if _, err := resolveWebUI(false, ""); err == nil {
		t.Fatal("an invalid KAJI_WEB_UI_ENABLED must be refused")
	}
}
