package webui

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// TestFileKeptAsGzipOnly: a daemon that downloads the web build keeps its large files as gzip alone.
func TestFileKeptAsGzipOnly(t *testing.T) {
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	_, _ = z.Write([]byte("module"))
	_ = z.Close()
	h := Handler(fstest.MapFS{"index.html": {Data: []byte("<head></head>")}, "app.60b8d1deb2.wasm.gz": {Data: packed.Bytes()}})
	for enc, want := range map[string]string{"gzip, deflate": packed.String(), "": "module", "br": "module"} {
		r := httptest.NewRequest(http.MethodGet, "/app.60b8d1deb2.wasm", nil)
		r.Header.Set("Accept-Encoding", enc)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK || w.Body.String() != want || w.Header().Get("Content-Type") != "application/wasm" || (w.Header().Get("Content-Encoding") == "gzip") != (enc == "gzip, deflate") {
			t.Errorf("%q: %d %q %v", enc, w.Code, w.Body.String(), w.Header())
		}
	}
}

func TestHandlerServesWebBuild(t *testing.T) {
	assets := fstest.MapFS{
		"index.html":             {Data: []byte("<html><head><title>Kaji</title></head><body></body></html>")},
		"app.60b8d1deb2.wasm":    {Data: []byte("wasm")},
		"app.60b8d1deb2.wasm.br": {Data: []byte("br-wasm")},
		"app.60b8d1deb2.wasm.gz": {Data: []byte("gz-wasm")},
		"manifest.webmanifest":   {Data: []byte("{}")},
		"nsgo.01c4fe1ef3.js":     {Data: []byte("js")},
	}
	if err := Validate(assets); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(assets))
	defer srv.Close()
	get := func(p, enc string) (*http.Response, string) {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+p, nil)
		// Disable the transport's transparent gzip so the test sees the encoding the handler chose.
		req.Header.Set("Accept-Encoding", enc)
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}

	resp, body := get("/", "")
	if resp.StatusCode != 200 || !strings.Contains(body, SameOriginMeta+"</head>") || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("index: %d %q %v", resp.StatusCode, body, resp.Header)
	}
	if _, body := get("/workspace/abc", ""); !strings.Contains(body, SameOriginMeta) {
		t.Fatal("app routes must fall back to index.html")
	}
	resp, body = get("/app.60b8d1deb2.wasm", "gzip, br")
	if body != "br-wasm" || resp.Header.Get("Content-Encoding") != "br" || resp.Header.Get("Content-Type") != "application/wasm" || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("brotli wasm: %q %v", body, resp.Header)
	}
	if _, body := get("/app.60b8d1deb2.wasm", "br;q=0, gzip"); body != "gz-wasm" {
		t.Fatalf("q=0 must refuse brotli, got %q", body)
	}
	if resp, body := get("/app.60b8d1deb2.wasm", ""); body != "wasm" || resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("identity wasm: %q", body)
	}
	if resp, _ := get("/manifest.webmanifest", ""); resp.Header.Get("Content-Type") != "application/manifest+json" || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("manifest: %v", resp.Header)
	}
	for _, p := range []string{"/missing.js", "/app.60b8d1deb2.wasm.br", "/../index.html.gz"} {
		if resp, _ := get(p, ""); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: want 404, got %d", p, resp.StatusCode)
		}
	}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/", nil)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST must be refused: %v %v", resp, err)
	}
	if err := Validate(fstest.MapFS{}); err == nil {
		t.Fatal("a build without index.html must not validate")
	}
}

// TestNoOtherSiteFramesTheApp: a site that shows the app in a frame could lead the user's clicks in it.
func TestNoOtherSiteFramesTheApp(t *testing.T) {
	h := Handler(fstest.MapFS{"index.html": {Data: []byte("<head></head>")}})
	for _, path := range []string{"/", "/index.html", "/sessions/1"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK || w.Header().Get("Content-Security-Policy") != "frame-ancestors 'self'" || w.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
			t.Errorf("%s: %d %v", path, w.Code, w.Header())
		}
	}
}

// TestAFolderBuiltAgainIsServedAsItIs: a build that is made again in the same folder replaces the files without a hash in their names, among them the one by which an open page learns of a new version.
func TestAFolderBuiltAgainIsServedAsItIs(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("index.html", "<head></head>")
	write("nsgo.json", `{"version":"1"}`)
	assets, err := Dir(dir)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(assets))
	defer srv.Close()
	get := func(name, etag string) (int, string, string) {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/"+name, nil)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(b), resp.Header.Get("Etag")
	}
	_, body, etag := get("nsgo.json", "")
	if body != `{"version":"1"}` {
		t.Fatalf("the first build: %q", body)
	}
	if code, _, _ := get("app.60b8d1deb2.wasm", ""); code != http.StatusNotFound {
		t.Fatalf("a file that is not there yet: %d", code)
	}

	const next = `{"version":"2, which is longer"}`
	write("nsgo.json", next)
	write("app.60b8d1deb2.wasm", "wasm")
	if code, body, _ := get("nsgo.json", etag); code != http.StatusOK || body != next {
		t.Errorf("a page that knows the first build gets %d %q", code, body)
	}
	if code, body, _ := get("nsgo.json", ""); code != http.StatusOK || body != next {
		t.Errorf("a new page gets %d %q", code, body)
	}
	if code, body, _ := get("app.60b8d1deb2.wasm", ""); code != http.StatusOK || body != "wasm" {
		t.Errorf("the file that came with the second build: %d %q", code, body)
	}
}
