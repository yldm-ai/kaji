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
	want := []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".opencode", "bin"), filepath.Join(home, ".bun", "bin")}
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

func TestAugmentIncludesNodeVersionManagers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("NVM_DIR", "")
	t.Setenv("FNM_DIR", "")
	t.Setenv("MISE_DATA_DIR", "")
	t.Setenv("ASDF_DATA_DIR", "")
	t.Setenv("NODENV_ROOT", "")
	t.Setenv("PNPM_HOME", "")
	t.Setenv("N_PREFIX", "")

	// nvm with lts/* -> lts/jod -> v22.14.0 (while v24.0.0 is also installed, default alias wins).
	for _, dir := range []string{
		filepath.Join(home, ".nvm", "versions", "node", "v22.14.0", "bin"),
		filepath.Join(home, ".nvm", "versions", "node", "v24.0.0", "bin"),
		filepath.Join(home, ".nvm", "alias", "lts"),
		filepath.Join(home, ".local", "share", "fnm", "node-versions", "v20.11.0", "installation", "bin"),
		filepath.Join(home, ".local", "share", "fnm", "node-versions", "v22.12.0", "installation", "bin"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".nvm", "alias", "default"), []byte("lts/*\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".nvm", "alias", "lts", "*"), []byte("lts/jod\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".nvm", "alias", "lts", "jod"), []byte("22\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Fake Homebrew opt directory with keg-only node@20 and node@22.
	brewOpt := t.TempDir()
	for _, name := range []string{"node@20", "node@22"} {
		if err := os.MkdirAll(filepath.Join(brewOpt, name, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prevBrew := homebrewOptRoots
	homebrewOptRoots = []string{brewOpt}
	t.Cleanup(func() { homebrewOptRoots = prevBrew })

	t.Setenv("PATH", t.TempDir())
	if err := Augment(); err != nil {
		t.Fatal(err)
	}
	got := filepath.SplitList(os.Getenv("PATH"))
	want := []string{
		filepath.Join(home, ".local", "share", "mise", "shims"),
		filepath.Join(home, ".asdf", "shims"),
		filepath.Join(home, ".nodenv", "shims"),
		filepath.Join(home, ".nvm", "versions", "node", "v22.14.0", "bin"),
		filepath.Join(home, ".local", "share", "fnm", "node-versions", "v22.12.0", "installation", "bin"),
	}
	if runtime.GOOS != "windows" {
		want = append(want, filepath.Join(brewOpt, "node@22", "bin"), filepath.Join(brewOpt, "node@20", "bin"))
	}
	for _, dir := range want {
		if !slices.Contains(got, dir) {
			t.Errorf("%s missing in %v", dir, got)
		}
	}
	if runtime.GOOS != "windows" {
		i22 := slices.Index(got, filepath.Join(brewOpt, "node@22", "bin"))
		i20 := slices.Index(got, filepath.Join(brewOpt, "node@20", "bin"))
		if i22 < 0 || i20 < 0 || i22 > i20 {
			t.Errorf("node@22 (%d) should precede node@20 (%d)", i22, i20)
		}
	}
}

func TestResolveNVMBinFallbackWithoutAlias(t *testing.T) {
	home := t.TempDir()
	t.Setenv("NVM_DIR", "")
	for _, v := range []string{"v18.20.0", "v22.14.0", "v20.19.0"} {
		if err := os.MkdirAll(filepath.Join(home, ".nvm", "versions", "node", v, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	want := filepath.Join(home, ".nvm", "versions", "node", "v22.14.0", "bin")
	if got := resolveNVMBin(home); got != want {
		t.Errorf("resolveNVMBin = %q, want %q", got, want)
	}
}
