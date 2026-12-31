//go:build !js && !ios && !android

package webapp

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// release is what the fake release offers, and how often its archive was downloaded.
type release struct {
	mu        sync.Mutex
	app       backendrelease.WebApp
	err       error
	files     map[string]string
	downloads int
}

func build(version string) *release {
	return &release{
		app:   backendrelease.WebApp{Version: version, Protocol: protocol.ProtocolVersion, SHA256: strings.Repeat(version[len(version)-1:], 64)},
		files: map[string]string{"index.html": "<head></head>" + version, "assets/app.txt": version, "app.wasm.gzip": zipped("module " + version)},
	}
}

func zipped(text string) string {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	_, _ = z.Write([]byte(text))
	_ = z.Close()
	return b.String()
}

func newTest(t *testing.T, home, version string, r *release) *App {
	a := New(home, version, slog.New(slog.DiscardHandler))
	a.find = func(_ context.Context, asked string) (backendrelease.WebApp, error) {
		if asked != version {
			t.Errorf("asked for release %q", asked)
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.app, r.err
	}
	a.fetch = func(_ context.Context, _ backendrelease.WebApp, dir string) (string, error) {
		r.mu.Lock()
		r.downloads++
		files := make(map[string]string, len(r.files))
		for k, v := range r.files {
			files[k] = v
		}
		r.mu.Unlock()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
		f, err := os.CreateTemp(dir, "download-")
		if err != nil {
			return "", err
		}
		defer f.Close()
		z := zip.NewWriter(f)
		for name, text := range files {
			w, err := z.Create(name)
			if err != nil {
				return "", err
			}
			if _, err := w.Write([]byte(text)); err != nil {
				return "", err
			}
		}
		return f.Name(), z.Close()
	}
	return a
}

func get(a *App, path string) string {
	h := a.Handler()
	if h == nil {
		return ""
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Body.String()
}

func TestFetchesOnceAndGoesOn(t *testing.T) {
	home := t.TempDir()
	first := build("1.0.0.1")
	synctest.Test(t, func(t *testing.T) {
		a := newTest(t, home, "1.0.0.1", first)
		if a.Handler() != nil || a.Status() != (protocol.WebUIStatus{}) {
			t.Fatal("on before anybody asked for it")
		}
		a.Turn(true)
		a.Turn(true)
		synctest.Wait()
		if got := a.Status(); got != (protocol.WebUIStatus{State: protocol.WebUIReady, Version: "1.0.0.1"}) {
			t.Fatalf("status %+v", got)
		}
		if page := get(a, "/"); !strings.Contains(page, "1.0.0.1") || !strings.Contains(page, `name="kaji-daemon"`) {
			t.Fatalf("page %q", page)
		}
		if get(a, "/assets/app.txt") != "1.0.0.1" {
			t.Fatal("a file in a folder is missing")
		}
		// The archive holds a large file only as the copy that NSGo's loader unpacks itself.
		if get(a, "/app.wasm") != "module 1.0.0.1" || get(a, "/app.wasm.gzip") != zipped("module 1.0.0.1") {
			t.Fatalf("module %q", get(a, "/app.wasm"))
		}
		a.Turn(false)
		if a.Handler() != nil || a.Status() != (protocol.WebUIStatus{}) {
			t.Fatal("still on")
		}
		a.Turn(true)
		synctest.Wait()
		if a.Handler() == nil || first.downloads != 1 {
			t.Fatalf("%d downloads", first.downloads)
		}
		a.Turn(false)

		// The next daemon carries another one, which takes the place of the first.
		b := newTest(t, home, "1.0.0.2", build("1.0.0.2"))
		b.Turn(true)
		synctest.Wait()
		if !strings.Contains(get(b, "/"), "1.0.0.2") {
			t.Fatalf("page %q", get(b, "/"))
		}
		b.Turn(false)

		// One that is older does not, even when a release offers it.
		older := build("1.0.0.1")
		c := newTest(t, home, "1.0.0.3", older)
		c.Turn(true)
		synctest.Wait()
		if got := c.Status(); got != (protocol.WebUIStatus{State: protocol.WebUIReady, Version: "1.0.0.2"}) || older.downloads != 0 {
			t.Fatalf("status %+v, %d downloads", got, older.downloads)
		}
		c.Turn(false)
	})
	left, err := os.ReadDir(filepath.Join(home, "web-app"))
	if err != nil || len(left) != 2 {
		t.Fatalf("left %v, %v", left, err)
	}
}

// Some file systems have no links, such as exFAT and many network shares.
func TestUnpacksWhereThereAreNoLinks(t *testing.T) {
	real := link
	link = func(from, to string) error {
		return &os.LinkError{Op: "link", Old: from, New: to, Err: errors.ErrUnsupported}
	}
	t.Cleanup(func() { link = real })
	home, r := t.TempDir(), build("1.0.0.1")
	synctest.Test(t, func(t *testing.T) {
		a := newTest(t, home, "1.0.0.1", r)
		a.Turn(true)
		synctest.Wait()
		if got := a.Status(); got.State != protocol.WebUIReady {
			t.Fatalf("status %+v", got)
		}
		if get(a, "/app.wasm") != "module 1.0.0.1" || get(a, "/app.wasm.gzip") != zipped("module 1.0.0.1") {
			t.Fatalf("module %q", get(a, "/app.wasm"))
		}
		a.Turn(false)
	})
}

// TestKeepsTheOneThatFits: a release can come without a web app of its protocol. What an earlier release brought serves on as long as the daemon speaks its protocol, and the daemon says that the new one is missing.
func TestKeepsTheOneThatFits(t *testing.T) {
	home := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		a := newTest(t, home, "1.0.0.1", build("1.0.0.1"))
		a.Turn(true)
		synctest.Wait()
		a.Turn(false)

		none := &release{err: fmt.Errorf("%w: release 1.1.0.0 has none", backendrelease.ErrNoWebApp)}
		b := newTest(t, home, "1.1.0.0", none)
		b.Turn(true)
		synctest.Wait()
		if got := b.Status(); got.State != protocol.WebUIReady || got.Version != "1.0.0.1" || !strings.Contains(got.Error, "1.1.0.0") {
			t.Fatalf("status %+v", got)
		}
		if !strings.Contains(get(b, "/"), "1.0.0.1") {
			t.Fatal("the fitting web app is gone")
		}
		// It comes later.
		later := build("1.1.0.0")
		none.mu.Lock()
		none.app, none.err, none.files = later.app, nil, later.files
		none.mu.Unlock()
		time.Sleep(firstRetry + time.Second)
		synctest.Wait()
		if got := b.Status(); got != (protocol.WebUIStatus{State: protocol.WebUIReady, Version: "1.1.0.0"}) {
			t.Fatalf("status %+v", got)
		}
		b.Turn(false)

		// One of a protocol that the daemon does not speak any more is not served.
		data, err := os.ReadFile(a.record())
		if err != nil {
			t.Fatal(err)
		}
		old := strings.Replace(string(data), fmt.Sprintf(`"protocol": %d`, protocol.ProtocolVersion), fmt.Sprintf(`"protocol": %d`, protocol.MinProtocolVersion-1), 1)
		if old == string(data) {
			t.Fatalf("no protocol in %s", data)
		}
		if err := os.WriteFile(a.record(), []byte(old), 0o600); err != nil {
			t.Fatal(err)
		}
		c := newTest(t, home, "1.2.0.0", &release{err: backendrelease.ErrNoWebApp})
		c.Turn(true)
		synctest.Wait()
		if got := c.Status(); c.Handler() != nil || got.State != protocol.WebUIMissing || got.Error == "" {
			t.Fatalf("status %+v", got)
		}
		c.Turn(false)
	})
}

func TestTriesAgainAfterAnError(t *testing.T) {
	home := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		r := build("1.0.0.1")
		r.err = errors.New("no network")
		a := newTest(t, home, "1.0.0.1", r)
		a.Turn(true)
		synctest.Wait()
		if got := a.Status(); got.State != protocol.WebUIFailed || got.Error != "no network" {
			t.Fatalf("status %+v", got)
		}
		r.mu.Lock()
		r.err = nil
		r.files["../outside"] = "x"
		r.mu.Unlock()
		time.Sleep(firstRetry + time.Second)
		synctest.Wait()
		if got := a.Status(); got.State != protocol.WebUIFailed || !strings.Contains(got.Error, "unexpected path") && !strings.Contains(got.Error, "insecure") {
			t.Fatalf("status %+v", got)
		}
		if _, err := os.Stat(filepath.Join(home, "outside")); err == nil {
			t.Fatal("wrote outside the folder")
		}
		r.mu.Lock()
		delete(r.files, "../outside")
		r.mu.Unlock()
		time.Sleep(2*firstRetry + time.Second)
		synctest.Wait()
		if got := a.Status(); got.State != protocol.WebUIReady || got.Error != "" {
			t.Fatalf("status %+v", got)
		}
		a.Turn(false)
	})
}

func TestDevelopmentBuildSaysSo(t *testing.T) {
	a := New(t.TempDir(), "", slog.New(slog.DiscardHandler))
	a.Turn(true)
	defer a.Turn(false)
	for range 100 {
		if a.Status().State == protocol.WebUIMissing {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := a.Status(); got.State != protocol.WebUIMissing || !strings.Contains(got.Error, "development build") {
		t.Fatalf("status %+v", got)
	}
}
