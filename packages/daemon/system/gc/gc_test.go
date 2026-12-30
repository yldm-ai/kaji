//go:build !js && !ios && !android

package gc

import (
	"bufio"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

func write(t *testing.T, path string, size int, at time.Time) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	touch(t, path, at)
	return path
}

func touch(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func builds() (time.Time, bool) { return time.Time{}, true }
func rests() (time.Time, bool)  { return time.Time{}, false }

func gone(path string) bool {
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

func entry(dir string, n int, kind string) string {
	hash := fmt.Sprintf("%02x%062x", n, n)
	return filepath.Join(dir, hash[:2], hash+kind)
}

func TestPruneCacheRemovesTheLeastRecentlyUsed(t *testing.T) {
	now, ctx := time.Now(), context.Background()
	const block = 4096
	dir := t.TempDir()
	// Ten entries of a block each, used 0 to 9 days ago.
	var entries []string
	for i := range 10 {
		entries = append(entries, write(t, entry(dir, i, "-d"), 100, now.Add(-time.Duration(i)*24*time.Hour)))
	}
	// Go keeps an executable in a directory.
	program := entry(dir, 200, "-d")
	write(t, filepath.Join(program, "tool"), block, now.Add(-20*24*time.Hour))
	touch(t, program, now.Add(-20*24*time.Hour))
	ancient := now.Add(-1000 * time.Hour)
	others := []string{
		write(t, filepath.Join(dir, "README"), 10, ancient),
		write(t, filepath.Join(dir, "trim.txt"), 10, ancient),
		write(t, filepath.Join(dir, "00", "notes-d"), 10, ancient),
		write(t, filepath.Join(dir, "fuzz", "case"), 10, ancient),
		write(t, filepath.Join(dir, "01", strings.Repeat("0", 64)+"-d"), 10, ancient),
	}

	if res, err := PruneCache(ctx, dir, 100*block, 0, now, nil, false); err != nil || res.Files != 0 || res.Total != 11*block {
		t.Fatalf("a small cache: %+v, %v", res, err)
	}
	plan, err := PruneCache(ctx, dir, 8*block, 0, now, nil, true)
	if err != nil || plan.Files != 3 || plan.Bytes != 3*block {
		t.Fatalf("dry run: %+v, %v", plan, err)
	}
	if gone(program) || gone(entries[9]) {
		t.Fatal("a dry run removed something")
	}
	if res, err := PruneCache(ctx, dir, 8*block, 0, now, nil, false); err != nil || res != plan {
		t.Fatalf("removed %+v, %v; the dry run said %+v", res, err, plan)
	}
	if !gone(program) || !gone(entries[9]) || !gone(entries[8]) || gone(entries[7]) {
		t.Fatal("not the least recently used entries went")
	}
	// A low disk takes more than the limit asks for.
	if res, err := PruneCache(ctx, dir, 100*block, 2*block, now, nil, false); err != nil || res.Files != 2 || !gone(entries[6]) || gone(entries[5]) {
		t.Fatalf("low disk: %+v, %v", res, err)
	}
	// What a build may be using stays, however little is allowed.
	if res, err := PruneCache(ctx, dir, 0, 1<<40, now, nil, false); err != nil || res.Files != 5 || res.Short == 0 || gone(entries[0]) {
		t.Fatalf("everything: %+v, %v", res, err)
	}
	for _, path := range others {
		if gone(path) {
			t.Errorf("%s is no cache entry and is gone", path)
		}
	}
}

// Go refreshes the time of an entry at most hourly, so one that looks 59 minutes old may have been read a moment ago. A shorter grace on a low disk once took the standard library from a release that was compiling.
func TestPruneCacheGrace(t *testing.T) {
	now, ctx := time.Now(), context.Background()
	const block = 4096
	for _, c := range []struct {
		name        string
		limit, free int64
		// goes is how many of the oldest entries are removed.
		goes  int
		short int64
	}{
		{"over the limit", block, 0, 2, 3 * block},
		{"low disk", 100 * block, block, 1, 0},
		{"low disk that is short of everything", 100 * block, 100 * block, 2, 98 * block},
		{"both", block, 3 * block, 2, 3 * block},
	} {
		dir := t.TempDir()
		var entries []string
		for i, minutes := range []int{180, 121, 119, 59, 31, 0} {
			entries = append(entries, write(t, entry(dir, i, "-d"), 100, now.Add(-time.Duration(minutes)*time.Minute)))
		}
		plan, err := PruneCache(ctx, dir, c.limit, c.free, now, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		res, err := PruneCache(ctx, dir, c.limit, c.free, now, nil, false)
		if err != nil || res != plan || res.Files != c.goes || res.Short != c.short {
			t.Errorf("%s: %+v, %v; the dry run said %+v", c.name, res, err, plan)
		}
		for i, path := range entries {
			if gone(path) != (i < c.goes) {
				t.Errorf("%s: entry %d gone = %v", c.name, i, gone(path))
			}
		}
	}
}

// A low disk once took the standard library from releases that were compiling, also because the cache was over its limit.
func TestPruneCacheKeepsWhatABuildMayHaveRead(t *testing.T) {
	const block = 4096
	now := time.Now()
	for _, c := range []struct {
		name  string
		since time.Time
		goes  int
	}{
		{"it began ten minutes ago", now.Add(-10 * time.Minute), 3},
		{"it began just now", now, 4},
		{"it began after the clean-up did", now.Add(time.Minute), 4},
		{"it has run for longer than the grace", now.Add(-48 * time.Hour), 2},
		{"nobody knows since when", time.Time{}, 2},
	} {
		dir := t.TempDir()
		var entries []string
		for i, minutes := range []int{180, 125, 75, 64, 55, 0} {
			entries = append(entries, write(t, entry(dir, i, "-d"), block, now.Add(-time.Duration(minutes)*time.Minute)))
		}
		building := func() (time.Time, bool) { return c.since, true }
		// Both the limit and the disk ask for everything.
		plan, err := PruneCache(t.Context(), dir, 0, 100*block, now, building, true)
		if err != nil {
			t.Fatal(err)
		}
		res, err := PruneCache(t.Context(), dir, 0, 100*block, now, building, false)
		if err != nil || res != plan || res.Files != c.goes || res.Short != int64(100-c.goes)*block {
			t.Errorf("%s: %+v, %v; the dry run said %+v", c.name, res, err, plan)
		}
		for i, path := range entries {
			if gone(path) != (i < c.goes) {
				t.Errorf("%s: entry %d gone = %v", c.name, i, gone(path))
			}
		}
	}
}

// An executable that root put there with sudo cannot be removed, now or later, so it is no error.
func TestPruneCachePassesOverWhatIsNotOurs(t *testing.T) {
	if os.Geteuid() <= 0 {
		t.Skip("needs a user whom permissions stop")
	}
	now := time.Now()
	old := now.Add(-100 * time.Hour)
	dir := t.TempDir()
	program := entry(dir, 1, "-d")
	write(t, filepath.Join(program, "tool"), 10, old)
	touch(t, program, old)
	if err := os.Chmod(program, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(program, 0o700) })
	ours := write(t, entry(dir, 2, "-d"), 10, old)
	res, err := PruneCache(context.Background(), dir, 1, 0, now, nil, false)
	if err != nil || res.Files != 1 || !gone(ours) || gone(program) {
		t.Fatalf("%+v, %v", res, err)
	}
}

// A daemon that the system started may not find the go command. The cache is then where `go env -w` moved it, such as beside the checkouts of a build machine, and the one from before it moved still takes space.
func TestBuildCachesWithoutTheGoCommand(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HOME", "LocalAppData", "AppData"} {
		t.Setenv(name, home)
	}
	for _, name := range []string{"PATH", "GOCACHE", "GOENV", "GOLANGCI_LINT_CACHE", "XDG_CACHE_HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(name, "")
	}
	user, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	before, moved := filepath.Join(user, "go-build"), filepath.Join(home, "rbuild-sys", "gocache")
	for _, dir := range []string{before, moved, filepath.Join(config, "go")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if got := BuildCaches(context.Background()); !slices.Equal(got, []string{before}) {
		t.Fatalf("without settings: %v", got)
	}
	settings := "# GOCACHE=/nowhere\nGOFLAGS=-trimpath\nGOCACHE=" + moved + "\n"
	if err := os.WriteFile(filepath.Join(config, "go", "env"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := BuildCaches(context.Background()); !slices.Equal(got, []string{moved, before}) {
		t.Fatalf("moved by go env -w: %v", got)
	}
	t.Setenv("GOENV", "off")
	if got := BuildCaches(context.Background()); !slices.Equal(got, []string{before}) {
		t.Fatalf("with the settings off: %v", got)
	}
}

func TestPruneCacheDoesNotFollowLinks(t *testing.T) {
	now := time.Now()
	dir, outside := t.TempDir(), t.TempDir()
	file := write(t, entry(outside, 1, "-d"), 10, now.Add(-100*time.Hour))
	if err := os.Symlink(filepath.Dir(file), filepath.Join(dir, "01")); err != nil {
		t.Skip(err)
	}
	if res, err := PruneCache(context.Background(), dir, 0, 1<<40, now, nil, false); err != nil || res.Files != 0 || gone(file) {
		t.Fatalf("followed a link: %+v, %v", res, err)
	}
}

func TestPruneTemp(t *testing.T) {
	now := time.Now()
	old, hours := now.Add(-48*time.Hour), now.Add(-GoBuildAge-time.Minute)
	tmp, builds := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("GOTMPDIR", "")
	dir := func(root, name string, inner time.Time) string {
		path := filepath.Join(root, name)
		write(t, filepath.Join(path, "b001", "file"), 5000, inner)
		touch(t, filepath.Join(path, "b001"), old)
		touch(t, path, old)
		return path
	}
	want := []string{
		dir(tmp, "go-build123456", old),
		dir(tmp, "go-build5", hours),
		dir(tmp, "kaji-snapshot-1", old),
		write(t, filepath.Join(tmp, "kaji-task-1.patch"), 10, old),
		dir(builds, ".package-daemon-1", old),
		write(t, filepath.Join(builds, ".receiving-1"), 10, old),
		write(t, filepath.Join(builds, "downloads", "v0.1.0.1", "download-1"), 10, old),
	}
	busy := dir(tmp, "go-build99", old)
	stays := []string{
		busy,
		dir(tmp, "kaji-check-results", old),
		write(t, filepath.Join(tmp, "kaji-task-parser.patch"), 10, old),
		dir(tmp, "go-build77", now),
		dir(tmp, "go-build78", now.Add(-GoBuildAge+time.Minute)),
		// Only the work directories of Go go so soon.
		dir(tmp, "kaji-snapshot-2", hours),
		write(t, filepath.Join(tmp, "kaji-task-2.patch"), 10, now),
		// Files that a session, a worker or the user may still need.
		write(t, filepath.Join(tmp, "kaji-mcp-1.json"), 10, old),
		write(t, filepath.Join(tmp, "kaji-picture-1.png"), 10, old),
		dir(tmp, "kaji-agent-1", old),
		dir(tmp, "kaji-demo-1", old),
		dir(tmp, "kaji-prompt-1", old),
		dir(tmp, "go-build-notes", old),
		dir(tmp, "work", old),
		write(t, filepath.Join(builds, "selected.json"), 10, old),
	}
	inUse := func(string) ([]fs.FileInfo, error) {
		info, err := os.Stat(filepath.Join(busy, "b001", "file"))
		return []fs.FileInfo{info}, err
	}
	for _, dryRun := range []bool{true, false} {
		items, err := PruneTemp(context.Background(), TempPlaces(builds, 24*time.Hour), now, inUse, dryRun)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, it := range items {
			got = append(got, it.Path)
			if it.Bytes == 0 {
				t.Errorf("%s has no size", it.Path)
			}
			if gone(it.Path) == dryRun {
				t.Errorf("dry run %v: %s", dryRun, it.Path)
			}
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("dry run %v: got %v, want %v", dryRun, got, want)
		}
	}
	for _, path := range stays {
		if gone(path) {
			t.Errorf("%s is gone", path)
		}
	}
}

// A build that was killed can leave a child behind that still writes to one of its files.
func TestPruneTempKeepsWhatIsOpen(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil && runtime.GOOS != "linux" {
		t.Skip("it cannot be found out without lsof")
	}
	tmp, now := t.TempDir(), time.Now()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("GOTMPDIR", "")
	old := now.Add(-48 * time.Hour)
	for _, name := range []string{"go-build1", "go-build2"} {
		write(t, filepath.Join(tmp, name, "b001", "out"), 5000, old)
		touch(t, filepath.Join(tmp, name, "b001"), old)
		touch(t, filepath.Join(tmp, name), old)
	}
	f, err := os.Open(filepath.Join(tmp, "go-build1", "b001", "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	none := func(string) ([]fs.FileInfo, error) { return nil, nil }
	for _, want := range []string{"go-build2", "go-build1"} {
		items, err := PruneTemp(t.Context(), GoBuildPlaces(24*time.Hour), now, none, false)
		if err != nil || len(items) != 1 || filepath.Base(items[0].Path) != want {
			t.Fatalf("it removed %v, %v; want %s", items, err, want)
		}
		_ = f.Close()
	}
}

func TestGoBuildsWaitNoLongerThanTheRest(t *testing.T) {
	for age, want := range map[time.Duration]time.Duration{24 * time.Hour: GoBuildAge, time.Hour: time.Hour} {
		for _, place := range GoBuildPlaces(age) {
			if place.Age != want {
				t.Errorf("with %s for temporary files they wait for %s, want %s", age, place.Age, want)
			}
		}
	}
}

// On a low disk a cache that was used a moment ago gives space too, as long as no build can be reading it.
func TestPruneCacheOnALowDiskWithoutABuild(t *testing.T) {
	const block = 4096
	now := time.Now()
	for _, c := range []struct {
		name        string
		limit, free int64
		building    BuildingFunc
		goes        int
	}{
		{"no build", 100 * block, 100 * block, rests, 3},
		{"no build, little missing", 100 * block, 2 * block, rests, 2},
		{"a build", 100 * block, 100 * block, builds, 1},
		{"only over the limit", block, 0, rests, 4},
		{"over the limit during a build", block, 0, builds, 1},
		{"over the limit on a low disk", 3 * block, 100 * block, rests, 3},
	} {
		dir := t.TempDir()
		var entries []string
		for i, minutes := range []int{180, 60, 15, 5, 0} {
			entries = append(entries, write(t, entry(dir, i, "-d"), 100, now.Add(-time.Duration(minutes)*time.Minute)))
		}
		plan, err := PruneCache(t.Context(), dir, c.limit, c.free, now, c.building, true)
		if err != nil {
			t.Fatal(err)
		}
		res, err := PruneCache(t.Context(), dir, c.limit, c.free, now, c.building, false)
		if err != nil || res != plan || res.Files != c.goes {
			t.Errorf("%s: %+v, %v; the dry run said %+v", c.name, res, err, plan)
		}
		for i, path := range entries {
			if gone(path) != (i < c.goes) {
				t.Errorf("%s: entry %d gone = %v", c.name, i, gone(path))
			}
		}
	}
}

// One large build has entries of one age. Only what is over the limit goes, or the next build would start from nothing and fill the cache again.
func TestPruneCacheLeavesTheLimit(t *testing.T) {
	const block = 4096
	now, dir := time.Now(), t.TempDir()
	for i := range 20 {
		write(t, entry(dir, i, "-d"), 100, now)
	}
	quiet := rests
	plan, err := PruneCache(t.Context(), dir, 15*block, 0, now, quiet, true)
	if err != nil {
		t.Fatal(err)
	}
	want := CacheResult{Files: 5, Bytes: 5 * block, Total: 20 * block}
	if res, err := PruneCache(t.Context(), dir, 15*block, 0, now, quiet, false); err != nil || res != want || plan != want {
		t.Fatalf("%+v, %v; the dry run said %+v", res, err, plan)
	}
}

func TestCacheChangedSince(t *testing.T) {
	dir, now := t.TempDir(), time.Now()
	path := write(t, entry(dir, 1, "-d"), 100, now)
	touch(t, filepath.Dir(path), now.Add(-time.Hour))
	if CacheChangedSince(dir, now.Add(-time.Minute)) || !CacheChangedSince(dir, now.Add(-2*time.Hour)) || CacheChangedSince(filepath.Join(dir, "none"), time.Time{}) {
		t.Fatal("not the time of the last entry counts")
	}
	write(t, entry(dir, 257, "-d"), 100, now)
	if !CacheChangedSince(dir, now.Add(-time.Minute)) {
		t.Fatal("a new entry was not seen")
	}
}

// A build that starts meanwhile keeps the rest of what it may read.
func TestPruneCacheStopsForABuild(t *testing.T) {
	const block = 4096
	now, dir := time.Now(), t.TempDir()
	recent := write(t, entry(dir, 1, "-d"), 100, now.Add(-30*time.Minute))
	old := write(t, entry(dir, 2, "-d"), 100, now.Add(-3*time.Hour))
	asked := 0
	building := func() (time.Time, bool) {
		asked++
		return now, asked > 1
	}
	defer func(d time.Duration) { buildingRecheck = d }(buildingRecheck)
	buildingRecheck = 0
	res, err := PruneCache(t.Context(), dir, 100*block, 100*block, now, building, false)
	if err != nil || res.Files != 1 || !gone(old) || gone(recent) || res.Short != 99*block {
		t.Errorf("%+v, %v, asked %d times", res, err, asked)
	}
}

// Repeated builds may keep adding cache entries; every upkeep pass must bring the cache back under its cap without deleting the newest build's entries.
func TestPruneCacheSurvivesRepeatedBuilds(t *testing.T) {
	const block = 4096
	dir, now := t.TempDir(), time.Now()
	for build := range 5 {
		at := now.Add(time.Duration(build) * 3 * time.Hour)
		for entryNumber := range 3 {
			write(t, entry(dir, build*3+entryNumber, "-d"), block, at)
		}
		if _, err := PruneCache(t.Context(), dir, 3*block, 0, at, builds, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := PruneCache(t.Context(), dir, 3*block, 0, now.Add(15*time.Hour), builds, false); err != nil {
		t.Fatal(err)
	}
	res, err := PruneCache(t.Context(), dir, 3*block, 0, now.Add(15*time.Hour), builds, true)
	if err != nil || res.Total > 3*block {
		t.Fatalf("repeated builds left cache at %d bytes: %+v, %v", res.Total, res, err)
	}
}

func TestBuilding(t *testing.T) {
	for name, want := range map[string]bool{"go": true, "GO.EXE": true, "compile": true, "golangci-lint": true, "gopls": false, "google_guest_ag": false, "": false} {
		if isBuilder(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if since, running := Building(ctx); !running || !since.IsZero() {
		t.Error("an unanswered question counts as a build")
	}
}

// A development server that "go tool" or "go run" started runs for hours after its build.
func TestAProgramThatGoRunsIsNoBuild(t *testing.T) {
	for _, c := range []struct {
		args string
		want bool
	}{
		{"go run .", true}, {"go tool nsgo dev", true}, {"go -C apps run ./ade", true}, {"go -C=apps tool nsgo", true},
		{"go build ./...", false}, {"go test -run tool", false}, {"go -C tool build", false}, {"go -C run", false}, {"go", false}, {"", false},
	} {
		if got := runsProgram(strings.Fields(c.args)); got != c.want {
			t.Errorf("%q: %v", c.args, got)
		}
	}

	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nimport (\n\t\"fmt\"\n\t\"io\"\n\t\"os\"\n)\n\nfunc main() {\n\tfmt.Println(\"runs\")\n\t_, _ = io.Copy(io.Discard, os.Stdin)\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(gobin, "run", "main.go")
	cmd.Dir, cmd.Stderr = dir, os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = in.Close()
		_ = cmd.Wait()
	}()
	p, err := process.NewProcess(int32(cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	if onlyWaits(t.Context(), p) {
		t.Error("it counted as built before it could be")
	}
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil {
		t.Fatalf("the program said %q: %v", line, err)
	}
	if !onlyWaits(t.Context(), p) {
		t.Error("a program that runs counts as a build")
	}
}

// A process that ended and was not waited for is still listed under its name.
func TestAnEndedProcessIsNoBuild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no zombies")
	}
	of := func(pid int) *process.Process {
		p, err := process.NewProcess(int32(pid))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if ended(t.Context(), of(os.Getpid())) {
		t.Error("this process runs")
	}
	cmd := exec.Command("sh", "-c", "read line")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := of(cmd.Process.Pid)
	before := ended(t.Context(), p)
	_ = in.Close()
	defer func() { _ = cmd.Wait() }()
	for range 200 {
		if ended(t.Context(), p) {
			if before {
				t.Error("it counted as ended while it ran")
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("a zombie counts as a process that runs")
}
