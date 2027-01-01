//go:build !js && !ios && !android

package rollout

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/daemon/internal/gitbin"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"golang.org/x/mod/modfile"
	"golang.org/x/sync/errgroup"
)

// split names the packages whose tests take longest in a row, nearly all of it waiting, and into how many parts that run at the same time their tests are divided. They start first. A package that is not here, or was renamed, is tested in one part after them.
var split = map[string]int{
	"github.com/yldm-ai/kaji/apps/cli":                            8,
	"github.com/yldm-ai/kaji/apps/cli/internal/daemoncmd":         6,
	"github.com/yldm-ai/kaji/packages/client":                     2,
	"github.com/yldm-ai/kaji/packages/daemon/agents/agentworker":  3,
	"github.com/yldm-ai/kaji/packages/daemon/agents/mcp":          2,
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers":    3,
	"github.com/yldm-ai/kaji/packages/daemon/agents/session":      4,
	"github.com/yldm-ai/kaji/packages/daemon/automation/schedule": 3,
	"github.com/yldm-ai/kaji/packages/daemon/plugins":             2,
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease":  1,
	"github.com/yldm-ai/kaji/packages/daemon/release/rollout":     3,
	"github.com/yldm-ai/kaji/packages/daemon/repo/git":            6,
	"github.com/yldm-ai/kaji/packages/daemon/server":              14,
	"github.com/yldm-ai/kaji/packages/daemon/system/datafile":     1,
	"github.com/yldm-ai/kaji/packages/daemon/workspace/scripts":   1,
}

// What the commands of a check are expected to take from the budget they share with the builds.
const (
	// testLinkMemory is for linking a test program with CGO_ENABLED=0 and without DWARF.
	testLinkMemory = 1 << 29
	// testMemory is for running one, with the daemons it starts.
	testMemory = 1 << 28
	// vetMemory is for each package that vet looks at.
	vetMemory = 1 << 28
)

// maxTemp is how long the path of the temporary directory of the tests may be. They put sockets below it, whose whole path may have 104 bytes on a Mac and 108 on Linux. The one a Mac gives its users has 48.
const maxTemp = 50

// killed is in the error of a command that was ended by the system, which does so when memory runs out. The go command says it of the compiler and the linker.
const killed = "signal: killed"

// maxReport limits what of a failed check is kept in the state and shown.
const maxReport = 4000

const (
	// checkAnswer is how much the go command and a test program may answer to a question. Half a list of packages would leave the others untested, so a longer one fails the check.
	checkAnswer = 256 << 20
	// checkMessages is how much is kept of the beginning, and again of the end, of each output of a program that the check runs. A test that prints in a loop ends only with its time.
	checkMessages = 4 << 20
)

// runKept runs cmd and keeps what it prints within limits. answer takes the whole standard output; it is nil for a program whose output only tells why it failed.
func runKept(cmd *exec.Cmd, answer *gitbin.Answer) error {
	stdout, stderr := &gitbin.Messages{Kept: checkMessages}, &gitbin.Messages{Kept: checkMessages}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if answer != nil {
		cmd.Stdout = io.MultiWriter(answer, stdout)
	}
	if err := cmd.Run(); err != nil {
		out := stdout.String() + stderr.String()
		text := report(out)
		if strings.Contains(out, killed) && !strings.Contains(text, killed) {
			text += "\n" + killed
		}
		return fmt.Errorf("%w: %s", err, text)
	}
	if answer != nil {
		return answer.Err(nil)
	}
	return nil
}

// testBinCacheLimit bounds the persistent compiled-test cache on the rollout host. A cache larger than this no longer pays back its disk use often enough to keep.
var testBinCacheLimit int64 = 2 << 30

// checkRetryBackoff and checkRetrySettleWait pace in-check retries when host pressure is elevated so load-sensitive tests do not immediately re-fail in the same spike.
var (
	checkRetryBackoff    = 15 * time.Second
	checkRetrySettleWait = time.Minute
)

// Check vets and tests the backend and the CLI of a fetched commit as the job "backend" of ci.yml does. The tests run in a clone, because some look at the history, and with an empty home, so that they cannot reach the Kaji, the sign-ins and the settings of the person who runs the rollout.
//
// A commit whose files are those of the last one that passed, apart from the ones that tested leaves out, passes without another run; about half of the merges change the desktop app only. For all others, go vet runs on every package and each package whose own code, transitive dependencies, package data files, or repo-level shared files changed compiles and runs in full; unchanged packages whose content-addressed pass key already succeeded are skipped. What was compiled is reused, for which -trimpath keeps the directory of the clone out of the key.
func (s Source) Check(ctx context.Context, commit string) error {
	return s.check(ctx, commit, closedChan)
}

var closedChan = func() <-chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}()

func (s Source) check(ctx context.Context, commit string, buildDone <-chan struct{}) error {
	tree, err := git(ctx, s.repo(), "-c", "core.quotePath=false", "ls-tree", "-r", commit)
	if err != nil {
		return err
	}
	version, err := exec.CommandContext(ctx, "go", "env", "GOVERSION").Output()
	if err != nil {
		return fmt.Errorf("go env: %w", err)
	}
	var untested []string
	sum := sha256.New()
	sum.Write(version)
	for line := range strings.Lines(tree) {
		if _, name, _ := strings.Cut(strings.TrimSpace(line), "\t"); tested(name) {
			_, _ = io.WriteString(sum, line)
		} else {
			untested = append(untested, name)
		}
	}
	key, passed := hex.EncodeToString(sum.Sum(nil)), filepath.Join(s.Dir, "checked")
	if last, err := os.ReadFile(passed); err == nil && string(last) == key {
		s.log("%s changes nothing that the tests of the backend and the CLI reach, and they passed before", short(commit))
		return nil
	}
	if err := s.runTests(ctx, commit, tree, key, untested, buildDone); err != nil {
		return err
	}
	return os.WriteFile(passed, []byte(key), 0o600)
}

// tested reports whether a file of the repository can matter to the tests of the backend and the CLI. The clone they run in lacks the others, so a test that needs one of those fails instead of missing a change of it.
func tested(name string) bool {
	if slices.Contains(devrelease.VersionFiles, name) {
		return true
	}
	if devrelease.IsClient(name) {
		return false
	}
	for _, dir := range []string{".agents/", ".claude/", "docs/"} {
		if strings.HasPrefix(name, dir) {
			return false
		}
	}
	return strings.Contains(name, "/") || !strings.HasSuffix(name, ".md")
}

// sparseTested matches tested so git checkout skips writing untested trees (the clients, docs and notes) only to delete them.
var sparseTested = "/*\n!/*.md\n!/.agents/\n!/.claude/\n!/docs/\n!/apps/\n/apps/cli/\n/" + strings.Join(devrelease.VersionFiles, "\n/") + "\n/" + strings.Join(devrelease.ToolDirs, "/\n/") + "/\n"

// testBinVersion tags the key of cached test programs so changing flags or key inputs invalidates old entries.
const testBinVersion = "testbin-v2\x00-trimpath\x00-ldflags=-s -w\x00CGO_ENABLED=0\x00"

// testPassVersion tags the key of per-package test pass markers so changing invalidation inputs re-runs affected packages.
const testPassVersion = "testpass-v2\x00"

// wholeTreeTestPkgs names packages whose tests inspect the entire git HEAD or compile other workspace packages without importing them (e.g. devrelease.PackDaemon compiles ./apps/cli). Their pass key includes the full tested tree hash so they always re-run when any tested file changes.
var wholeTreeTestPkgs = map[string]bool{
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease": true,
}

// moduleTestPkgs names packages whose tests build programs of other modules, which the dependencies of the package do not show (TestSignedIndexIsAccepted builds nsgo, and the tests of backendrelease sign with "go tool nsgo"). They run again when any go.mod or go.sum changes.
var moduleTestPkgs = map[string]bool{
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease": true,
	"github.com/yldm-ai/kaji/packages/daemon/release/rollout":        true,
}

// buildEnvKeys are the go env settings that affect the compiled bytes of a test program.
var buildEnvKeys = []string{"GOVERSION", "GOOS", "GOARCH", "GOAMD64", "GOARM", "GOARM64", "GO386", "GOMIPS", "GOMIPS64", "GOPPC64", "GORISCV64", "GOEXPERIMENT", "GOFLAGS"}

// checkWorkLocks lets one check per rollout directory reuse a persistent checkout so each commit updates only changed files instead of cloning and deleting the whole repository tree.
var checkWorkLocks sync.Map // clean dir -> chan struct{} (cap 1)

func (s Source) acquireCheckWork() (workDir string, release func(), reused bool) {
	if s.Dir == "" {
		return "", func() {}, false
	}
	key := filepath.Clean(s.Dir)
	chAny, _ := checkWorkLocks.LoadOrStore(key, make(chan struct{}, 1))
	ch := chAny.(chan struct{})
	select {
	case ch <- struct{}{}:
		return filepath.Join(s.Dir, "check-work"), func() { <-ch }, true
	default:
		return "", func() {}, false
	}
}

func (s Source) prepareCheckSource(ctx context.Context, src, commit string, reuse bool) error {
	configure := func() error {
		if _, err := git(ctx, src, "config", "core.sparseCheckout", "true"); err != nil {
			return err
		}
		return errors.Join(
			os.MkdirAll(filepath.Join(src, ".git", "info"), 0o700),
			os.WriteFile(filepath.Join(src, ".git", "info", "sparse-checkout"), []byte(sparseTested), 0o600),
		)
	}
	if reuse {
		if _, err := os.Stat(filepath.Join(src, ".git")); err == nil {
			if err := configure(); err == nil {
				if _, err := git(ctx, src, "checkout", "--quiet", "--force", "--detach", commit); err == nil {
					if _, err := git(ctx, src, "clean", "--quiet", "-fdx"); err == nil {
						return nil
					}
				}
			}
			// Fall back to a fresh clone if a killed check left the persistent checkout corrupted.
			_ = os.RemoveAll(src)
		}
	}
	if _, err := git(ctx, s.Dir, "clone", "--quiet", "--shared", "--no-checkout", s.repo(), src); err != nil {
		return err
	}
	if err := configure(); err != nil {
		return err
	}
	_, err := git(ctx, src, "checkout", "--quiet", "--detach", commit)
	return err
}

// runTests is Check without the shortcut, in a clone without the files untested.
func (s Source) runTests(ctx context.Context, commit, tree, treeKey string, untested []string, buildDone <-chan struct{}) error {
	dir, err := os.MkdirTemp(s.Dir, ".check-")
	if err != nil {
		return err
	}
	devrelease.MarkNoIndex(dir)
	defer func(dir string) {
		// A compiler that was stopped a moment ago may still write its last file.
		for range 50 {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}(dir)
	// Go sees the physical directory, also when the work directory is behind a symlink.
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return err
	}
	workDir, releaseWork, reuseWork := s.acquireCheckWork()
	defer releaseWork()
	src, home := filepath.Join(dir, "source"), filepath.Join(dir, "home")
	if reuseWork {
		if err := os.MkdirAll(workDir, 0o700); err != nil {
			return err
		}
		devrelease.MarkNoIndex(workDir)
		src = filepath.Join(workDir, "source")
	}
	files, temp, err := makeTemp(dir)
	if err != nil {
		return err
	}
	if filepath.Dir(temp) != dir {
		defer os.Remove(temp)
	}
	if err := errors.Join(os.Mkdir(home, 0o700), os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[user]\n\tname = Kaji\n\temail = rollout@example.invalid\n"), 0o600)); err != nil {
		return err
	}
	if err := s.prepareCheckSource(ctx, src, commit, reuseWork); err != nil {
		return err
	}
	if src, err = filepath.EvalSymlinks(src); err != nil {
		return err
	}
	for _, name := range untested {
		if err := os.Remove(filepath.Join(src, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}

	envArgs := append([]string{"env", "-json", "GOCACHE", "GOENV", "GOMODCACHE", "GOPATH"}, buildEnvKeys...)
	out, err := exec.CommandContext(ctx, "go", envArgs...).Output()
	if err != nil {
		return fmt.Errorf("go env: %w", err)
	}
	var goEnv map[string]string
	if err := jsonv2.Unmarshal(out, &goEnv, rolloutJSONUnmarshalOpts); err != nil {
		return fmt.Errorf("go env: %w", err)
	}
	env := slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "KAJI_") || strings.HasPrefix(v, "XDG_") || strings.HasPrefix(v, "GIT_") || strings.HasPrefix(v, "CGO_ENABLED=")
	})
	for _, name := range []string{"GOCACHE", "GOENV", "GOMODCACHE", "GOPATH"} {
		if value, ok := goEnv[name]; ok {
			env = append(env, name+"="+value)
		}
	}
	// Match BuildPlatforms (CGO_ENABLED=0) so compiled packages share GOCACHE and test binaries use the fast internal linker.
	env = append(env, "CGO_ENABLED=0", "HOME="+home, "TMPDIR="+temp, "GOTMPDIR="+files, "GOWORK="+filepath.Join(src, "go.work"))
	procs, memory := s.effectiveProcs(ctx, runtime.GOMAXPROCS(0)), s.memory
	if memory == nil {
		memory = devrelease.SharedBudget
	}
	// Bound per-shard GOMAXPROCS when running multiple test binaries concurrently so runnable threads stay within host capacity.
	testEnv := slices.DeleteFunc(slices.Clone(env), func(v string) bool {
		return strings.HasPrefix(v, "GOMAXPROCS=")
	})
	perTestProcs := 1
	if procs >= 4 {
		perTestProcs = 2
	}
	testEnv = append(testEnv, fmt.Sprintf("GOMAXPROCS=%d", perTestProcs))
	runIn := func(runEnv []string, dir string, answer *gitbin.Answer, name string, args ...string) error {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir, cmd.Env = dir, runEnv
		// The go command starts compilers, which must not outlive a check that ended early.
		procgroup.KillOnCancel(cmd)
		// What a test left running must not hold the rollout up. The go command waits as long.
		cmd.WaitDelay = time.Minute
		return runKept(cmd, answer)
	}
	run := func(args ...string) error {
		if err := runIn(env, src, nil, "go", args...); err != nil {
			return fmt.Errorf("go %s: %w", args[0], err)
		}
		return nil
	}
	list := func(args ...string) (string, error) {
		answer := gitbin.NewAnswer(checkAnswer)
		if err := runIn(env, src, answer, "go", append([]string{"list"}, args...)...); err != nil {
			return "", fmt.Errorf("go list: %w", err)
		}
		return answer.String(), nil
	}

	// The clients need private modules, but the tools remain in this workspace because this check is the release gate for them.
	if err := devrelease.DropModules(src, devrelease.IsClient); err != nil {
		return err
	}
	if err := run("mod", "edit", "-tool=github.com/nsgo-dev/nsgo/cmd/nsgo", "packages/daemon/go.mod"); err != nil {
		return err
	}
	modOut, err := list("-m", "-f", "{{.Path}}\t{{.Dir}}")
	if err != nil {
		return err
	}
	var packages, modPaths, modDirs []string
	for line := range strings.Lines(modOut) {
		modPath, modDir, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || modPath == "" {
			continue
		}
		packages = append(packages, modPath+"/...")
		modPaths = append(modPaths, modPath)
		modDirs = append(modDirs, modDir)
	}
	const listFormat = "{{.ImportPath}}\t{{.Dir}}\t{{.Standard}}\t{{if .Module}}{{.Module.Path}}@{{.Module.Version}}{{end}}\t{{or .TestGoFiles .XTestGoFiles | len}}\t{{join .Deps \"\x1f\"}}\t{{join .EmbedFiles \"\x1f\"}}\t{{join .TestEmbedFiles \"\x1f\"}}\t{{join .XTestEmbedFiles \"\x1f\"}}"
	listed, err := list(append([]string{"-test", "-deps", "-f", listFormat}, packages...)...)
	if err != nil {
		return err
	}
	pkgInfos, err := parseListInfos(listed)
	if err != nil {
		return err
	}
	baseHash, err := testBinBaseHash(goEnv, src, modDirs)
	if err != nil {
		return err
	}
	blobByPath, dirFiles := indexTree(tree)
	pkgDirs := map[string]bool{}
	for _, info := range pkgInfos {
		if !info.standard {
			if relDir, inside := relInside(src, info.dir); inside {
				pkgDirs[relDir] = true
			}
		}
	}
	sharedHash, pkgDataFiles := classifyTreeFiles(blobByPath, pkgDirs)
	modCache := goEnv["GOMODCACHE"]
	if real, err := filepath.EvalSymlinks(modCache); err == nil {
		modCache = real
	}
	cacheDir := filepath.Join(s.Dir, "test-bins")
	passDir := filepath.Join(s.Dir, "test-passed")
	testExt := ".test"
	if runtime.GOOS == "windows" {
		testExt = ".test.exe"
	}

	// Unchanged packages whose passKey already passed are skipped (go vet still checks every package); affected packages reuse cached test binaries when only data/shared files changed, or compile in groups so each basename appears once per go test -c call.
	type program struct {
		pkg, dir, path, key, passKey string
	}
	var ready []program
	var groups [][]program
	activeKeys := map[string]bool{}
	activePassKeys := map[string]bool{}
	cachedCount, skippedCount := 0, 0
	for _, info := range pkgInfos {
		if !info.hasTests || strings.Contains(info.importPath, " [") || strings.HasSuffix(info.importPath, ".test") {
			continue
		}
		if _, inside := relInside(src, info.dir); !inside || !inModules(info.importPath, modPaths) {
			continue
		}
		key := testBinaryKey(baseHash, info.importPath, pkgInfos, src, modCache, blobByPath, dirFiles)
		if key != "" {
			activeKeys[key+testExt] = true
		}
		passKey := testPassKey(info.importPath, key, sharedHash, treeKey, pkgInfos, src, blobByPath, pkgDataFiles)
		if passKey != "" {
			activePassKeys[passKey] = true
			if st, err := os.Stat(filepath.Join(passDir, passKey)); err == nil && st.Mode().IsRegular() {
				skippedCount++
				continue
			}
		}
		if key != "" {
			cachedPath := filepath.Join(cacheDir, key+testExt)
			if st, err := os.Stat(cachedPath); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
				_ = os.Chtimes(cachedPath, time.Now(), time.Now())
				ready = append(ready, program{pkg: info.importPath, dir: info.dir, path: cachedPath, key: key, passKey: passKey})
				cachedCount++
				continue
			}
		}
		// Give each package its own compile job. The shared Go cache prevents duplicate dependency work while independent links can use separate memory lanes.
		i := len(groups)
		folder := func() string { return filepath.Join(dir, "bin", strconv.Itoa(i)) }
		file := path.Base(info.importPath) + testExt
		groups = append(groups, []program{{pkg: info.importPath, dir: info.dir, path: filepath.Join(folder(), file), key: key, passKey: passKey}})
	}

	// again holds what failed once, to be repeated when nothing else of the check runs.
	type repeat struct {
		pkg            string
		first          error
		run            func() error
		pressureReason string
	}
	var (
		mu              sync.Mutex
		again           []repeat
		pkgRemaining    = map[string]int{}
		pkgFailedShards = map[string]int{}
		vet             sync.WaitGroup
		tests           errgroup.Group
		// The part that took longest is where the next minute is to be found.
		longest time.Duration
		slowest string
	)
	// A failure that is not repeated ends the rest, and is the one to tell about.
	ctx, fail := context.WithCancelCause(ctx)
	defer fail(nil)
	compileLanes := func() int {
		cur := s.effectiveProcs(ctx, runtime.GOMAXPROCS(0))
		select {
		case <-buildDone:
			return max(1, cur)
		default:
			// The builds for the platforms, beside this, get the other half of the processors.
			return max(1, cur/2)
		}
	}
	// What starts while the disk is full fails for that, twice in a row if it stays so. Only one waits, and tells about it. A busy host does not hold back what has begun (see Source.waitToBuild).
	var waiting sync.Mutex
	room := func() error {
		waiting.Lock()
		defer waiting.Unlock()
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		err := s.waitToCheck(ctx, commit, dir)
		if err != nil {
			fail(err)
		}
		return err
	}
	// takeTest takes the memory for a test program once the disk has room for it, and does not keep the memory from others while it waits.
	takeTest := func() (giveBack func(), err error) {
		for {
			_, giveBack, err := memory.Take(ctx, 1, testMemory)
			if err != nil {
				return nil, err
			}
			if _, ok := s.checkSpace(commit, dir); ok {
				return giveBack, nil
			}
			giveBack()
			if err := room(); err != nil {
				return nil, err
			}
		}
	}
	startVet := sync.OnceFunc(func() {
		vet.Go(func() {
			lanes, giveBack, err := memory.Take(ctx, compileLanes(), vetMemory)
			if err != nil {
				return
			}
			defer giveBack()
			if err := run(append([]string{"vet", fmt.Sprintf("-p=%d", lanes), "-trimpath"}, packages...)...); err != nil {
				fail(err)
			}
		})
	})

	// When test programs need compiling, wait for BuildPlatforms to finish populating GOCACHE so both commands do not compile the same changed packages twice in parallel and go test -c can use all lanes.
	if len(groups) > 0 {
		select {
		case <-buildDone:
		case <-ctx.Done():
			fail(context.Cause(ctx))
		}
	}

	// Vet and test compilation are independent checks. Start vet now so it overlaps the test links instead of waiting behind them.
	if room() == nil {
		startVet()
	}

	// Compile uncached test programs concurrently. Each package has its own output directory and takes one memory lane; the shared Go cache keeps dependency compilation from being repeated.
	began, compiledCount := time.Now(), 0
	allCompiled := ctx.Err() == nil
	compileLimit := max(1, min(len(groups), memory.Lanes(ctx, s.effectiveProcs(ctx, runtime.GOMAXPROCS(0)), testLinkMemory)))
	compiledGroups := make([][]program, len(groups))
	var compiling errgroup.Group
	compiling.SetLimit(compileLimit)
	for i, group := range groups {
		i, group := i, group
		compiling.Go(func() error {
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			if err := room(); err != nil {
				return err
			}
			folder := filepath.Dir(group[0].path)
			if err := os.MkdirAll(folder, 0o700); err != nil {
				return err
			}
			_, giveBack, err := memory.Take(ctx, 1, testLinkMemory)
			if err != nil {
				return err
			}
			// Omit DWARF and symbol tables (-s -w) so linking is fast and lean; .gopclntab stays intact for stack traces.
			runErr := run("test", "-p=1", "-trimpath", "-ldflags=-s -w", "-c", "-o", folder+string(filepath.Separator), group[0].pkg)
			giveBack()
			if runErr != nil {
				return runErr
			}
			compiledGroups[i] = group
			return nil
		})
	}
	if err := compiling.Wait(); err != nil {
		allCompiled = false
		fail(err)
	} else {
		for _, group := range compiledGroups {
			for _, p := range group {
				if p.key != "" {
					if cachedPath, err := saveTestBin(cacheDir, p.key+testExt, p.path); err == nil {
						p.path = cachedPath
					}
				}
				ready = append(ready, p)
			}
			compiledCount += len(group)
		}
	}
	compiled := time.Now()

	// Launch the heaviest split packages first (longest-processing-time-first) so the critical path starts immediately.
	slices.SortFunc(ready, func(a, b program) int {
		if c := cmp.Compare(split[b.pkg], split[a.pkg]); c != 0 {
			return c
		}
		return cmp.Compare(a.pkg, b.pkg)
	})
	// Test programs wait more than they compute, so a busy host takes half as many of them as it has processors. Fewer would take several times as long, and the next merges wait for that.
	tests.SetLimit(max(1, memory.Lanes(ctx, max(s.effectiveProcs(ctx, runtime.GOMAXPROCS(0)), runtime.GOMAXPROCS(0)/2), testMemory)))
	for _, p := range ready {
		if ctx.Err() != nil {
			break
		}
		parts := []string{"-test.run=."}
		if n := split[p.pkg]; n > 1 {
			names := gitbin.NewAnswer(checkAnswer)
			if err := runIn(testEnv, p.dir, names, p.path, "-test.list=."); err != nil {
				fail(fmt.Errorf("list the tests of %s: %w", p.pkg, err))
				break
			}
			parts = divide(testNames(names.String()), n)
		}
		mu.Lock()
		pkgRemaining[p.pkg] = len(parts)
		mu.Unlock()
		for _, only := range parts {
			if ctx.Err() != nil {
				break
			}
			pkg, dir, bin, passKey, flag := p.pkg, p.dir, p.path, p.passKey, only
			test := func() error {
				if err := runIn(testEnv, dir, nil, bin, "-test.paniconexit0", "-test.timeout=15m", flag); err != nil {
					return fmt.Errorf("go test %s: %w", pkg, err)
				}
				return nil
			}
			tests.Go(func() error {
				giveBack, err := takeTest()
				if err != nil {
					return nil // something else ended the check
				}
				defer giveBack()
				prePressure, preActive := s.pressureActive(ctx)
				began := time.Now()
				err = test()
				var pressureReason string
				if err != nil {
					if postPressure, postActive := s.pressureActive(ctx); postActive {
						pressureReason = postPressure.Reason
					} else if preActive {
						pressureReason = prePressure.Reason
					}
				}
				mu.Lock()
				defer mu.Unlock()
				if d := time.Since(began); d > longest {
					longest, slowest = d, pkg
				}
				pkgRemaining[pkg]--
				if err != nil {
					pkgFailedShards[pkg]++
					again = append(again, repeat{pkg: pkg, first: err, run: test, pressureReason: pressureReason})
				} else if pkgRemaining[pkg] == 0 && pkgFailedShards[pkg] == 0 && passKey != "" {
					_ = saveTestPass(passDir, passKey)
				}
				return nil
			})
		}
	}
	_ = tests.Wait()
	ran := time.Now()
	vet.Wait()
	s.log("%s: %d test programs (%d compiled, %d cached, %d unchanged) were ready after %s and ended after %s, the longest part took %s for %s, and vet %s more", short(commit), len(ready)+skippedCount, compiledCount, cachedCount, skippedCount, compiled.Sub(began).Round(time.Second), ran.Sub(began).Round(time.Second), longest.Round(time.Second), slowest, time.Since(ran).Round(time.Second))
	// The programs that are repeated still have to be there.
	defer func() {
		if allCompiled && len(activeKeys) > 0 {
			pruneTestBins(cacheDir, activeKeys, testBinCacheLimit)
		}
	}()
	// A test that fails now and then must not keep a release from everybody until the next merge. Under host pressure, pause to let load settle before repeating; if it still fails, return a retryable error so the runner retries with backoff instead of abandoning the rollout. Its package is not remembered as passed, so the next commit runs it again.
	for _, r := range again {
		// Before the wait, so that the log says what it is for.
		s.log("%s: the tests of %s failed and are repeated: %v", short(commit), r.pkg, r.first)
	}
	for _, r := range again {
		if ctx.Err() != nil {
			break
		}
		retryPressure := r.pressureReason
		if p, active := s.pressureActive(ctx); active {
			if retryPressure == "" {
				retryPressure = p.Reason
			}
			if err := s.waitForPressureSettle(ctx, commit, checkRetrySettleWait); err != nil {
				fail(err)
				break
			}
		} else if retryPressure != "" && checkRetryBackoff > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(checkRetryBackoff):
			}
		}
		giveBack, err := takeTest()
		if err != nil {
			break
		}
		err = r.run()
		giveBack()
		if err != nil {
			if p, active := s.pressureActive(ctx); active && retryPressure == "" {
				retryPressure = p.Reason
			}
			if retryPressure != "" {
				return retryableBuildError{
					reason:        fmt.Sprintf("check %s failed under host pressure (%s): %s", r.pkg, retryPressure, firstLine(err.Error())),
					cause:         err,
					loadSensitive: true,
				}
			}
			if isLoadSensitiveFailure(err) {
				return retryableBuildError{
					reason:        fmt.Sprintf("check %s timed out or was interrupted: %s", r.pkg, firstLine(err.Error())),
					cause:         err,
					loadSensitive: true,
				}
			}
			return retryableBuildError{
				reason:     fmt.Sprintf("check %s failed: %s", r.pkg, firstLine(err.Error())),
				cause:      err,
				maxRetries: defaultCheckFailureRetries,
			}
		}
		s.log("%s: the tests of %s failed once and passed when they were repeated", short(commit), r.pkg)
	}
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if allCompiled && len(activePassKeys) > 0 {
		pruneTestBins(passDir, activePassKeys, testBinCacheLimit)
	}
	return nil
}

type listPkgInfo struct {
	importPath      string
	dir             string
	standard        bool
	module          string
	hasTests        bool
	deps            []string
	embedFiles      []string
	testEmbedFiles  []string
	xTestEmbedFiles []string
}

func parseListInfos(out string) (map[string]listPkgInfo, error) {
	infos := map[string]listPkgInfo{}
	splitList := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.Split(s, "\x1f")
	}
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 9 {
			return nil, fmt.Errorf("go list: unexpected line %q", line)
		}
		infos[f[0]] = listPkgInfo{
			importPath:      f[0],
			dir:             f[1],
			standard:        f[2] == "true",
			module:          f[3],
			hasTests:        f[4] != "0",
			deps:            splitList(f[5]),
			embedFiles:      splitList(f[6]),
			testEmbedFiles:  splitList(f[7]),
			xTestEmbedFiles: splitList(f[8]),
		}
	}
	return infos, nil
}

// moduleFile reports whether name is a go.mod or go.sum.
func moduleFile(name string) bool { return path.Base(name) == "go.mod" || path.Base(name) == "go.sum" }

// buildSettings returns what the go.mod in data says about how packages are built. The modules that it requires are left out, because the key of a package has the versions of those that it imports: half of the merges upgrade some module, and would otherwise run every test.
func buildSettings(file string, data []byte) ([]byte, error) {
	mod, err := modfile.Parse(file, data, nil)
	if err != nil {
		return nil, err
	}
	kept := &modfile.File{Syntax: &modfile.FileSyntax{}}
	if mod.Module != nil {
		err = kept.AddModuleStmt(mod.Module.Mod.Path)
	}
	if mod.Go != nil {
		err = errors.Join(err, kept.AddGoStmt(mod.Go.Version))
	}
	if mod.Toolchain != nil {
		err = errors.Join(err, kept.AddToolchainStmt(mod.Toolchain.Name))
	}
	for _, g := range mod.Godebug {
		err = errors.Join(err, kept.AddGodebug(g.Key, g.Value))
	}
	for _, r := range mod.Replace {
		err = errors.Join(err, kept.AddReplace(r.Old.Path, r.Old.Version, r.New.Path, r.New.Version))
	}
	if err != nil {
		return nil, err
	}
	return kept.Format()
}

func testBinBaseHash(goEnv map[string]string, src string, modDirs []string) ([]byte, error) {
	sum := sha256.New()
	_, _ = io.WriteString(sum, testBinVersion)
	for _, k := range buildEnvKeys {
		_, _ = fmt.Fprintf(sum, "env:%s=%s\x00", k, goEnv[k])
	}
	metaFiles := []string{filepath.Join(src, "go.work")}
	for _, dir := range modDirs {
		metaFiles = append(metaFiles, filepath.Join(dir, "go.mod"))
	}
	slices.Sort(metaFiles)
	metaFiles = slices.Compact(metaFiles)
	for _, file := range metaFiles {
		data, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if filepath.Base(file) == "go.mod" {
			if data, err = buildSettings(file, data); err != nil {
				return nil, err
			}
		}
		rel, _ := filepath.Rel(src, file)
		_, _ = fmt.Fprintf(sum, "meta:%s:%d\x00", filepath.ToSlash(rel), len(data))
		sum.Write(data)
	}
	return sum.Sum(nil), nil
}

func indexTree(tree string) (blobByPath map[string]string, dirFiles map[string][]string) {
	blobByPath = map[string]string{}
	dirFiles = map[string][]string{}
	for line := range strings.Lines(tree) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		_, name, ok := strings.Cut(trimmed, "\t")
		if !ok || !tested(name) {
			continue
		}
		blobByPath[name] = trimmed
		dir := path.Dir(name)
		dirFiles[dir] = append(dirFiles[dir], name)
	}
	for dir := range dirFiles {
		slices.Sort(dirFiles[dir])
	}
	return blobByPath, dirFiles
}

func relInside(root, target string) (string, bool) {
	if root == "" || target == "" {
		return "", false
	}
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func inModules(importPath string, modPaths []string) bool {
	for _, m := range modPaths {
		if importPath == m || strings.HasPrefix(importPath, m+"/") {
			return true
		}
	}
	return false
}

// testBinaryKey returns a content-addressed key for pkg's compiled test binary, or "" if any dependency cannot be hashed safely.
func testBinaryKey(baseHash []byte, pkg string, infos map[string]listPkgInfo, src, modCache string, blobByPath map[string]string, dirFiles map[string][]string) string {
	mainInfo, ok := infos[pkg+".test"]
	if !ok {
		return ""
	}
	sum := sha256.New()
	sum.Write(baseHash)
	_, _ = fmt.Fprintf(sum, "pkg:%s\x00", pkg)
	deps := slices.Clone(mainInfo.deps)
	slices.Sort(deps)
	for _, depPath := range deps {
		dep, ok := infos[depPath]
		if !ok {
			return ""
		}
		_, _ = fmt.Fprintf(sum, "dep:%s|%s|%t\x00", dep.importPath, dep.module, dep.standard)
		if dep.standard {
			continue
		}
		if relDir, inside := relInside(src, dep.dir); inside {
			_, _ = fmt.Fprintf(sum, "dir:%s\x00", relDir)
			for _, f := range dirFiles[relDir] {
				if moduleFile(f) {
					continue
				}
				_, _ = io.WriteString(sum, blobByPath[f])
				_, _ = io.WriteString(sum, "\n")
			}
			for _, embeds := range [][]string{dep.embedFiles, dep.testEmbedFiles, dep.xTestEmbedFiles} {
				if len(embeds) == 0 {
					continue
				}
				sorted := slices.Clone(embeds)
				slices.Sort(sorted)
				for _, rel := range sorted {
					full := path.Join(relDir, filepath.ToSlash(rel))
					if line, ok := blobByPath[full]; ok {
						_, _ = fmt.Fprintf(sum, "embed:%s\x00", line)
						continue
					}
					data, err := os.ReadFile(filepath.Join(dep.dir, filepath.FromSlash(rel)))
					if err != nil {
						return ""
					}
					h := sha256.Sum256(data)
					_, _ = fmt.Fprintf(sum, "embed:%s:%x\x00", full, h)
				}
			}
			continue
		}
		if _, inMod := relInside(modCache, dep.dir); inMod {
			continue
		}
		return ""
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// classifyTreeFiles partitions non-package files into repo-level shared files (which can affect any test reading outside its package, such as .github/scripts/* or the desktop app's nsgo.yaml) and per-package data subtrees (such as testdata/** inside a package directory). Which directories hold packages, and which of these have tests, counts as shared as well: some tests look at the layout of the repository, and it seldom changes.
func classifyTreeFiles(blobByPath map[string]string, pkgDirs map[string]bool) (sharedHash []byte, pkgDataFiles map[string][]string) {
	pkgDataFiles = map[string][]string{}
	var shared []string
	withTests := map[string]bool{}
	for name := range blobByPath {
		dir := path.Dir(name)
		if pkgDirs[dir] {
			withTests[dir] = withTests[dir] || strings.HasSuffix(name, "_test.go")
			continue
		}
		owner := ""
		for cur := dir; cur != "." && cur != "/"; cur = path.Dir(cur) {
			if pkgDirs[cur] {
				owner = cur
				break
			}
		}
		if owner != "" {
			pkgDataFiles[owner] = append(pkgDataFiles[owner], name)
		} else if name != "go.work.sum" && !moduleFile(name) {
			shared = append(shared, name)
		}
	}
	slices.Sort(shared)
	sum := sha256.New()
	for _, f := range shared {
		_, _ = io.WriteString(sum, blobByPath[f])
		_, _ = io.WriteString(sum, "\n")
	}
	for _, dir := range slices.Sorted(maps.Keys(withTests)) {
		_, _ = fmt.Fprintf(sum, "package:%s:%t\x00", dir, withTests[dir])
	}
	for dir := range pkgDataFiles {
		slices.Sort(pkgDataFiles[dir])
	}
	return sum.Sum(nil), pkgDataFiles
}

// testPassKey returns a content-addressed key covering every input that can affect pkg's test outcome: its compiled binary key, all non-package data subtrees under pkg and its local dependencies, all repo-level shared files, and (for wholeTreeTestPkgs) the full tested tree hash.
func testPassKey(pkg, binKey string, sharedHash []byte, treeKey string, infos map[string]listPkgInfo, src string, blobByPath map[string]string, pkgDataFiles map[string][]string) string {
	if binKey == "" {
		return ""
	}
	mainInfo, ok := infos[pkg+".test"]
	if !ok {
		return ""
	}
	sum := sha256.New()
	_, _ = io.WriteString(sum, testPassVersion)
	_, _ = fmt.Fprintf(sum, "bin:%s\x00", binKey)
	sum.Write(sharedHash)
	deps := slices.Clone(mainInfo.deps)
	slices.Sort(deps)
	for _, depPath := range deps {
		dep, ok := infos[depPath]
		if !ok || dep.standard {
			continue
		}
		if relDir, inside := relInside(src, dep.dir); inside {
			for _, f := range pkgDataFiles[relDir] {
				_, _ = io.WriteString(sum, blobByPath[f])
				_, _ = io.WriteString(sum, "\n")
			}
		}
	}
	// The tests of a package can read the module files beside it, as those of no other do.
	own, _ := relInside(src, infos[pkg].dir)
	for _, f := range slices.Sorted(maps.Keys(blobByPath)) {
		if moduleFile(f) && (moduleTestPkgs[pkg] || path.Dir(f) == own) {
			_, _ = fmt.Fprintf(sum, "module:%s\x00", blobByPath[f])
		}
	}
	if wholeTreeTestPkgs[pkg] {
		_, _ = fmt.Fprintf(sum, "tree:%s\x00", treeKey)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func saveTestPass(passDir, key string) error {
	if err := os.MkdirAll(passDir, 0o700); err != nil {
		return err
	}
	dst := filepath.Join(passDir, key)
	if st, err := os.Stat(dst); err == nil && st.Mode().IsRegular() {
		return nil
	}
	tmp, err := os.CreateTemp(passDir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func saveTestBin(cacheDir, name, compiledPath string) (string, error) {
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return "", err
	}
	dst := filepath.Join(cacheDir, name)
	if st, err := os.Stat(dst); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
		return dst, nil
	}
	tmp, err := os.CreateTemp(cacheDir, ".tmp-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(tmpPath)
	if err := os.Link(compiledPath, tmpPath); err != nil {
		if err := copyFile(tmpPath, compiledPath, cacheDir); err != nil {
			_ = os.Remove(tmpPath)
			return "", err
		}
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return dst, nil
}

func pruneTestBins(cacheDir string, keep map[string]bool, limit int64) {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return
	}
	type cached struct {
		name    string
		size    int64
		modTime time.Time
	}
	var cachedFiles []cached
	var total int64
	for _, e := range entries {
		if !keep[e.Name()] {
			_ = os.Remove(filepath.Join(cacheDir, e.Name()))
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		cachedFiles = append(cachedFiles, cached{name: e.Name(), size: info.Size(), modTime: info.ModTime()})
		total += info.Size()
	}
	if total <= limit {
		return
	}
	slices.SortFunc(cachedFiles, func(a, b cached) int {
		if c := a.modTime.Compare(b.modTime); c != 0 {
			return c
		}
		return cmp.Compare(a.name, b.name)
	})
	for _, e := range cachedFiles {
		if total <= limit {
			break
		}
		if err := os.Remove(filepath.Join(cacheDir, e.name)); err == nil {
			total -= e.size
		}
	}
}

// makeTemp makes the directory for temporary files in dir, the one of the check, where they lie on the disk and go with the check. The temporary directory of the system can be in memory. temp is the same directory by a path that is short enough for the sockets of the tests: a link in linkDir when dir is too long. The caller removes that.
func makeTemp(dir string) (files, temp string, err error) {
	files = filepath.Join(dir, "t")
	if err := os.Mkdir(files, 0o700); err != nil || len(files) <= maxTemp {
		return files, files, err
	}
	// The name is free as soon as the empty directory that reserved it is gone.
	if temp, err = os.MkdirTemp(linkDir, linkPrefix); err != nil {
		return "", "", err
	}
	if err := errors.Join(os.Remove(temp), os.Symlink(files, temp)); err != nil {
		return "", "", err
	}
	return files, temp, nil
}

// linkDir has the links of makeTemp, whose names start with linkPrefix. The temporary directory of a user of a Mac has a long path itself.
const linkDir, linkPrefix = "/tmp", "kaji-check-"

// Sweep removes what a rollout that was killed left in its directory dir, which can be gigabytes. The caller holds Lock.
func Sweep(dir string) error {
	var left []string
	for _, pattern := range []string{".check-*", "test-bins/.tmp-*", "test-passed/.tmp-*", "builds/*/.source-*", "builds/*/.temp-*", "builds/*/release/.source-*", "builds/*/release/.temp-*"} {
		found, _ := fs.Glob(os.DirFS(dir), pattern)
		for _, name := range found {
			left = append(left, filepath.Join(dir, name))
		}
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		links, _ := fs.Glob(os.DirFS(linkDir), linkPrefix+"*")
		for _, name := range links {
			link := filepath.Join(linkDir, name)
			if to, err := os.Readlink(link); err == nil && strings.HasPrefix(to, filepath.Join(real, ".check-")) {
				left = append(left, link)
			}
		}
	}
	var errs []error
	for _, name := range left {
		errs = append(errs, os.RemoveAll(name))
	}
	return errors.Join(errs...)
}

func (s Source) log(format string, args ...any) {
	if s.Log != nil {
		s.Log(format, args...)
	}
}

// testNames returns what a test program runs by default, from the output of its flag -test.list.
func testNames(list string) []string {
	return slices.DeleteFunc(strings.Fields(list), func(name string) bool { return strings.HasPrefix(name, "Benchmark") })
}

// divide returns a flag for each of up to n runs of a test program that together run every test once. The last one leaves out what the others run instead of naming its own, so that no test can be missed.
func divide(tests []string, n int) []string {
	n = max(1, min(n, len(tests)))
	groups := make([][]string, n)
	for i, name := range tests {
		groups[i%n] = append(groups[i%n], name)
	}
	var flags, others []string
	for _, names := range groups[:n-1] {
		flags = append(flags, "-test.run=^("+strings.Join(names, "|")+")$")
		others = append(others, names...)
	}
	if len(others) == 0 {
		return []string{"-test.run=."}
	}
	return append(flags, "-test.skip=^("+strings.Join(others, "|")+")$")
}

// report leaves out what the go command says about downloads, and what tests printed before the first failure.
func report(out string) string {
	var b strings.Builder
	for line := range strings.Lines(out) {
		if !strings.HasPrefix(line, "go: downloading ") {
			b.WriteString(line)
		}
	}
	text := strings.TrimSpace(b.String())
	if i := strings.Index("\n"+text, "\n--- FAIL"); i >= 0 {
		text = text[i:]
	}
	if len(text) > maxReport {
		text = strings.ToValidUTF8(text[:maxReport], "") + "\n(more was left out)"
	}
	return text
}
