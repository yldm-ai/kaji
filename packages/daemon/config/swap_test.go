//go:build !js

package config

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

var swapNames = []string{"kaji.db-wal", "kaji.db", "config.yaml", "secrets.key", "agent-sessions", "bots"}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// killed runs SwapData in a process that ends after steps moves.
func killed(t *testing.T, home, from string, steps int) {
	t.Helper()
	type end struct{}
	defer func() {
		rename = os.Rename
		if v := recover(); v != nil && v != (end{}) {
			panic(v)
		}
	}()
	rename = func(from, to string) error {
		if steps == 0 {
			panic(end{})
		}
		if err := os.Rename(from, to); err != nil {
			return err
		}
		steps--
		return nil
	}
	_ = SwapData(home, from, filepath.Join(home, "backups", "before"), swapNames)
}

// contents are the files in dir that a swap replaces.
func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, name := range swapNames {
		must(t, filepath.WalkDir(filepath.Join(dir, name), func(p string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) || err == nil && d.IsDir() {
				return nil
			}
			if err != nil {
				return err
			}
			b, err := os.ReadFile(p)
			rel, _ := filepath.Rel(dir, p)
			out[rel] = string(b)
			return err
		}))
	}
	return out
}

// The computer may lose its power at any moment of a swap. The next start has the data from before it, all of it.
func TestSwapDataCutShort(t *testing.T) {
	put := func(dir, name, text string) {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700))
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
	}
	for steps := range 10 {
		home, from := t.TempDir(), t.TempDir()
		for _, name := range []string{"kaji.db", "config.yaml", "secrets.key", "bots/ada/SOUL.md"} {
			put(home, name, "# own")
		}
		for _, name := range []string{"kaji.db", "config.yaml", "agent-sessions/x.jsonl", "secrets.key"} {
			put(from, name, "# new")
		}
		own, fresh := contents(t, home), contents(t, from)
		must(t, os.Mkdir(filepath.Join(home, "backups"), 0o700))
		killed(t, home, from, steps)
		// An older daemon that started meanwhile writes settings where there are none.
		if _, err := os.Lstat(filepath.Join(home, "config.yaml")); errors.Is(err, fs.ErrNotExist) {
			put(home, "config.yaml", "default")
		}
		if err := recoverSwap(home); err != nil {
			t.Fatalf("after %d moves: %v", steps, err)
		}
		if steps == 9 {
			if got := contents(t, home); !maps.Equal(got, fresh) {
				t.Fatalf("a finished swap left %v", got)
			}
			continue
		}
		if got := contents(t, home); !maps.Equal(got, own) {
			t.Fatalf("after %d moves the home has %v", steps, got)
		}
		if got := contents(t, from); !maps.Equal(got, fresh) {
			t.Fatalf("after %d moves the other data is %v", steps, got)
		}
		if left, _ := os.ReadDir(filepath.Join(home, "backups")); len(left) > 0 {
			t.Fatalf("after %d moves the backups still have %v", steps, left)
		}
	}
}
