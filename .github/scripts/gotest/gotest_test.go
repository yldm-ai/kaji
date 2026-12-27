package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestComputeCaps(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		cpus     int
		memBytes uint64
		overP    int
		overPar  int
		want     Caps
	}{
		{
			name:     "4 cores 16GiB",
			cpus:     4,
			memBytes: 16 << 30,
			want:     Caps{Packages: 4, Parallel: 4},
		},
		{
			name:     "16 cores 64GiB capped",
			cpus:     16,
			memBytes: 64 << 30,
			want:     Caps{Packages: 8, Parallel: 4},
		},
		{
			name:     "8 cores 4GiB memory-constrained",
			cpus:     8,
			memBytes: 4 << 30,
			want:     Caps{Packages: 2, Parallel: 4},
		},
		{
			name:     "2 cores 1GiB floor",
			cpus:     2,
			memBytes: 1 << 30,
			want:     Caps{Packages: 1, Parallel: 2},
		},
		{
			name:     "explicit overrides win",
			cpus:     4,
			memBytes: 4 << 30,
			overP:    6,
			overPar:  3,
			want:     Caps{Packages: 6, Parallel: 3},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ComputeCaps(tc.cpus, tc.memBytes, tc.overP, tc.overPar)
			if got != tc.want {
				t.Errorf("ComputeCaps(%d, %d, %d, %d) = %+v, want %+v",
					tc.cpus, tc.memBytes, tc.overP, tc.overPar, got, tc.want)
			}
		})
	}
}

func TestParseProcMemAvailable(t *testing.T) {
	t.Parallel()
	sample := "MemTotal:       16384000 kB\nMemFree:         4000000 kB\nMemAvailable:   12000000 kB\n"
	if got, want := parseProcMemAvailable(sample), uint64(12000000)*1024; got != want {
		t.Fatalf("got %d, want %d", got, want)
	}
}

func TestCgroupV2Room(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	leaf := filepath.Join(root, "user.slice", "kaji.service")
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	self := filepath.Join(t.TempDir(), "cgroup")
	if err := os.WriteFile(self, []byte("0::/user.slice/kaji.service\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(leaf, "memory.high"), []byte("8589934592\n"), 0o600); err != nil { // 8 GiB
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(leaf, "memory.current"), []byte("3221225472\n"), 0o600); err != nil { // 3 GiB
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(leaf, "memory.stat"), []byte("inactive_file 1073741824\n"), 0o600); err != nil { // 1 GiB reclaimable
		t.Fatal(err)
	}
	// Effective usage = 3 GiB - 1 GiB = 2 GiB; remaining = 8 GiB - 2 GiB = 6 GiB.
	const want = 6 << 30
	if got := cgroupV2Room(self, root); got != want {
		t.Fatalf("cgroupV2Room = %d, want %d", got, want)
	}
}

func TestSelectAffected(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	mkPkg := func(imp, relDir, modRel string, imports, testImports, xTestImports []string) PackageInfo {
		return PackageInfo{
			ImportPath:   imp,
			Dir:          filepath.Join(repo, filepath.FromSlash(relDir)),
			Imports:      imports,
			TestImports:  testImports,
			XTestImports: xTestImports,
			Module: &struct {
				Path string `json:"Path"`
				Dir  string `json:"Dir"`
			}{
				Path: "github.com/yldm-ai/kaji/" + modRel,
				Dir:  filepath.Join(repo, filepath.FromSlash(modRel)),
			},
		}
	}

	pkgs := []PackageInfo{
		mkPkg("github.com/yldm-ai/kaji/packages/protocol", "packages/protocol", "packages/protocol", nil, nil, nil),
		mkPkg("github.com/yldm-ai/kaji/packages/client", "packages/client", "packages/client",
			[]string{"github.com/yldm-ai/kaji/packages/protocol"}, nil,
			[]string{"github.com/yldm-ai/kaji/packages/daemon/server"}),
		mkPkg("github.com/yldm-ai/kaji/packages/daemon/git", "packages/daemon/git", "packages/daemon",
			[]string{"github.com/yldm-ai/kaji/packages/protocol"}, nil, nil),
		mkPkg("github.com/yldm-ai/kaji/packages/daemon/server", "packages/daemon/server", "packages/daemon",
			[]string{"github.com/yldm-ai/kaji/packages/daemon/git"}, nil, nil),
		mkPkg("github.com/yldm-ai/kaji/packages/daemon/devrelease", "packages/daemon/devrelease", "packages/daemon",
			nil, nil, nil),
		mkPkg("github.com/yldm-ai/kaji/packages/daemon/rollout", "packages/daemon/rollout", "packages/daemon",
			[]string{"github.com/yldm-ai/kaji/packages/daemon/devrelease"}, nil, nil),
		mkPkg("github.com/yldm-ai/kaji/apps/cli", "apps/cli", "apps/cli",
			[]string{"github.com/yldm-ai/kaji/packages/client"}, nil, nil),
	}

	t.Run("docs only selects nothing", func(t *testing.T) {
		t.Parallel()
		sel := SelectAffected(repo, pkgs, []string{"README.md", ".agents/notes/note.md", "docs/guide.md", "apps/site/index.ts"})
		if sel.All || len(sel.Packages) != 0 {
			t.Fatalf("got %+v, want empty", sel)
		}
	})

	t.Run("leaf package propagates through reverse and xtest imports", func(t *testing.T) {
		t.Parallel()
		sel := SelectAffected(repo, pkgs, []string{"packages/daemon/git/testdata/fixture.txt"})
		want := []string{
			"github.com/yldm-ai/kaji/apps/cli",
			"github.com/yldm-ai/kaji/packages/client",
			"github.com/yldm-ai/kaji/packages/daemon/git",
			"github.com/yldm-ai/kaji/packages/daemon/server",
		}
		if !reflect.DeepEqual(sel.Packages, want) {
			t.Fatalf("got %v, want %v", sel.Packages, want)
		}
	})

	t.Run("test-only edit stays within its own package", func(t *testing.T) {
		t.Parallel()
		sel := SelectAffected(repo, pkgs, []string{"packages/daemon/git/merge_state_test.go"})
		want := []string{"github.com/yldm-ai/kaji/packages/daemon/git"}
		if !reflect.DeepEqual(sel.Packages, want) {
			t.Fatalf("got %v, want %v", sel.Packages, want)
		}
	})

	t.Run("scripts trigger devrelease and rollout", func(t *testing.T) {
		t.Parallel()
		sel := SelectAffected(repo, pkgs, []string{".github/scripts/dev-version.sh"})
		want := []string{
			"github.com/yldm-ai/kaji/packages/daemon/devrelease",
			"github.com/yldm-ai/kaji/packages/daemon/rollout",
		}
		if !reflect.DeepEqual(sel.Packages, want) {
			t.Fatalf("got %v, want %v", sel.Packages, want)
		}
	})

	t.Run("gotest helper edits do not trigger unrelated backend packages", func(t *testing.T) {
		t.Parallel()
		sel := SelectAffected(repo, pkgs, []string{".github/scripts/gotest/main.go"})
		if sel.All || len(sel.Packages) != 0 {
			t.Fatalf("got %+v, want empty", sel)
		}
	})

	t.Run("go.work selects everything", func(t *testing.T) {
		t.Parallel()
		sel := SelectAffected(repo, pkgs, []string{"go.work"})
		if !sel.All || len(sel.Packages) != len(pkgs) {
			t.Fatalf("got all=%v count=%d, want all=true count=%d", sel.All, len(sel.Packages), len(pkgs))
		}
	})

	t.Run("module go.mod affects module and its reverse importers", func(t *testing.T) {
		t.Parallel()
		sel := SelectAffected(repo, pkgs, []string{"packages/client/go.mod"})
		want := []string{
			"github.com/yldm-ai/kaji/apps/cli",
			"github.com/yldm-ai/kaji/packages/client",
		}
		if !reflect.DeepEqual(sel.Packages, want) {
			t.Fatalf("got %v, want %v", sel.Packages, want)
		}
	})
}

func TestResolveSharedGoCache(t *testing.T) {
	t.Parallel()
	repo := filepath.Join(t.TempDir(), "wt-a")
	outside := filepath.Join(t.TempDir(), "shared-go-build")
	if got := resolveSharedGoCache(repo, outside); got != outside {
		t.Fatalf("outside cache changed: got %q, want %q", got, outside)
	}
	inside := filepath.Join(repo, ".cache", "go-build")
	if got := resolveSharedGoCache(repo, inside); got == inside {
		t.Fatalf("worktree-local cache was not redirected to shared cache: %q", got)
	}
	if got := resolveSharedGoCache(repo, "off"); got != "off" {
		t.Fatalf("off was not preserved: %q", got)
	}
}

func TestBuildGoTestArgs(t *testing.T) {
	t.Parallel()
	got := BuildGoTestArgs(Caps{Packages: 3, Parallel: 4}, "15m", true, []string{"-count=1", "-p=2"}, []string{"./packages/protocol/..."})
	want := []string{"test", "-trimpath", "-parallel=4", "-timeout", "15m", "-json", "-count=1", "-p=2", "./packages/protocol/..."}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestParseProfile(t *testing.T) {
	t.Parallel()
	input := strings.Join([]string{
		`{"Action":"pass","Package":"github.com/yldm-ai/kaji/packages/a","Test":"TestFast","Elapsed":0.1}`,
		`{"Action":"pass","Package":"github.com/yldm-ai/kaji/packages/a","Test":"TestSlow","Elapsed":4.2}`,
		`{"Action":"pass","Package":"github.com/yldm-ai/kaji/packages/a","Test":"TestSlow/sub","Elapsed":2.0}`,
		`{"Action":"pass","Package":"github.com/yldm-ai/kaji/packages/a","Elapsed":4.5}`,
		`{"Action":"output","Package":"github.com/yldm-ai/kaji/packages/b","Output":"ok  \tgithub.com/yldm-ai/kaji/packages/b\t(cached)\n"}`,
		`{"Action":"pass","Package":"github.com/yldm-ai/kaji/packages/b","Elapsed":0.0}`,
	}, "\n")
	rep := ParseProfile(strings.NewReader(input), nil)
	if rep.Passed != 2 || rep.Cached != 1 || len(rep.Packages) != 2 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if rep.Packages[0].Package != "github.com/yldm-ai/kaji/packages/a" || rep.Packages[0].TestCount != 2 {
		t.Fatalf("unexpected top package: %+v", rep.Packages[0])
	}
	if len(rep.Tests) != 2 || rep.Tests[0].Test != "TestSlow" {
		t.Fatalf("unexpected tests: %+v", rep.Tests)
	}
	var out bytes.Buffer
	WriteProfileSummary(&out, rep, 5, "github.com/yldm-ai/kaji/")
	if !strings.Contains(out.String(), "packages/a :: TestSlow") || !strings.Contains(out.String(), "[cached]") {
		t.Fatalf("unexpected summary:\n%s", out.String())
	}
}
