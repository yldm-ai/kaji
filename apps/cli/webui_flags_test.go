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
	if h, fetch, err := resolveWebUI(false, ""); h != nil || fetch || err != nil {
		t.Fatalf("off by default: %v %v %v", h, fetch, err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<head></head>"), 0o644); err != nil {
		t.Fatal(err)
	}
	h, fetch, err := resolveWebUI(false, dir)
	if err != nil || h == nil || fetch {
		t.Fatalf("a web build directory enables the UI: %v", err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(rec.Body.String(), `name="kaji-daemon"`) {
		t.Fatalf("index without the same-origin hint: %q", rec.Body.String())
	}
	if _, _, err := resolveWebUI(false, t.TempDir()); err == nil {
		t.Fatal("a directory without index.html must be refused")
	}
	if _, embedded := embeddedWebUI(); !embedded {
		t.Setenv("KAJI_WEB_UI_ENABLED", "true")
		if h, fetch, err := resolveWebUI(false, ""); h != nil || !fetch || err != nil {
			t.Fatalf("a binary without a web build fetches one: %v %v %v", h, fetch, err)
		}
	}
	t.Setenv("KAJI_WEB_UI_ENABLED", "maybe")
	if _, _, err := resolveWebUI(false, ""); err == nil {
		t.Fatal("an invalid KAJI_WEB_UI_ENABLED must be refused")
	}
}
