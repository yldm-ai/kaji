//go:build !js

package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// withStdin runs fn with text as the command's standard input.
func withStdin(t *testing.T, text string, fn func()) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = in
	defer func() {
		os.Stdin = old
		_ = in.Close()
	}()
	fn()
}

// stderrOf returns what fn writes to standard error.
func stderrOf(t *testing.T, fn func()) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stderr")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = out
	defer func() {
		os.Stderr = old
		_ = out.Close()
	}()
	fn()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCLIProviderConfigureAndVerify(t *testing.T) {
	f := newConversationFixture(t)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			http.Error(w, `{"error":{"message":"bad key"}}`, http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"data":[{"id":"first"},{"id":"second"}]}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"KAJI_OK\"}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(service.Close)
	url := service.URL + "/v1"
	conf := func() protocol.ProviderUserConf {
		t.Helper()
		cfg, err := f.cl.GetDaemonConfig(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Providers["kaji"]
	}
	options := func() map[string]any { return conf().Options }

	var out struct {
		Status string `json:"status"`
		Models int    `json:"models"`
	}
	withStdin(t, "test-key\n", func() { f.ok(&out, "provider", "configure", "kaji", "--url", url, "--key") })
	if out.Status != string(protocol.ProviderStatusReady) || out.Models != 2 || options()[protocol.KajiAgentOptionBaseURL] != url {
		t.Fatalf("configure = %+v, options %v", out, options())
	}
	f.ok(nil, "provider", "verify", "kaji/first")
	f.fails("does not offer that model", "provider", "verify", "kaji/nosuch")

	f.fails("unknown --api", "provider", "configure", "kaji", "--api", "nosuch")
	f.fails("unknown --service", "provider", "configure", "kaji", "--service", "nosuch")
	f.fails("--service or --url", "provider", "configure", "kaji", "--service", "ollama", "--url", url)
	f.fails("--url must start", "provider", "configure", "kaji", "--url", "ftp://x")
	f.fails("NSGo Bot", "provider", "configure", "kaji", "--address", "bot.example.com")
	f.fails("no service to configure", "provider", "configure", "claude", "--url", url)
	if options()[protocol.KajiAgentOptionBaseURL] != url {
		t.Fatalf("a refused change was stored: %v", options())
	}

	// The key belongs to the service it was entered for, so another one must not receive it.
	leaked := make(chan string, 16)
	stranger := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth := r.Header.Get("Authorization"); auth == "Bearer test-key" {
			leaked <- auth
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"local"}]}`)
	}))
	t.Cleanup(stranger.Close)
	f.ok(&out, "provider", "configure", "kaji", "--url", stranger.URL+"/v1")
	if len(leaked) != 0 || out.Models != 1 {
		t.Fatalf("the new service got the old key %d times; configure = %+v", len(leaked), out)
	}

	// A service by its name brings its address and API. Whether LM Studio runs on this computer does not matter.
	_, _ = runCLI(t, "--host", f.d.Addr(), "provider", "configure", "kaji", "--service", "lmstudio")
	if named, _ := protocol.ModelServiceByID("lmstudio"); options()[protocol.KajiAgentOptionBaseURL] != named.BaseURL || options()[protocol.KajiAgentOptionAPI] != named.API {
		t.Fatalf("--service lmstudio stored %v", options())
	}

	f.ok(&out, "provider", "configure", "kaji", "--remove-key", "--url", "")
	if _, ok := options()[protocol.KajiAgentOptionBaseURL]; ok || out.Status == string(protocol.ProviderStatusReady) {
		t.Fatalf("unconfigured: %+v, options %v", out, options())
	}
	f.fails("is not usable", "provider", "verify", "kaji")
	f.fails("built-in demo agent", "provider", "verify", "demo")

	withStdin(t, "test-key\n", func() { f.ok(nil, "provider", "configure", "kaji", "--url", url, "--key") })
	withStdin(t, "X-Team: secret-team\nx-org: secret-org\n", func() { f.ok(nil, "provider", "configure", "kaji", "--headers") })
	if got := fmt.Sprint(conf().HeaderNames); got != "[X-Org X-Team]" {
		t.Fatalf("saved headers = %s", got)
	}
	withStdin(t, "not a header\n", func() { f.fails("Name: value", "provider", "configure", "kaji", "--headers") })
	if text := stderrOf(t, func() { f.ok(nil, "provider", "configure", "kaji", "--url", stranger.URL+"/v1") }); !strings.Contains(text, "request headers were removed") {
		t.Fatalf("the removed headers were not mentioned: %q", text)
	}
	if got := conf().HeaderNames; len(got) != 0 {
		t.Fatalf("the new service gets the headers %v", got)
	}
	f.ok(nil, "provider", "configure", "kaji", "--remove-key", "--url", "")

	const removed = "saved API key was removed"
	if text := stderrOf(t, func() { f.ok(nil, "provider", "configure", "kaji", "--url", stranger.URL+"/v1") }); strings.Contains(text, removed) {
		t.Fatalf("there was no key to remove: %q", text)
	}
	withStdin(t, "test-key\n", func() { f.ok(nil, "provider", "configure", "kaji", "--url", url, "--key") })
	if text := stderrOf(t, func() { f.ok(nil, "provider", "configure", "kaji", "--url", stranger.URL+"/v1") }); !strings.Contains(text, removed) {
		t.Fatalf("the removed key was not mentioned: %q", text)
	}
}

func TestCLIAddsAnotherModelService(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"data":[{"id":"local"}]}`) }))
	t.Cleanup(service.Close)
	d := startCLIDaemon(t)
	runCLICapture(t, d.Addr(), "provider", "add", "kaji", "At home")
	runCLICapture(t, d.Addr(), "provider", "configure", "kaji-at-home", "--url", service.URL+"/v1")
	if out := runCLICapture(t, d.Addr(), "provider", "configure", "kaji-at-home"); !strings.Contains(out, service.URL+"/v1") {
		t.Errorf("the new service shows %q", out)
	}
	runCLICapture(t, d.Addr(), "provider", "add-model", "kaji-at-home", "hidden", "--name", "Hidden one")
	runCLICapture(t, d.Addr(), "provider", "refresh", "kaji-at-home")
	if out := runCLICapture(t, d.Addr(), "provider", "models", "kaji-at-home", "--thinking"); !strings.Contains(out, "Hidden one") || !strings.Contains(out, "local") || !strings.Contains(out, "high") {
		t.Errorf("the models are %q", out)
	}
	// models is what the command shows once the daemon read the service's list again, which it does not do by itself in this test.
	models := func() string {
		runCLICapture(t, d.Addr(), "provider", "refresh", "kaji-at-home")
		return runCLICapture(t, d.Addr(), "-o", "table", "provider", "models", "kaji-at-home")
	}
	runCLICapture(t, d.Addr(), "provider", "set-model", "kaji-at-home", "local", "--context", "64000", "--input", "0.5", "--output", "2")
	if out := models(); !strings.Contains(out, "64000") || !strings.Contains(out, "$0.5") || !strings.Contains(out, "$2") {
		t.Errorf("the price is not among %q", out)
	}
	for _, args := range [][]string{{"kaji-at-home", "local"}, {"kaji-at-home", "local", "--input", "1"}, {"kaji-at-home", "local", "--input", "-1", "--output", "1"}, {"claude", "opus", "--input", "1", "--output", "1"}} {
		if err := runCLIError(d.Addr(), append([]string{"provider", "set-model"}, args...)...); err == nil {
			t.Errorf("set-model %v was accepted", args)
		}
	}
	runCLICapture(t, d.Addr(), "provider", "set-model", "kaji-at-home", "local", "--reset")
	if out := models(); !strings.Contains(out, "local") || strings.Contains(out, "64000") || strings.Contains(out, "$") {
		t.Errorf("the forgotten price is still among %q", out)
	}
	runCLICapture(t, d.Addr(), "provider", "set-model", "kaji-at-home", "local", "--pictures", "no")
	runCLICapture(t, d.Addr(), "provider", "set-model", "kaji-at-home", "hidden", "--pictures", "yes", "--describe-pictures")
	if out := runCLICapture(t, d.Addr(), "provider", "models", "kaji-at-home"); !strings.Contains(out, "PICTURES") || !strings.Contains(out, "yes") || !strings.Contains(out, "no") {
		t.Errorf("which models see pictures is not among %q", out)
	}
	if err := runCLIError(d.Addr(), "provider", "set-model", "kaji-at-home", "local", "--pictures", "maybe"); err == nil {
		t.Error("an unknown answer about pictures was accepted")
	}
	if out := runCLICapture(t, d.Addr(), "-o", "table", "provider", "web", "kaji-at-home"); !strings.Contains(out, "search none, reads public pages only") {
		t.Errorf("web before it is set up is %q", out)
	}
	withStdin(t, "search-key\n", func() {
		runCLICapture(t, d.Addr(), "provider", "web", "kaji-at-home", "--search", "brave", "--key")
	})
	if out := runCLICapture(t, d.Addr(), "-o", "table", "provider", "web", "kaji-at-home", "--local-pages"); !strings.Contains(out, "search brave, reads public pages and those of the host's network") || strings.Contains(out, "search-key") {
		t.Errorf("web with a service is %q", out)
	}
	for _, args := range [][]string{{"kaji-at-home", "--search", "tavily"}, {"kaji-at-home", "--search", "searxng"}, {"kaji-at-home", "--search", "other"}, {"kaji-at-home", "--search-url", "https://search.example.com"}, {"claude", "--local-pages"}} {
		if err := runCLIError(d.Addr(), append([]string{"provider", "web"}, args...)...); err == nil {
			t.Errorf("web %v was accepted", args)
		}
	}
	if out := runCLICapture(t, d.Addr(), "-o", "table", "provider", "web", "kaji-at-home", "--search", "searxng", "--search-url", "https://search.example.com/"); !strings.Contains(out, "searxng at https://search.example.com, reads public pages and") {
		t.Errorf("web with an own service is %q", out)
	}
	runCLICapture(t, d.Addr(), "provider", "remove-model", "kaji-at-home", "hidden")
	if out := runCLICapture(t, d.Addr(), "provider", "models", "kaji-at-home"); strings.Contains(out, "Hidden one") {
		t.Errorf("the removed model is still there: %q", out)
	}
	if err := runCLIError(d.Addr(), "provider", "remove-model", "kaji-at-home", "local"); err == nil {
		t.Error("a model of the service itself was removed")
	}
	if out := runCLICapture(t, d.Addr(), "provider", "configure", "kaji"); strings.Contains(out, service.URL+"/v1") {
		t.Errorf("the first service changed too: %q", out)
	}
	if err := runCLIError(d.Addr(), "provider", "add", "gemini", "Work"); err == nil {
		t.Error("an agent with one account only took another")
	}
}
