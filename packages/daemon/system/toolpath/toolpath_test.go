//go:build !js

package toolpath

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestAugmentAddsTheFoldersOfInstallers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", t.TempDir())
	if err := Augment(); err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".opencode", "bin"), filepath.Join(home, ".bun", "bin"), filepath.Join(home, ".local", "share", "mise", "shims"), filepath.Join(home, ".asdf", "shims")}
	if runtime.GOOS != "windows" {
		want = append(want, "/opt/homebrew/bin", "/usr/local/bin")
	}
	got := filepath.SplitList(os.Getenv("PATH"))
	for _, dir := range want {
		if !slices.Contains(got, dir) {
			t.Errorf("%s is missing in %v", dir, got)
		}
	}
}

func TestExtendKeepsTheOrder(t *testing.T) {
	list := func(dirs ...string) string { return strings.Join(dirs, string(os.PathListSeparator)) }
	a, b, c := filepath.FromSlash("/a"), filepath.FromSlash("/b"), filepath.FromSlash("/c")
	for _, tc := range []struct{ path, want string }{
		{list(c, a), list(c, a, b)},
		{list(c, a+string(filepath.Separator)), list(c, a+string(filepath.Separator), b)},
		{list(a, b), list(a, b)},
		{"", list(a, b)},
	} {
		if got := extend(tc.path, []string{a, b}); got != tc.want {
			t.Errorf("extend(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestAugmentFindsAProgramInstalledLater(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake programs are shell scripts")
	}
	home, system := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", system)
	install := func(dir, name string) string {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return file
	}
	for range 2 {
		if err := Augment(); err != nil {
			t.Fatal(err)
		}
	}
	local := filepath.Join(home, ".local", "bin")
	if n := strings.Count(os.Getenv("PATH"), local); n != 1 {
		t.Errorf("%s is %d times in %s", local, n, os.Getenv("PATH"))
	}
	want := install(local, "kaji-test-agent")
	if got, err := exec.LookPath("kaji-test-agent"); err != nil || got != want {
		t.Errorf("found %q, %v; want %q", got, err, want)
	}
	// The PATH the daemon was given wins.
	want = install(system, "kaji-test-agent")
	if got, err := exec.LookPath("kaji-test-agent"); err != nil || got != want {
		t.Errorf("found %q, %v; want %q", got, err, want)
	}
}

// Codex from npm is a script that `env` runs with node, which a version manager may be the only one to have.
func TestAProgramFindsItsInterpreterInTheShims(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake programs are shell scripts")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	for name, script := range map[string]string{
		".npm-global/bin/kaji-test-agent":        "#!/usr/bin/env kaji-test-node\n",
		".local/share/mise/shims/kaji-test-node": "#!/bin/sh\necho ran\n",
	} {
		file := filepath.Join(home, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := Augment(); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("kaji-test-agent").CombinedOutput(); err != nil || string(out) != "ran\n" {
		t.Fatalf("the agent said %q, %v", out, err)
	}
}
