//go:build !js

package providers

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// minimalSystemDir returns a directory containing only `sh` and `env` (no `node`),
// so tests can construct a hermetic PATH regardless of whether /usr/bin/node exists.
func minimalSystemDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shebang tests require Unix")
	}
	sys := t.TempDir()
	for _, name := range []string{"sh", "env"} {
		src, err := exec.LookPath(name)
		if err != nil {
			t.Fatalf("locate %s: %v", name, err)
		}
		if err := os.Symlink(src, filepath.Join(sys, name)); err != nil {
			t.Fatalf("symlink %s: %v", name, err)
		}
	}
	return sys
}

// writeFakeNode writes a tiny fake `node` executable that runs a codex helper process when invoked on a script.
func writeFakeNode(t *testing.T, path, helper string) {
	t.Helper()
	// A real `#!/usr/bin/env node` invocation passes `<script> <args...>`. Shift the script path off and act as Codex CLI.
	writeScript(t, path, "#!/bin/sh\nshift\ncase $1 in\n--version) echo codex-cli 0.180.0;;\ndebug) echo '{}';;\n*) exec '"+helper+"' \"$@\";;\nesac\n")
}

func TestShebangParsing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shebang tests require Unix")
	}
	dir := t.TempDir()
	cases := []struct {
		name       string
		content    string
		wantInterp string
		wantIsPath bool
		wantOK     bool
	}{
		{
			name:       "env-node",
			content:    "#!/usr/bin/env node\nconsole.log('hi')\n",
			wantInterp: "node",
			wantIsPath: false,
			wantOK:     true,
		},
		{
			name:       "env-split-flags",
			content:    "#!/usr/bin/env -S node --no-warnings\n",
			wantInterp: "node",
			wantIsPath: false,
			wantOK:     true,
		},
		{
			name:       "env-var-prefix",
			content:    "#!/usr/bin/env NODE_ENV=production node\n",
			wantInterp: "node",
			wantIsPath: false,
			wantOK:     true,
		},
		{
			name:       "direct-abs-path",
			content:    "#!/opt/homebrew/opt/node@22/bin/node\n",
			wantInterp: "/opt/homebrew/opt/node@22/bin/node",
			wantIsPath: true,
			wantOK:     true,
		},
		{
			name:       "native-binary",
			content:    "\x7fELF\x02\x01\x01\x00binary",
			wantInterp: "",
			wantIsPath: false,
			wantOK:     false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(dir, tc.name)
			writeScript(t, p, tc.content)
			interp, isPath, ok := readShebang(p).interp, readShebang(p).isPath, readShebang(p).ok
			if interp != tc.wantInterp || isPath != tc.wantIsPath || ok != tc.wantOK {
				t.Fatalf("readShebang(%q) = (%q, %v, %v), want (%q, %v, %v)", tc.name, interp, isPath, ok, tc.wantInterp, tc.wantIsPath, tc.wantOK)
			}
		})
	}
}

func TestCodexSnapshotUnavailableWhenNodeMissing(t *testing.T) {
	dir := useEveryAPI(t, true)
	sys := minimalSystemDir(t)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+sys)

	writeScript(t, filepath.Join(dir, "codex"), "#!/usr/bin/env node\n")

	r := everyAPIRegistry(t, nil)

	// Verify both direct Snapshot() and cached Snapshots() mark codex and everyapi-codex unavailable with an actionable node error.
	snaps := r.Snapshots(context.Background())
	byID := make(map[string]protocol.ProviderSnapshotEntry, len(snaps))
	for _, s := range snaps {
		byID[s.Provider] = s
	}
	for _, id := range []string{"codex", protocol.EveryAPICodexProviderID} {
		s, ok := byID[id]
		if !ok {
			t.Fatalf("%s missing from Snapshots()", id)
		}
		if s.Status != protocol.ProviderStatusUnavailable {
			t.Fatalf("%s status = %q, want unavailable", id, s.Status)
		}
		if !strings.Contains(s.Error, "node") {
			t.Fatalf("%s error = %q, want mention of node", id, s.Error)
		}
	}

	// Installing node on PATH should immediately make both providers ready without stale unavailable caching.
	helper := writeHelperWrapper(t, "codex-catalog")
	writeFakeNode(t, filepath.Join(dir, "node"), helper)

	snaps = r.Snapshots(context.Background())
	for _, s := range snaps {
		byID[s.Provider] = s
	}
	for _, id := range []string{"codex", protocol.EveryAPICodexProviderID} {
		s := byID[id]
		if s.Status != protocol.ProviderStatusReady {
			t.Fatalf("after installing node: %s status = %q (error: %q), want ready", id, s.Status, s.Error)
		}
		if s.Error != "" {
			t.Fatalf("after installing node: %s error = %q, want empty", id, s.Error)
		}
	}
}

func TestCodexBinaryPathFindsCompanionNode(t *testing.T) {
	dir := useEveryAPI(t, true)
	sys := minimalSystemDir(t)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+sys)

	// Put both codex (#!/usr/bin/env node) and node in an isolated directory NOT on PATH (e.g. an nvm version folder configured via binary_path).
	isolated := t.TempDir()
	codexBin := filepath.Join(isolated, "codex")
	writeScript(t, codexBin, "#!/usr/bin/env node\n")
	helper := writeHelperWrapper(t, "codex-catalog")
	writeFakeNode(t, filepath.Join(isolated, "node"), helper)

	r := everyAPIRegistry(t, map[string]protocol.ProviderUserConf{
		"codex": {BinaryPath: codexBin},
	})

	// Both codex and everyapi-codex should report ready.
	for _, id := range []string{"codex", protocol.EveryAPICodexProviderID} {
		snap := everyAPISnapshot(t, r, id)
		if snap.Status != protocol.ProviderStatusReady {
			t.Fatalf("%s status = %q (error: %q), want ready", id, snap.Status, snap.Error)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// readVersion must find companion node beside codex.
	ver := readVersion(ctx, codexBin, []string{"--version"})
	if !strings.HasPrefix(ver, "codex-cli ") {
		t.Fatalf("readVersion = %q, want codex-cli version", ver)
	}

	// Catalog probe on codex must succeed by adding isolated to PATH.
	codexProv, _ := r.Get("codex")
	pp := codexProv.(*profileProvider)
	cat, err := pp.base.(CatalogProvider).FetchCatalog(ctx, pp.launch)
	if err != nil {
		t.Fatalf("codex FetchCatalog failed: %v", err)
	}
	if len(cat.Models) == 0 {
		t.Fatal("codex FetchCatalog returned no models")
	}

	// EveryAPI Codex catalog probe must also succeed via ExtraPathDirs + RunEveryAPIShim.
	everyProv, _ := r.Get(protocol.EveryAPICodexProviderID)
	epp := everyProv.(*profileProvider)
	ecat, err := epp.base.(CatalogProvider).FetchCatalog(ctx, epp.launch)
	if err != nil {
		t.Fatalf("everyapi-codex FetchCatalog failed: %v", err)
	}
	if len(ecat.Models) == 0 {
		t.Fatal("everyapi-codex FetchCatalog returned no models")
	}
}

func TestSymlinkedNpmCodexFindsPrefixNode(t *testing.T) {
	dir := useEveryAPI(t, true)
	sys := minimalSystemDir(t)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+sys)

	// Simulate an npm prefix whose bin dir is NOT on PATH, with /dir/codex symlinked into its node_modules.
	prefix := t.TempDir()
	scriptPath := filepath.Join(prefix, "lib", "node_modules", "@openai", "codex", "bin", "codex.js")
	if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err != nil {
		t.Fatal(err)
	}
	writeScript(t, scriptPath, "#!/usr/bin/env node\n")

	prefixBin := filepath.Join(prefix, "bin")
	if err := os.MkdirAll(prefixBin, 0o755); err != nil {
		t.Fatal(err)
	}
	helper := writeHelperWrapper(t, "codex-catalog")
	writeFakeNode(t, filepath.Join(prefixBin, "node"), helper)

	linkPath := filepath.Join(dir, "codex")
	if err := os.Symlink(scriptPath, linkPath); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	r := everyAPIRegistry(t, nil)
	for _, id := range []string{"codex", protocol.EveryAPICodexProviderID} {
		snap := everyAPISnapshot(t, r, id)
		if snap.Status != protocol.ProviderStatusReady {
			t.Fatalf("%s status = %q (error: %q), want ready", id, snap.Status, snap.Error)
		}
	}

	ver := readVersion(ctx, linkPath, []string{"--version"})
	if !strings.HasPrefix(ver, "codex-cli ") {
		t.Fatalf("readVersion(symlink) = %q, want codex-cli version", ver)
	}

	// EveryAPI Codex launch should resolve the symlink's prefix bin dir in RunEveryAPIShim and succeed.
	everyProv, _ := r.Get(protocol.EveryAPICodexProviderID)
	epp := everyProv.(*profileProvider)
	ecat, err := epp.base.(CatalogProvider).FetchCatalog(ctx, epp.launch)
	if err != nil {
		t.Fatalf("everyapi-codex FetchCatalog with symlinked npm codex failed: %v", err)
	}
	if len(ecat.Models) == 0 {
		t.Fatal("everyapi-codex FetchCatalog returned no models")
	}
}

func TestEveryAPISkipsBrokenCodexForWorkingCodex(t *testing.T) {
	dir := useEveryAPI(t, true)
	sys := minimalSystemDir(t)
	brokenDir := t.TempDir()
	workingDir := t.TempDir()

	// brokenDir/codex comes first on PATH and needs node (which is missing); workingDir/codex is a working codex.
	writeScript(t, filepath.Join(brokenDir, "codex"), "#!/usr/bin/env node\n")
	helper := writeHelperWrapper(t, "codex-app-server")
	writeScript(t, filepath.Join(workingDir, "codex"), "#!/bin/sh\ncase $1 in\n--version) echo codex-cli 0.180.0;;\ndebug) echo '{}';;\n*) exec '"+helper+"' \"$@\";;\nesac\n")

	path := strings.Join([]string{dir, brokenDir, workingDir, sys}, string(os.PathListSeparator))
	t.Setenv("PATH", path)

	r := everyAPIRegistry(t, nil)
	snap := everyAPISnapshot(t, r, protocol.EveryAPICodexProviderID)
	if snap.Status != protocol.ProviderStatusReady {
		t.Fatalf("everyapi-codex status = %q (error: %q), want ready", snap.Status, snap.Error)
	}
	got, err := lookEveryAPIProgram("codex", path)
	if err != nil {
		t.Fatalf("lookEveryAPIProgram failed: %v", err)
	}
	want := filepath.Join(workingDir, "codex")
	if got != want {
		t.Fatalf("lookEveryAPIProgram = %q, want %q", got, want)
	}
}
