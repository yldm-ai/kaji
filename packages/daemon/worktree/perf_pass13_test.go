//go:build !js

package worktree

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestPass13ProgressDetailCacheAndConcurrency(t *testing.T) {
	p := NewProgress("/tmp/wt", "feat/x")
	p.Apply(Event{Type: EventOutput, Index: 0, Command: "build", Chunk: "step 1\rstep 2\n"})
	d1 := p.Detail()
	if len(d1.Commands) != 1 || d1.Commands[0].Log != "step 2\n" {
		t.Fatalf("d1 = %+v", d1.Commands)
	}
	// Second Detail with no new output reuses cached Log.
	d2 := p.Detail()
	if d2.Commands[0].Log != "step 2\n" {
		t.Fatalf("d2 = %+v", d2.Commands)
	}
	// Concurrent Apply + Detail under -race.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 100 {
			p.Apply(Event{Type: EventOutput, Index: 0, Command: "build", Chunk: "a\rb\n"})
		}
	}()
	go func() {
		defer wg.Done()
		for range 100 {
			_ = p.Detail()
		}
	}()
	wg.Wait()
	d3 := p.Detail()
	if len(d3.Commands[0].Log) <= len("step 2\n") {
		t.Fatalf("expected updated log after Apply, got %q", d3.Commands[0].Log)
	}
}

func TestPass13SuggestSetupAndServiceEnv(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"demo"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pnpm-lock.yaml"), []byte("lockfileVersion: 9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd, err := SuggestSetup(dir, nil)
	if err != nil || cmd != "pnpm install --frozen-lockfile" {
		t.Fatalf("SuggestSetup = (%q, %v)", cmd, err)
	}

	env, err := ServiceEnv("web-app", "127.0.0.1", map[string]int{"web-app": 3000, "api": 8080})
	if err != nil {
		t.Fatalf("ServiceEnv err: %v", err)
	}
	if env["PASEO_PORT"] != "3000" || env["KAJI_SERVICE_API_PORT"] != "8080" || env["KAJI_SERVICE_WEB_APP_URL"] != "http://localhost:3000" {
		t.Fatalf("unexpected env: %+v", env)
	}
	if _, err := ServiceEnv("a-b", "127.0.0.1", map[string]int{"a-b": 1, "a_b": 2}); err == nil {
		t.Fatal("expected collision error")
	}
}
