//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/gitbin"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/mod/modfile"
)

// newOrigin creates a repository shaped like Kaji's, whose desktop app needs a module nobody can get.
func newOrigin(t *testing.T) (dir string, run func(args ...string) string) {
	t.Helper()
	dir = t.TempDir()
	run = func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	for name, content := range map[string]string{
		"go.work":              "go 1.27\n\nuse (\n\t./apps/cli\n\t./apps/kaji\n)\n",
		"apps/cli/go.mod":      "module github.com/yldm-ai/kaji/apps/cli\n\ngo 1.27\n",
		"apps/cli/main.go":     "package main\n\nvar developmentRevision string\n\nfunc main() { println(developmentRevision) }\n",
		"apps/kaji/go.mod":     "module github.com/yldm-ai/kaji/apps/kaji\n\ngo 1.27\n\nrequire example.invalid/private v1.0.0\n",
		"apps/kaji/nsgo.yaml":  "name: Kaji\nversion: 0.2.0.0\n",
		"apps/kaji/private.go": "package kaji\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "--quiet", "--initial-branch=main")
	run("add", ".")
	run("commit", "--quiet", "-m", "one")
	run("tag", "v0.2.0.100")
	run("commit", "--quiet", "--allow-empty", "-m", "two")
	return dir, run
}

func TestSourceFollowsAndBuildsABranch(t *testing.T) {
	origin, run := newOrigin(t)
	// The service of a rollout may set it. The go command fails when it uses a directory that does not exist.
	t.Setenv("GOTMPDIR", filepath.Join(t.TempDir(), "none"))
	ctx := t.Context()
	s := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts")}
	head, err := s.Head(ctx)
	if err != nil || head != run("rev-parse", "HEAD") {
		t.Fatalf("head %q, %v", head, err)
	}
	if err := s.Fetch(ctx); err != nil {
		t.Fatal(err)
	}
	version, built, err := devrelease.BuildPlatforms(ctx, s.repo(), head, t.TempDir(), devrelease.PlatformBuild{Platforms: protocol.RolloutPlatforms, Procs: 2, MacKey: filepath.Join(t.TempDir(), devrelease.MacKeyFile)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(version, "0.2.0.") || !strings.Contains(version, "-dev.") || len(built) != len(protocol.RolloutPlatforms) {
		t.Fatalf("version %q, built %v", version, built)
	}
	for platform, bin := range built {
		if sum, err := devrelease.Digest(bin.Path); err != nil || sum != bin.SHA256 || bin.Size == 0 {
			t.Errorf("%s: %+v, %v", platform, bin, err)
		}
		// The hash above is that of the signed file.
		if runtime.GOOS == "darwin" && strings.HasPrefix(platform, "darwin/") {
			if out, err := exec.Command("/usr/bin/codesign", "--verify", "--strict", bin.Path).CombinedOutput(); err != nil {
				t.Errorf("%s has no valid signature: %v: %s", platform, err, out)
			}
		}
	}
	if out, err := exec.Command(built[hostPlatform].Path).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != head {
		t.Errorf("the build for this computer says %q, %v", out, err)
	}

	// It compiles, but it is no daemon, so it reaches no node.
	if _, err := s.Build(ctx, head); err == nil || !strings.Contains(err.Error(), "try out the build") {
		t.Fatalf("a build that does not start: %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(s.Dir, "builds")); len(left) != 0 {
		t.Fatalf("the bad build is still there: %v", left)
	}

	// A branch that was set back is followed too.
	run("reset", "--quiet", "--hard", "HEAD~1")
	if back, err := s.Head(ctx); err != nil || back == head {
		t.Fatalf("head %q, %v", back, err)
	}
	if err := s.Fetch(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := (Source{URL: origin, Branch: "nope", Dir: s.Dir}).Head(ctx); err == nil {
		t.Fatal("found a branch that does not exist")
	}
}

func TestCheckRunsTheTestsOfACommit(t *testing.T) {
	origin, run := newOrigin(t)
	t.Setenv("KAJI_HOME", "/the/real/home")
	// The service of a rollout may set it. The go command fails when it uses a directory that does not exist.
	t.Setenv("GOTMPDIR", filepath.Join(t.TempDir(), "none"))
	commit := func(name, content string) string {
		t.Helper()
		path := filepath.Join(origin, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
		run("add", ".")
		run("commit", "--quiet", "-m", name)
		return run("rev-parse", "HEAD")
	}
	commit("go.work", "go 1.27\n\nuse (\n\t./apps/cli\n\t./apps/kaji\n\t./packages/daemon\n)\n")
	commit("packages/daemon/go.mod", "module github.com/yldm-ai/kaji/packages/daemon\n\ngo 1.27\n")
	good := commit("packages/daemon/daemon_test.go", `package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAlone(t *testing.T) {
	if home, _ := os.UserHomeDir(); !strings.Contains(home, ".check-") || os.Getenv("KAJI_HOME") != "" {
		t.Fatalf("home %s, KAJI_HOME=%s", home, os.Getenv("KAJI_HOME"))
	}
	for _, name := range []string{"TMPDIR", "GOTMPDIR"} {
		if real, err := filepath.EvalSymlinks(os.Getenv(name)); err != nil || !strings.Contains(real, ".check-") {
			t.Fatalf("%s is %s, %v", name, real, err)
		}
	}
	if len(os.TempDir()) > 50 {
		t.Fatalf("%s is too long for sockets", os.TempDir())
	}
	if out, err := exec.Command("git", "commit", "--quiet", "--allow-empty", "-m", "a test may commit").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
`)
	broken := commit("apps/cli/main_test.go", "package main\n\nimport \"testing\"\n\nfunc TestBroken(t *testing.T) { t.Fatal(\"it is broken\") }\n")
	// It fails the first time only: the marker is outside of the clone.
	marker := filepath.Join(t.TempDir(), "ran")
	moody := commit("apps/cli/main_test.go", fmt.Sprintf("package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMoody(t *testing.T) {\n\tfmt.Println(\"some output\")\n\tif os.Mkdir(%q, 0o700) == nil {\n\t\tt.Fatal(\"it is moody\")\n\t}\n}\n", marker))
	suspicious := commit("apps/cli/main_test.go", "package main\n\nimport (\n\t\"fmt\"\n\t\"testing\"\n)\n\nfunc TestVet(t *testing.T) { fmt.Printf(\"%d\", \"text\") }\n")

	s := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts")}
	if _, err := s.Head(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(t.Context(), good); err != nil {
		t.Errorf("a good commit: %v", err)
	}
	if err := s.Check(t.Context(), broken); err == nil || !strings.Contains(err.Error(), "it is broken") || strings.Contains(err.Error(), "ok  \t") {
		t.Errorf("a failing test: %v", err)
	}
	// The desktop app is not tested here, and no test can depend on it unnoticed.
	run("checkout", "--quiet", "-B", "main", good)
	desktop := commit("apps/kaji/private.go", "package kaji\n\n// changed\n")
	reads := commit("apps/cli/main_test.go", "package main\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestReads(t *testing.T) {\n\tif _, err := os.Stat(\"../kaji/nsgo.yaml\"); err != nil {\n\t\tt.Fatal(err)\n\t}\n\tif _, err := os.Stat(\"../kaji/private.go\"); err != nil {\n\t\tt.Fatal(err)\n\t}\n}\n")
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	var logged string
	s.Log = func(format string, args ...any) { logged += fmt.Sprintf(format, args...) }
	if err := s.Check(t.Context(), desktop); err != nil || !strings.Contains(logged, "changes nothing") {
		t.Errorf("a commit that changes the desktop app only: %v, logged %q", err, logged)
	}
	logged = ""
	if err := s.Check(t.Context(), reads); err == nil || !strings.Contains(err.Error(), "private.go") || strings.Contains(logged, "changes nothing") {
		t.Errorf("a test that reads the desktop app: %v, logged %q", err, logged)
	}
	if err := s.Check(t.Context(), moody); err != nil || !strings.Contains(logged, "apps/cli failed once") || !strings.Contains(logged, ": --- FAIL: TestMoody") || !strings.Contains(logged, "it is moody") {
		t.Errorf("a test that fails once: %v, logged %q", err, logged)
	}
	if err := s.Check(t.Context(), suspicious); err == nil || !strings.Contains(err.Error(), "of wrong type") {
		t.Errorf("a finding of vet: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(s.Dir, ".check-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestCheckReusesUnchangedTestBinaries(t *testing.T) {
	origin, run := newOrigin(t)
	commit := func(files map[string]string) string {
		t.Helper()
		for name, content := range files {
			p := filepath.Join(origin, name)
			if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(content), 0o644)); err != nil {
				t.Fatal(err)
			}
		}
		run("add", ".")
		run("commit", "--quiet", "-m", "update")
		return run("rev-parse", "HEAD")
	}
	counter := filepath.Join(t.TempDir(), "runs")
	c1 := commit(map[string]string{
		"go.work":                           "go 1.27\n\nuse (\n\t./apps/cli\n\t./apps/kaji\n\t./packages/daemon\n)\n",
		"packages/daemon/go.mod":            "module github.com/yldm-ai/kaji/packages/daemon\n\ngo 1.27\n",
		"packages/daemon/a/embed.txt":       "v1",
		"packages/daemon/a/testdata/in.txt": "d1",
		"packages/daemon/a/a.go":            "package a\n\nimport _ \"embed\"\n\n//go:embed embed.txt\nvar Text string\n",
		"packages/daemon/a/a_test.go":       fmt.Sprintf("package a\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestA(t *testing.T) {\n\tf, err := os.OpenFile(%q, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)\n\tif err != nil { t.Fatal(err) }\n\t_, _ = f.WriteString(\"a\")\n\t_ = f.Close()\n\tif Text == \"\" { t.Fatal(\"empty\") }\n\tif data, err := os.ReadFile(\"testdata/in.txt\"); err != nil || len(data) == 0 { t.Fatal(err) }\n}\n", counter),
		"packages/daemon/b/b_test.go":       "package b\n\nimport (\n\t\"testing\"\n\t\"github.com/yldm-ai/kaji/packages/daemon/a\"\n)\n\nfunc TestB(t *testing.T) {\n\tif a.Text != \"v1\" && a.Text != \"v2\" { t.Fatalf(\"got %q\", a.Text) }\n}\n",
		"packages/daemon/c/c_test.go":       "package c\n\nimport \"testing\"\n\nfunc TestC(t *testing.T) {}\n",
	})
	c2 := commit(map[string]string{
		"packages/daemon/c/c_test.go": "package c\n\nimport \"testing\"\n\nfunc TestC(t *testing.T) { _ = 1 }\n",
	})
	c3 := commit(map[string]string{
		"packages/daemon/a/embed.txt": "v2",
	})
	c4 := commit(map[string]string{
		"packages/daemon/a/testdata/in.txt": "d2",
	})
	c5 := commit(map[string]string{
		"apps/kaji/nsgo.yaml": "name: Kaji\nversion: 0.2.0.1\n",
	})
	c6 := commit(map[string]string{
		"packages/daemon/c/c_test.go": "package c\n\nimport \"testing\"\n\nfunc TestC(t *testing.T) { t.Fatal(\"boom\") }\n",
	})

	var logged string
	s := Source{
		URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts"),
		Log: func(format string, args ...any) { logged += fmt.Sprintf(format, args...) + "\n" },
	}
	if _, err := s.Head(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}

	// First check compiles and runs all 3 packages.
	if err := s.Check(t.Context(), c1); err != nil {
		t.Fatalf("c1: %v", err)
	}
	if !strings.Contains(logged, "3 test programs (3 compiled, 0 cached, 0 unchanged)") {
		t.Errorf("c1 log: %q", logged)
	}
	// Second check changes only package c: a and b are unchanged and skipped, while c compiles and runs.
	logged = ""
	if err := s.Check(t.Context(), c2); err != nil {
		t.Fatalf("c2: %v", err)
	}
	if !strings.Contains(logged, "3 test programs (1 compiled, 0 cached, 2 unchanged)") {
		t.Errorf("c2 log: %q", logged)
	}
	if ran, err := os.ReadFile(counter); err != nil || string(ran) != "a" {
		t.Errorf("unchanged package a should have been skipped: got %q, %v", ran, err)
	}
	// Third check changes embedded file in a: both a and transitive dependent b recompile and re-run, c stays skipped, stale entries are pruned.
	logged = ""
	if err := s.Check(t.Context(), c3); err != nil {
		t.Fatalf("c3: %v", err)
	}
	if !strings.Contains(logged, "3 test programs (2 compiled, 0 cached, 1 unchanged)") {
		t.Errorf("c3 log: %q", logged)
	}
	if ran, err := os.ReadFile(counter); err != nil || string(ran) != "aa" {
		t.Errorf("package a should have re-run after embed change: got %q, %v", ran, err)
	}
	// Fourth check changes only testdata in a: a and b re-run from cached binaries without recompiling, while c stays skipped.
	logged = ""
	if err := s.Check(t.Context(), c4); err != nil {
		t.Fatalf("c4: %v", err)
	}
	if !strings.Contains(logged, "3 test programs (0 compiled, 2 cached, 1 unchanged)") {
		t.Errorf("c4 log: %q", logged)
	}
	if ran, err := os.ReadFile(counter); err != nil || string(ran) != "aaa" {
		t.Errorf("package a should have re-run after testdata change: got %q, %v", ran, err)
	}
	// Fifth check changes a repo-level shared file (apps/kaji/nsgo.yaml): all 3 packages re-run from cached binaries without recompiling.
	logged = ""
	if err := s.Check(t.Context(), c5); err != nil {
		t.Fatalf("c5: %v", err)
	}
	if !strings.Contains(logged, "3 test programs (0 compiled, 3 cached, 0 unchanged)") {
		t.Errorf("c5 log: %q", logged)
	}
	if ran, err := os.ReadFile(counter); err != nil || string(ran) != "aaaa" {
		t.Errorf("package a should have re-run after shared file change: got %q, %v", ran, err)
	}
	if entries, err := os.ReadDir(filepath.Join(s.Dir, "test-bins")); err != nil || len(entries) != 3 {
		t.Errorf("test-bins entries = %d, %v, want 3", len(entries), err)
	}
	if entries, err := os.ReadDir(filepath.Join(s.Dir, "test-passed")); err != nil || len(entries) != 3 {
		t.Errorf("test-passed entries = %d, %v, want 3", len(entries), err)
	}
	// Sixth check fails in c: c never gets a pass marker and still fails when checked again.
	if err := s.Check(t.Context(), c6); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("c6 first: %v", err)
	}
	if err := s.Check(t.Context(), c6); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("c6 second: %v", err)
	}
}

// A module that is upgraded matters to the packages that import it. Half of the merges upgrade one.
func TestCheckSkipsPackagesWithoutAnUpgradedModule(t *testing.T) {
	origin, run := newOrigin(t)
	commit := func(files map[string]string) string {
		t.Helper()
		for name, content := range files {
			p := filepath.Join(origin, name)
			if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(content), 0o644)); err != nil {
				t.Fatal(err)
			}
		}
		run("add", ".")
		run("commit", "--quiet", "-m", "update")
		return run("rev-parse", "HEAD")
	}
	// A module that this one has too, so that nothing is fetched.
	own, err := os.ReadFile("../../go.sum")
	if err != nil {
		t.Fatal(err)
	}
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := modfile.Parse("go.mod", mod, nil)
	if err != nil {
		t.Fatal(err)
	}
	const module = "golang.org/x/mod"
	i := slices.IndexFunc(parsed.Require, func(r *modfile.Require) bool { return r.Mod.Path == module })
	version := parsed.Require[i].Mod.Version
	sums := ""
	for line := range strings.Lines(string(own)) {
		if strings.HasPrefix(line, module+" "+version) {
			sums += line
		}
	}
	const name = "packages/daemon/go.mod"
	plain := "module github.com/yldm-ai/kaji/packages/daemon\n\ngo 1.27\n"
	passing := func(pkg string) string {
		return "package " + pkg + "\n\nimport \"testing\"\n\nfunc TestIt(t *testing.T) {}\n"
	}
	commits := []struct {
		name, commit, want string
	}{
		{"first", commit(map[string]string{
			"go.work": "go 1.27\n\nuse (\n\t./apps/cli\n\t./apps/kaji\n\t./packages/daemon\n)\n", name: plain,
			"packages/daemon/a/a_test.go": passing("a"), "packages/daemon/b/b_test.go": passing("b"),
		}), "2 compiled, 0 cached, 0 unchanged"},
		{"a module that no package imports", commit(map[string]string{
			name: plain + "\nrequire " + module + " " + version + "\n", "packages/daemon/go.sum": sums,
		}), "0 compiled, 0 cached, 2 unchanged"},
		{"a package that imports it", commit(map[string]string{
			"packages/daemon/b/b_test.go": "package b\n\nimport (\n\t\"testing\"\n\n\t\"" + module + "/semver\"\n)\n\nfunc TestIt(t *testing.T) { _ = semver.IsValid(\"v1\") }\n",
		}), "1 compiled, 0 cached, 1 unchanged"},
		{"a setting for all packages", commit(map[string]string{
			name: plain + "\ngodebug panicnil=1\n\nrequire " + module + " " + version + "\n",
		}), "2 compiled, 0 cached, 0 unchanged"},
	}
	var logged string
	s := Source{
		URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts"),
		Log: func(format string, args ...any) { logged += fmt.Sprintf(format, args...) + "\n" },
	}
	if _, err := s.Head(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, c := range commits {
		logged = ""
		if err := s.Check(t.Context(), c.commit); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !strings.Contains(logged, "("+c.want+")") {
			t.Errorf("%s: want %s, got %q", c.name, c.want, logged)
		}
	}
}

// A version of an imported module, and the module files beside a package, are part of what its tests depend on.
func TestKeysOfAPackageFollowItsModules(t *testing.T) {
	key := func(version, sum, pkg string) (bin, pass string) {
		blobs := map[string]string{"m/go.mod": "mod " + version, "m/go.sum": "sum " + sum, "m/m.go": "m", "m/p/p.go": "p"}
		infos := map[string]listPkgInfo{
			"x/m": {importPath: "x/m", dir: "/src/m"}, "x/m.test": {deps: []string{"x/m"}},
			"x/m/p": {importPath: "x/m/p", dir: "/src/m/p"}, "x/m/p.test": {deps: []string{"x/m/p", "dep"}},
			"dep": {importPath: "dep", dir: "/mod/dep@" + version, module: "dep@" + version},
			"github.com/yldm-ai/kaji/packages/daemon/release/rollout":             {importPath: "github.com/yldm-ai/kaji/packages/daemon/release/rollout", dir: "/src/r"},
			"github.com/yldm-ai/kaji/packages/daemon/release/rollout.test":        {deps: []string{}},
			"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease":      {importPath: "github.com/yldm-ai/kaji/packages/daemon/release/backendrelease", dir: "/src/b"},
			"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease.test": {deps: []string{}},
		}
		files := map[string][]string{"m": {"m/go.mod", "m/go.sum", "m/m.go"}, "m/p": {"m/p/p.go"}}
		bin = testBinaryKey([]byte("base"), pkg, infos, "/src", "/mod", blobs, files)
		return bin, testPassKey(pkg, bin, nil, "", infos, "/src", blobs, nil)
	}
	for _, tc := range []struct {
		pkg       string
		bin, pass bool // whether an upgrade changes the key
	}{{"x/m", false, true}, {"x/m/p", true, true}, {"github.com/yldm-ai/kaji/packages/daemon/release/rollout", false, true}, {"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease", false, true}} {
		bin, pass := key("v1", "1", tc.pkg)
		bin2, pass2 := key("v2", "2", tc.pkg)
		if bin == "" || pass == "" || (bin != bin2) != tc.bin || (pass != pass2) != tc.pass {
			t.Errorf("%s: an upgrade changes the program %v and the result %v, want %v and %v", tc.pkg, bin != bin2, pass != pass2, tc.bin, tc.pass)
		}
	}
}

// A test that looks at the packages of the repository runs again when one is added, although nothing of its own changed.
func TestCheckRunsTestsOfTheLayoutAgainForANewPackage(t *testing.T) {
	origin, run := newOrigin(t)
	commit := func(name, content string) string {
		t.Helper()
		p := filepath.Join(origin, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
		run("add", ".")
		run("commit", "--quiet", "-m", name)
		return run("rev-parse", "HEAD")
	}
	commit("go.work", "go 1.27\n\nuse (\n\t./apps/cli\n\t./apps/kaji\n\t./packages/daemon\n)\n")
	commit("packages/daemon/go.mod", "module github.com/yldm-ai/kaji/packages/daemon\n\ngo 1.27\n")
	commit("packages/daemon/group/a/a.go", "package a\n")
	grouped := commit("packages/daemon/layout_test.go", "package daemon\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestLayout(t *testing.T) {\n\tentries, err := os.ReadDir(\".\")\n\tif err != nil {\n\t\tt.Fatal(err)\n\t}\n\tfor _, entry := range entries {\n\t\tif entry.IsDir() && entry.Name() != \"group\" {\n\t\t\tt.Errorf(\"%s belongs into the group\", entry.Name())\n\t\t}\n\t}\n}\n")
	beside := commit("packages/daemon/beside/b.go", "package beside\n")

	s := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts"), Log: t.Logf}
	if _, err := s.Head(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(t.Context(), grouped); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(t.Context(), beside); err == nil || !strings.Contains(err.Error(), "beside belongs into the group") {
		t.Fatalf("a package beside the groups: %v", err)
	}
}

// What passed is only remembered for a package when it passed at once, and with the build tags it was compiled with.
func TestCheckRemembersOnlyWhatPassedAtOnce(t *testing.T) {
	origin, run := newOrigin(t)
	write := func(name, content string) string {
		t.Helper()
		p := filepath.Join(origin, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
		run("add", ".")
		run("commit", "--quiet", "-m", name)
		return run("rev-parse", "HEAD")
	}
	runs := filepath.Join(t.TempDir(), "runs")
	write("go.work", "go 1.27\n\nuse (\n\t./apps/cli\n\t./apps/kaji\n\t./packages/daemon\n)\n")
	write("packages/daemon/go.mod", "module github.com/yldm-ai/kaji/packages/daemon\n\ngo 1.27\n")
	write("packages/daemon/tagged/tagged_test.go", "//go:build special\n\npackage tagged\n\nimport \"testing\"\n\nfunc TestTagged(t *testing.T) { t.Fatal(\"it fails with the tag\") }\n")
	write("packages/daemon/tagged/plain_test.go", "package tagged\n\nimport \"testing\"\n\nfunc TestPlain(t *testing.T) {}\n")
	write("packages/daemon/other/other_test.go", "package other\n\nimport \"testing\"\n\nfunc TestOther(t *testing.T) {}\n")
	// It fails in the first of each two runs.
	first := write("packages/daemon/moody/moody_test.go", fmt.Sprintf("package moody\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMoody(t *testing.T) {\n\tran, _ := os.ReadFile(%q)\n\tif err := os.WriteFile(%q, append(ran, '.'), 0o600); err != nil {\n\t\tt.Fatal(err)\n\t}\n\tif len(ran) == 0 {\n\t\tt.Fatal(\"it is moody\")\n\t}\n}\n", runs, runs))
	second := write("packages/daemon/other/more_test.go", "package other\n\nimport \"testing\"\n\nfunc TestMore(t *testing.T) {}\n")
	third := write("packages/daemon/other/more_test.go", "package other\n\nimport \"testing\"\n\nfunc TestMore(t *testing.T) { _ = 1 }\n")

	// The cache is over its limit after every check. A program that is repeated is still there.
	limit := testBinCacheLimit
	testBinCacheLimit = 1
	t.Cleanup(func() { testBinCacheLimit = limit })
	var logged string
	s := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts"), Log: func(format string, args ...any) { logged += fmt.Sprintf(format, args...) + "\n" }}
	if _, err := s.Head(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(t.Context(), first); err != nil || !strings.Contains(logged, "moody failed once") {
		t.Fatalf("a test that fails once: %v, logged %q", err, logged)
	}
	if left, err := os.ReadDir(filepath.Join(s.Dir, "test-bins")); err != nil || len(left) != 0 {
		t.Errorf("the cache was not trimmed: %v, %v", left, err)
	}
	for i, commit := range []string{second, third} {
		logged = ""
		if err := s.Check(t.Context(), commit); err != nil {
			t.Fatal(err)
		}
		// Once it passed at the first try, it is unchanged.
		if ran, err := os.ReadFile(runs); err != nil || len(ran) != 3 {
			t.Errorf("commit %d after it: it ran %d times, %v, logged %q", i+1, len(ran), err, logged)
		}
	}

	t.Setenv("GOFLAGS", "-tags=special")
	if err := s.Check(t.Context(), second); err == nil || !strings.Contains(err.Error(), "it fails with the tag") {
		t.Errorf("with a build tag that breaks an unchanged package: %v", err)
	}
}

func TestCheckInputs(t *testing.T) {
	for name, want := range map[string]bool{
		"go.work": true, "packages/daemon/go.mod": true, "apps/cli/main.go": true, ".github/scripts/next-version.sh": true,
		"apps/ade/nsgo.yaml": true, "apps/kaji/nsgo.yaml": true, "apps/kaji/tools/kaji-stage/main.go": true, "apps/tools/kaji-stage/main.go": true,
		"apps/go.mod": false, "apps/internal/state/state.go": false, "apps/kaji/main.go": false, "apps/ade/main.go": false, "apps/studio/nsgo.yaml": false, "apps/client/main.go": false,
		"apps/site/package.json": false, "docs/a.png": false, "README.md": false, ".agents/notes/README.md": false,
	} {
		if tested(name) != want {
			t.Errorf("tested(%q) = %t", name, !want)
		}
	}
}

// The clients share the module apps, and their directories are not named anywhere: a new client must not stop a rollout.
func TestRolloutOfClientsInOneModule(t *testing.T) {
	origin, run := newOrigin(t)
	run("rm", "--quiet", "apps/kaji/go.mod")
	if err := os.Mkdir(filepath.Join(origin, "apps", "ade"), 0o755); err != nil {
		t.Fatal(err)
	}
	run("mv", "apps/kaji/nsgo.yaml", "apps/ade/nsgo.yaml")
	const stageTest = `package main

import (
	"os"
	"testing"
)

func TestStage(t *testing.T) {
	if _, err := os.Stat("../../ade/nsgo.yaml"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("../../another"); err == nil {
		t.Fatal("a client is in the check")
	}
}
`
	for name, content := range map[string]string{
		"go.work":                            "go 1.27\n\nuse (\n\t./apps\n\t./apps/cli\n\t./apps/tools/kaji-stage\n\t./packages/daemon\n)\n",
		"packages/daemon/go.mod":             "module github.com/yldm-ai/kaji/packages/daemon\n\ngo 1.27\n",
		"apps/go.mod":                        "module github.com/yldm-ai/kaji/apps\n\ngo 1.27\n\nrequire example.invalid/private v1.0.0\n",
		"apps/tools/kaji-stage/go.mod":       "module github.com/yldm-ai/kaji/apps/tools/kaji-stage\n\ngo 1.27\n",
		"apps/tools/kaji-stage/main.go":      "package main\n\nfunc main() {}\n",
		"apps/tools/kaji-stage/main_test.go": stageTest,
		"apps/internal/state/state.go":       "package state\n",
		"apps/another/main.go":               "package main\n\nimport _ \"example.invalid/private\"\n\nfunc main() {}\n",
	} {
		path := filepath.Join(origin, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	run("add", ".")
	run("commit", "--quiet", "-m", "one module for all clients")
	head := run("rev-parse", "HEAD")
	s := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts")}
	if _, err := s.Head(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(t.Context(), head); err != nil {
		t.Errorf("check: %v", err)
	}
	out := t.TempDir()
	version, built, err := devrelease.BuildPlatforms(t.Context(), s.repo(), head, out, devrelease.PlatformBuild{Platforms: []string{hostPlatform}, Procs: 2, MacKey: filepath.Join(out, devrelease.MacKeyFile)})
	if err != nil || !strings.HasPrefix(version, "0.2.0.") || len(built) != 1 {
		t.Errorf("build: version %q, %v, %v", version, built, err)
	}
}

// A full disk is no verdict about a commit: the build waits for room, and says so once.
func TestBuildWaitsForFreeSpace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		left := []int64{5e9, 5e9, 11.9e9, 12e9}
		var logged []string
		s := Source{Dir: t.TempDir(), MinFree: 12e9, Log: func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }}
		s.free = func(string) (int64, error) {
			now := left[0]
			left = left[min(1, len(left)-1):]
			return now, nil
		}
		began := time.Now()
		if err := s.waitForSpace(t.Context(), "abc"); err != nil || time.Since(began) != 3*spacePoll {
			t.Fatalf("%v after %s", err, time.Since(began))
		}
		if len(logged) != 2 || !strings.Contains(logged[0], "5.0 GB free") || !strings.Contains(logged[1], "room for abc again") {
			t.Fatalf("logged %q", logged)
		}
		s.free = func(string) (int64, error) { return 0, errors.New("unknown") }
		if err := s.waitForSpace(t.Context(), "abc"); err != nil {
			t.Fatalf("a disk that cannot be asked: %v", err)
		}

		// A build that is there already needs no room. Another one waits, also when the service is stopped meanwhile.
		s.free = func(string) (int64, error) { return 1, nil }
		if err := errors.Join(os.MkdirAll(s.buildDir("done"), 0o700), devrelease.WriteJSON(filepath.Join(s.buildDir("done"), "build.json"), Build{Commit: "done"})); err != nil {
			t.Fatal(err)
		}
		if b, err := s.Build(t.Context(), "done"); err != nil || b.Commit != "done" {
			t.Fatalf("%+v, %v", b, err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		// The end of the wait names the disk, since the publisher shows this as why a release is late.
		if _, err := s.Build(ctx, "new"); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "12.0 GB free") || strings.Contains(err.Error(), "deadline") {
			t.Fatalf("a build without room: %v", err)
		}
	})
}

// A disk that fills up while a commit is checked holds back what is compiled, the first run of a test and its repetition.
func TestCheckWaitsForFreeSpace(t *testing.T) {
	origin, run := newOrigin(t)
	write := func(name, content string) string {
		t.Helper()
		p := filepath.Join(origin, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
		run("add", ".")
		run("commit", "--quiet", "-m", name)
		return run("rev-parse", "HEAD")
	}
	marker := filepath.Join(t.TempDir(), "ran")
	write("go.work", "go 1.27\n\nuse (\n\t./apps/cli\n\t./apps/kaji\n\t./packages/daemon\n)\n")
	write("packages/daemon/go.mod", "module github.com/yldm-ai/kaji/packages/daemon\n\ngo 1.27\n")
	commit := write("packages/daemon/moody/moody_test.go", fmt.Sprintf("package moody\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMoody(t *testing.T) {\n\tran, _ := os.ReadFile(%q)\n\tif err := os.WriteFile(%q, append(ran, '.'), 0o600); err != nil {\n\t\tt.Fatal(err)\n\t}\n\tif len(ran) == 0 {\n\t\tt.Fatal(\"it is moody\")\n\t}\n}\n", marker, marker))

	poll, limit := spacePoll, checkSpaceWait
	t.Cleanup(func() { spacePoll, checkSpaceWait = poll, limit })
	spacePoll = 10 * time.Millisecond
	var logged []string
	s := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts"), MinFree: 12e9, Log: func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }}
	if _, err := s.Head(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The disk is short for three looks each: before something is compiled, once it is, and after the test ran.
	looks := map[string]int{}
	s.free = func(string) (int64, error) {
		stage := "source"
		if bins, _ := os.ReadDir(filepath.Join(s.Dir, "test-bins")); len(bins) > 0 {
			stage = "compiled"
		}
		if ran, _ := os.ReadFile(marker); len(ran) > 0 {
			stage = strings.Repeat("ran", len(ran))
		}
		looks[stage]++
		if looks[stage] <= 3 {
			return 5e9, nil
		}
		return 12e9, nil
	}
	if err := s.Check(t.Context(), commit); err != nil {
		t.Fatalf("%v, logged %q", err, logged)
	}
	if text := strings.Join(logged, "\n"); strings.Count(text, "waits: the disk has 5.0 GB free, and a build starts from 12.0 GB on") != 3 || strings.Count(text, "has room for "+short(commit)+" again") != 3 || !strings.Contains(text, "moody failed once and passed") {
		t.Errorf("looked %v, logged %s", looks, text)
	}

	// The files of the check and of the build beside it go when it ends, so they do not hold it up.
	dir := t.TempDir()
	for _, name := range []string{filepath.Join(dir, "bin", "a.test"), filepath.Join(s.buildDir(commit), "kaji")} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(name), 0o700), os.WriteFile(name, make([]byte, 1000), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	for left, want := range map[int64]bool{12e9 - 2000: true, 12e9 - 2001: false} {
		s.free = func(string) (int64, error) { return left, nil }
		if _, ok := s.checkSpace(commit, dir); ok != want {
			t.Errorf("%d bytes free are enough: %v", left, ok)
		}
	}

	// The wait of a check ends with the service, after a while, and when something newer is merged.
	s.free = func(string) (int64, error) { return 1, nil }
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.waitToCheck(ctx, commit, dir); !noRoom(err) || !errors.Is(err, context.Canceled) {
		t.Errorf("a service that stops: %v", err)
	}
	checkSpaceWait = 50 * time.Millisecond
	if err := s.waitToCheck(t.Context(), commit, dir); !noRoom(err) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a disk that stays full: %v", err)
	}
	checkSpaceWait = time.Hour
	newer := write("packages/daemon/moody/more_test.go", "package moody\n")
	if err := s.waitToCheck(t.Context(), commit, dir); !noRoom(err) || !errors.Is(err, errOutdated) {
		t.Errorf("a newer commit: %v", err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	write("packages/daemon/moody/more_test.go", "package moody\n\nconst more = 1\n")
	if err := s.Check(t.Context(), newer); !noRoom(err) {
		t.Errorf("a check that gave way: %v", err)
	}
}

func TestTestBinCacheIsBounded(t *testing.T) {
	dir := t.TempDir()
	for name, size := range map[string]int{"old": 7, "new": 6, "keep": 5} {
		if err := os.WriteFile(filepath.Join(dir, name), make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pruneTestBins(dir, map[string]bool{"old": true, "new": true, "keep": true}, 10)
	var total int64
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		total += info.Size()
	}
	if total > 10 {
		t.Fatalf("test-bins cache is %d bytes, want at most 10", total)
	}
}

func TestCheckKeepsLittleOfALoop(t *testing.T) {
	const loop = "KAJI_TEST_PRINTS_IN_A_LOOP"
	if os.Getenv(loop) != "" {
		fmt.Println("--- FAIL: TestLoop (0.00s)")
		line := strings.Repeat("x", 1023)
		for range 256 << 10 {
			fmt.Println(line)
		}
		os.Exit(1)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCheckKeepsLittleOfALoop$")
	cmd.Env = append(os.Environ(), loop+"=1")
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	err := runKept(cmd, nil)
	runtime.ReadMemStats(&after)
	if err == nil || !strings.HasPrefix(err.Error(), "exit status 1: --- FAIL: TestLoop (0.00s)\nxxx") || len(err.Error()) > maxReport+100 {
		t.Errorf("a program that prints 256 MB fails with %.200v", err)
	}
	if took := (after.TotalAlloc - before.TotalAlloc) >> 20; took > 200 {
		t.Errorf("256 MB of output took %d MB of memory", took)
	}

	short := gitbin.NewAnswer(10)
	if err := runKept(exec.CommandContext(t.Context(), "go", "version"), short); !errors.Is(err, gitbin.ErrLongAnswer) || short.String() != "" {
		t.Errorf("an answer that is too long gives %q, %v", short, err)
	}
}

// A check that ran out of memory is no verdict about the commit. Here the test program is killed, and killed again when it is repeated alone.
func TestKilledCheckRunsOnceMore(t *testing.T) {
	origin, run := newOrigin(t)
	daemon := filepath.Join(origin, "packages", "daemon")
	if err := errors.Join(os.MkdirAll(daemon, 0o755), os.WriteFile(filepath.Join(daemon, "go.mod"), []byte("module github.com/yldm-ai/kaji/packages/daemon\n\ngo 1.27\n"), 0o644), os.WriteFile(filepath.Join(origin, "go.work"), []byte("go 1.27\n\nuse (\n\t./apps/cli\n\t./apps/kaji\n\t./packages/daemon\n)\n"), 0o644)); err != nil {
		t.Fatal(err)
	}
	kills := filepath.Join(t.TempDir(), "kills")
	write := func(times int) string {
		t.Helper()
		if err := os.RemoveAll(kills); err != nil {
			t.Fatal(err)
		}
		test := fmt.Sprintf("package main\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestHungry(t *testing.T) {\n\tran, _ := os.ReadFile(%q)\n\tif len(ran) == %d {\n\t\treturn\n\t}\n\tif err := os.WriteFile(%q, append(ran, '.'), 0o600); err != nil {\n\t\tt.Fatal(err)\n\t}\n\tp, _ := os.FindProcess(os.Getpid())\n\t_ = p.Kill()\n\tselect {}\n}\n", kills, times, kills)
		if err := os.WriteFile(filepath.Join(origin, "apps/cli/main_test.go"), []byte(test), 0o644); err != nil {
			t.Fatal(err)
		}
		run("add", ".")
		run("commit", "--quiet", "-m", "hungry")
		return run("rev-parse", "HEAD")
	}
	var logged []string
	s := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts")}
	s.Log = func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }
	check := func(commit string) error {
		t.Helper()
		logged = nil
		if _, err := s.Head(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := s.Fetch(t.Context()); err != nil {
			t.Fatal(err)
		}
		return s.onceMore(t.Context(), commit, func(s Source) error { return s.Check(t.Context(), commit) })
	}
	again := func() bool {
		return slices.ContainsFunc(logged, func(line string) bool { return strings.Contains(line, "starts once more with one command at a time") })
	}
	if err := check(write(2)); err != nil || !again() {
		t.Errorf("killed at first: %v, logged %q", err, logged)
	}
	if err := check(write(100)); err == nil || !strings.Contains(err.Error(), killed) || !again() {
		t.Errorf("killed every time: %v, logged %q", err, logged)
	}
	if ran, err := os.ReadFile(kills); err != nil || len(ran) != 4 {
		t.Errorf("it ran %d times, want twice in each of two checks, %v", len(ran), err)
	}
	broken, tries := errors.New("it does not compile"), 0
	if err := s.onceMore(t.Context(), "abc", func(Source) error { tries++; return broken }); err != broken || tries != 1 {
		t.Errorf("another failure: %v after %d tries", err, tries)
	}
}

// Something may clean the Go cache while a release is compiled.
func TestLostCacheEntryRunsOnceMore(t *testing.T) {
	lost := errors.New("check the commit: go test: exit status 1: # example\nmain.go:7:2: could not import fmt (open /cache/08/" + strings.Repeat("08", 32) + "-d: no such file or directory)")
	std := t.TempDir()
	if err := errors.Join(os.Mkdir(filepath.Join(std, "bytes"), 0o700), os.WriteFile(filepath.Join(std, "bytes", "bytes.go"), []byte("package bytes\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	notInStd := func(name string) error {
		return fmt.Errorf("check the commit: go vet: exit status 1: main.go:3:2: package %s is not in std (%s)\nmain.go:4:2: another line", name, filepath.Join(std, name))
	}
	var logged []string
	s := Source{Log: func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }}
	for _, c := range []struct {
		name  string
		errs  []error
		tries int
	}{
		{"lost once", []error{lost, nil}, 2},
		{"lost every time", []error{lost, lost}, 2},
		{"the index of the standard library is lost", []error{notInStd("bytes"), nil}, 2},
		{"the commit imports a package that does not exist", []error{notInStd("bites")}, 1},
		{"a file of the commit is missing", []error{errors.New("open testdata/a.json: no such file or directory")}, 1},
	} {
		logged = nil
		tries := 0
		err := s.onceMore(t.Context(), "abc", func(Source) error { tries++; return c.errs[tries-1] })
		if err != c.errs[len(c.errs)-1] || tries != c.tries || len(logged) != c.tries-1 {
			t.Errorf("%s: %v after %d tries, logged %q", c.name, err, tries, logged)
		}
	}
}

func TestSweepRemovesWhatAKilledRolloutLeft(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, ".check-1")
	if err := os.Mkdir(old, 0o700); err != nil {
		t.Fatal(err)
	}
	// The directory of a test is too long for sockets, so there is a link.
	old, err := filepath.EvalSymlinks(old)
	if err != nil {
		t.Fatal(err)
	}
	files, temp, err := makeTemp(old)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(temp) })
	if files == temp || len(temp) > maxTemp {
		t.Fatalf("%s for %s", temp, files)
	}
	if err := os.WriteFile(filepath.Join(temp, "object"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(files, "object")); err != nil {
		t.Fatal(err)
	}
	keep := []string{"checked", "state.json", "builds/abc/build.json", "builds/abc/linux-amd64/kaji-cli"}
	for _, name := range append([]string{"builds/abc/.temp-1/go-build1/b001/x", "builds/abc/.source-1/go.work", "builds/abc/release/.temp-2/x"}, keep...) {
		path := filepath.Join(dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, nil, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	if err := Sweep(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range keep {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Lstat(temp); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the link is still there: %v", err)
	}
	for _, name := range []string{".check-1", "builds/abc/.temp-1", "builds/abc/.source-1", "builds/abc/release/.temp-2"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there: %v", name, err)
		}
	}
}

func TestDividedTestsAllRunOnce(t *testing.T) {
	for _, count := range []int{0, 1, 2, 7, 424} {
		var tests []string
		for i := range count {
			tests = append(tests, fmt.Sprintf("Test%d", i))
		}
		// One that the list did not have, such as a test whose name the caller failed to read, runs too.
		tests = append(tests, "TestUnlisted")
		runs := map[string]int{}
		flags := divide(tests[:count], 8)
		if len(flags) != max(1, min(count, 8)) {
			t.Fatalf("%d tests: %d parts", count, len(flags))
		}
		for _, flag := range flags {
			pattern, skip := strings.CutPrefix(flag, "-test.skip=")
			re := regexp.MustCompile(strings.TrimPrefix(pattern, "-test.run="))
			for _, name := range tests {
				if re.MatchString(name) != skip {
					runs[name]++
				}
			}
		}
		for _, name := range tests {
			if runs[name] != 1 {
				t.Errorf("%d tests: %s runs %d times", count, name, runs[name])
			}
		}
	}
	if got := testNames("TestA\nBenchmarkB\nExampleC\nFuzzD\n"); !slices.Equal(got, []string{"TestA", "ExampleC", "FuzzD"}) {
		t.Errorf("names %v", got)
	}
}

// TestTimeOfARelease builds and checks a commit of the repository KAJI_ROLLOUT_TIMING as `kaji rollout` does for a release, without signing it or giving it to a host, and logs how long the stages took. KAJI_ROLLOUT_TIMING_COMMIT is the commit, or else the newest one of main.
func TestTimeOfARelease(t *testing.T) {
	repo := os.Getenv("KAJI_ROLLOUT_TIMING")
	if repo == "" {
		t.Skip("KAJI_ROLLOUT_TIMING is not set")
	}
	s := Source{URL: repo, Branch: "main", Dir: t.TempDir(), Release: true, Log: t.Logf}
	commit, err := s.Head(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if c := os.Getenv("KAJI_ROLLOUT_TIMING_COMMIT"); c != "" {
		commit = c
	}
	if _, err := s.buildAndCheck(t.Context(), commit, t.TempDir(), "0.0.0.1"); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if err := s.Check(t.Context(), commit); err != nil {
		t.Fatal(err)
	}
	t.Logf("checking the same files again took %s", time.Since(started).Round(time.Millisecond))
}

func TestReleaseBuildsAreNumberedLikeTheWorkflow(t *testing.T) {
	origin, run := newOrigin(t)
	next, err := os.ReadFile("../../../../.github/scripts/next-version.sh")
	if err != nil {
		t.Fatal(err)
	}
	scripts := filepath.Join(origin, ".github", "scripts")
	if err := errors.Join(os.MkdirAll(scripts, 0o755), os.WriteFile(filepath.Join(scripts, "next-version.sh"), next, 0o644)); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "--quiet", "-m", "three")
	head := run("rev-parse", "HEAD")
	s := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts"), Release: true}
	fetch := func() {
		t.Helper()
		if _, err := s.Head(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := s.Fetch(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	fetch()
	b := Build{Commit: head, Version: "0.2.0.101"}
	if version, err := s.releaseVersion(t.Context(), head); err != nil || version != b.Version || !s.usable(t.Context(), b) {
		t.Fatalf("version %q, %v", version, err)
	}
	// The release workflow took the number for an earlier commit, so the build is of no use any more.
	run("tag", "v0.2.0.101", "HEAD~1")
	fetch()
	if version, err := s.releaseVersion(t.Context(), head); err != nil || version != "0.2.0.102" || s.usable(t.Context(), b) {
		t.Fatalf("version %q, %v", version, err)
	}
	// Numbers that went to the nodes count although GitHub does not know them yet.
	for newest, want := range map[string]string{"0.2.0.101": "0.2.0.102", "0.2.0.102": "0.2.0.103", "0.2.0.109": "0.2.0.110", "0.3.0.100": "0.3.0.101"} {
		if err := devrelease.WriteJSON(statePath(s.Dir), State{Newest: newest}); err != nil {
			t.Fatal(err)
		}
		if version, err := s.releaseVersion(t.Context(), head); err != nil || version != want {
			t.Fatalf("after %s: version %q, %v", newest, version, err)
		}
	}
	if err := os.Remove(statePath(s.Dir)); err != nil {
		t.Fatal(err)
	}
	// Its own release has the tag too.
	run("tag", "-a", "-m", "release", "v0.2.0.102")
	fetch()
	b.Version = "0.2.0.102"
	if version, err := s.releaseVersion(t.Context(), head); err == nil || !strings.Contains(err.Error(), "already") || !s.usable(t.Context(), b) {
		t.Fatalf("version %q, %v", version, err)
	}
}

func TestOriginOfACheckout(t *testing.T) {
	dir, run := newOrigin(t)
	if _, err := OriginOf(t.Context(), dir); err == nil {
		t.Fatal("a checkout without a remote was accepted")
	}
	run("remote", "add", "origin", "https://example.com/kaji.git")
	for _, repo := range []string{dir, "https://example.com/kaji.git"} {
		if url, err := OriginOf(t.Context(), repo); err != nil || url != "https://example.com/kaji.git" {
			t.Errorf("%s: %q, %v", repo, url, err)
		}
	}
	if url, err := OriginOf(t.Context(), "--branch"); err == nil {
		t.Errorf("an option was taken for the repository %q", url)
	}
}

func TestPruneKeepsTheNewestBuilds(t *testing.T) {
	s := Source{Dir: t.TempDir()}
	// d is a canary, and its files are needed until it is a release.
	pub := Publication{Build: Build{Commit: "d"}}
	if err := devrelease.WriteJSON(publicationPath(s.Dir), pub); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"f", "e", "d", "c", "b", "a"} {
		if err := os.MkdirAll(s.buildDir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(time.Duration(i) * time.Hour)
		if err := os.Chtimes(s.buildDir(name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	s.prune("f")
	entries, _ := os.ReadDir(filepath.Join(s.Dir, "builds"))
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if strings.Join(left, " ") != "a b d f" {
		t.Fatalf("left %v", left)
	}
}

// TestSplitNamesPackagesWithTests fails when a package of the table was moved or deleted: its tests would silently run in one part, and every rollout would take longer.
func TestSplitNamesPackagesWithTests(t *testing.T) {
	for pkg := range split {
		dir := filepath.FromSlash(strings.TrimPrefix(pkg, "github.com/yldm-ai/kaji/"))
		if tests, _ := filepath.Glob(filepath.Join("../../../..", dir, "*_test.go")); len(tests) == 0 {
			t.Errorf("%s has no tests, or is no package any more", pkg)
		}
	}
}
