//go:build !js

package server

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/internal/gitbin"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/daemon/workspace/files"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	watchDebounce = 350 * time.Millisecond
	// watchHealthyRescan is the safety rescan for roots whose watcher is healthy, recovering events the platform coalesced or dropped.
	watchHealthyRescan = 30 * time.Second
	// watchTreeRescan is watchHealthyRescan where the system watches whole trees. That needs no watch for each file and reports what it lost, and with dozens of workspaces the rescans were most of what an idle daemon did.
	watchTreeRescan = 2 * time.Minute
	// watchDegradedPoll is the status poll for roots whose watcher failed, was capped, or never delivered its canary.
	watchDegradedPoll = 5 * time.Second
	// watchSevereDegradedPoll backs off degraded polling when host CPU/memory pressure is severe.
	watchSevereDegradedPoll = 30 * time.Second
	// watchReadShare keeps the periodic reads of one root to a twentieth of the time. A read starts git several times, which takes seconds instead of milliseconds on a busy computer, and the polls of a few large roots would keep it busy.
	watchReadShare = 20
	// watchSlowRescan is the longest that a root with slow reads waits for its next one.
	watchSlowRescan    = time.Minute
	watchCanaryTimeout = 3 * time.Second
	watchTick          = time.Second
	// watchTryAgain and watchTryAgainMax are the shortest and the longest time until a system whose better watcher was late is tried again. It often is right after the computer started, when the daemon starts too.
	watchTryAgain    = time.Minute
	watchTryAgainMax = 30 * time.Minute
	// watchReadTimeout bounds one status read. A read cut off by it reports nothing, so a large repository on a busy computer needs enough of it.
	watchReadTimeout = 20 * time.Second
)

// folderWatcher reports what changes directly in the folders added to it.
type folderWatcher interface {
	Add(dir string) error
	Remove(dir string) error
	Close() error
}

// betterWatcher returns a watcher that opens no files, with its events and errors, or nil while the system has none that is in time. again says that it was asked before.
type betterWatcher func(again bool) (folderWatcher, <-chan fsnotify.Event, <-chan error)

// workspaceWatcher observes workspace trees and their Git metadata (including the real gitdir and common dir of linked worktrees) via fsnotify, or FSEvents where macOS delivers those at once, and emits debounced CheckoutStatus updates whenever files or refs change on disk. Every root also gets a periodic rescan, and roots whose watcher is unavailable (capped tree, failed watch, or a canary event that never arrived) are polled instead.
type workspaceWatcher struct {
	watcher folderWatcher
	events  <-chan fsnotify.Event
	errors  <-chan error
	// chosen is closed once the first watcher is found. No folder is watched before.
	chosen chan struct{}
	// tryAgain is how long to wait before better is asked again the first time.
	tryAgain   time.Duration
	opensFiles bool // watcher opens every file of a watched folder
	wholeTrees bool // watcher came from the system's own watch of whole trees, see replace
	maxPerRoot int  // most entries of one root

	git      *git.Service
	onChange func(cwd string, status protocol.CheckoutStatus)
	baseOf   func(root string) string

	mu          sync.Mutex
	roots       map[string]*watchedRoot        // abs workspace root -> state
	budget      int                            // most entries of all roots together (watchBudget)
	used        int                            // entries of all roots
	dirRoots    map[string]map[string]struct{} // watched dir -> roots it belongs to
	dirChildren map[string]map[string]struct{} // parent dir -> watched child dirs (or ancestors thereof)
	timers      map[string]*time.Timer
	inFlight    map[string]bool
	// missed holds the roots that changed while their status was being read; they are read once more.
	missed map[string]bool
	// entries holds the roots in which something was created, removed or renamed since their last report. Those are reported even when Git's answer is the same, as it is in a folder without a repository, for ignored files, and when a change was undone.
	entries        map[string]bool
	lastStatus     map[string]string
	lastStatusSnap map[string]protocol.CheckoutStatus
	// reads bounds how many roots are read at once: at daemon start every root is due.
	reads       chan struct{}
	readTimeout time.Duration
	closed      bool
	stop        chan struct{}
	// onTouch runs after every debounced change of a root, even when its status is unchanged, so live diff subscriptions see edits that keep the same counts.
	onTouch func(root string)
	// onDirty runs as soon as a root may have changed, ahead of the debounce, and again right before its status is read, so what is cached about the root is dropped before a client hears of the change and asks for it.
	onDirty func(root string)
	// severePressure reports whether host CPU or memory pressure is currently severe, so periodic rescans and degraded polls back off.
	severePressure func() bool
}

// SetSeverePressure registers fn to report severe host pressure so periodic rescans and degraded polls back off.
func (w *workspaceWatcher) SetSeverePressure(fn func() bool) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.severePressure = fn
	w.mu.Unlock()
}

// SetOnTouch registers fn to run after every debounced change of a watched root.
func (w *workspaceWatcher) SetOnTouch(fn func(root string)) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.onTouch = fn
	w.mu.Unlock()
}

// SetBaseOf registers fn, which names the base branch a root is compared with, or "" for the default branch of its repository.
func (w *workspaceWatcher) SetBaseOf(fn func(root string) string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.baseOf = fn
}

// SetOnDirty registers fn to run whenever a watched root may have changed. It must not block.
func (w *workspaceWatcher) SetOnDirty(fn func(root string)) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.onDirty = fn
	w.mu.Unlock()
}

func (w *workspaceWatcher) dirty(root string) {
	w.mu.Lock()
	fn := w.onDirty
	w.mu.Unlock()
	if fn != nil {
		fn(root)
	}
}

// scheduleContaining schedules a refresh of every watched root that contains path.
func (w *workspaceWatcher) scheduleContaining(path string) {
	w.mu.Lock()
	var roots []string
	for r := range w.roots {
		if hasPathPrefix(path, r) {
			roots = append(roots, r)
		}
	}
	w.mu.Unlock()
	for _, r := range roots {
		w.scheduleRoot(r)
	}
}

type watchedRoot struct {
	root        string
	gitDir      string
	commonDir   string
	dirs        map[string]int // watched dir -> entries it uses
	entries     int            // watch budget used: directories, plus files when the watcher opens them
	ready       bool           // setup finished
	degraded    bool
	unwatched   bool   // gave its watches up for the other roots, for good
	canary      string // canary file name awaiting its event, "" when none is pending
	canaryPath  string
	canaryAt    time.Time
	nextRefresh time.Time
	readTook    time.Duration // how long the last status read took
	rescan      time.Duration // from one read to the next while the watches are healthy, 0 for watchHealthyRescan
	known       *knownStatus  // what the last read found, nil when it failed
	ignored     map[string]bool
	ignoredAt   time.Time
	unignore    bool // .gitignore changed, so folders without a watch may need one
}

// knownStatus is the status of a root as of began, when its read began.
type knownStatus struct {
	status protocol.CheckoutStatus
	base   string
	began  time.Time
}

func newWorkspaceWatcher(gitSvc *git.Service, onChange func(cwd string, status protocol.CheckoutStatus)) (*workspaceWatcher, error) {
	return startWorkspaceWatcher(gitSvc, onChange, newTreeWatcher, watchTryAgain)
}

// startWorkspaceWatcher starts with fsnotify and changes to what better returns, at once or as soon as it has something. A nil better has nothing, ever. Finding out takes a moment, which the start of the daemon does not wait for.
func startWorkspaceWatcher(gitSvc *git.Service, onChange func(cwd string, status protocol.CheckoutStatus), better betterWatcher, tryAgain time.Duration) (*workspaceWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	ww := &workspaceWatcher{
		watcher:        w,
		events:         w.Events,
		errors:         w.Errors,
		chosen:         make(chan struct{}),
		tryAgain:       tryAgain,
		opensFiles:     watchCountsFiles,
		maxPerRoot:     watchMaxEntriesPerRoot,
		git:            gitSvc,
		onChange:       onChange,
		roots:          make(map[string]*watchedRoot),
		budget:         watchBudget(),
		dirRoots:       make(map[string]map[string]struct{}),
		dirChildren:    make(map[string]map[string]struct{}),
		timers:         make(map[string]*time.Timer),
		inFlight:       make(map[string]bool),
		missed:         make(map[string]bool),
		entries:        make(map[string]bool),
		lastStatus:     make(map[string]string),
		lastStatusSnap: make(map[string]protocol.CheckoutStatus),
		reads:          make(chan struct{}, checkoutReads),
		readTimeout:    watchReadTimeout,
		stop:           make(chan struct{}),
	}
	go func() {
		ww.choose(better)
		ww.loop()
	}()
	go ww.tickLoop()
	return ww, nil
}

// choose asks better for the first time, before any folder is watched.
func (w *workspaceWatcher) choose(better betterWatcher) {
	defer close(w.chosen)
	if better == nil {
		return
	}
	if next, events, errs := better(false); next != nil {
		w.replace(next, events, errs)
		return
	}
	go w.improve(better)
}

// improve asks better again until it has a watcher.
func (w *workspaceWatcher) improve(better betterWatcher) {
	for wait := w.tryAgain; ; wait = min(2*wait, watchTryAgainMax) {
		select {
		case <-w.stop:
			return
		case <-time.After(wait):
		}
		if next, events, errs := better(true); next != nil {
			w.replace(next, events, errs)
			return
		}
	}
}

// replace changes to a watcher that opens no files, so neither the files of a root nor those of all of them are limited. The roots that were watched or polled so far are set up anew, and read once they are, for what changed in between.
func (w *workspaceWatcher) replace(next folderWatcher, events <-chan fsnotify.Event, errs <-chan error) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		_ = next.Close()
		return
	}
	old := w.watcher
	w.watcher, w.events, w.errors = next, events, errs
	w.wholeTrees, w.opensFiles, w.maxPerRoot, w.budget = true, false, treeWatcherMaxFolders, math.MaxInt
	var again []*watchedRoot
	var canaries []string
	select {
	case <-w.chosen:
		w.used = 0
		w.dirRoots, w.dirChildren = make(map[string]map[string]struct{}), make(map[string]map[string]struct{})
		for root, wr := range w.roots {
			if wr.canaryPath != "" {
				canaries = append(canaries, wr.canaryPath)
			}
			// What still sets it up stops.
			wr.unwatched, wr.dirs, wr.entries, wr.canary, wr.canaryPath = true, make(map[string]int), 0, "", ""
			fresh := newWatchedRoot(root)
			w.roots[root] = fresh
			again = append(again, fresh)
		}
	default:
		// The roots wait for the choice.
	}
	w.mu.Unlock()
	_ = old.Close()
	for _, p := range canaries {
		_ = os.Remove(p)
	}
	for _, wr := range again {
		go w.setup(wr)
	}
}

func newWatchedRoot(root string) *watchedRoot {
	return &watchedRoot{root: root, dirs: make(map[string]int), nextRefresh: time.Now().Add(watchHealthyRescan)}
}

// Watch starts observing cwd's tree and Git metadata. Repeated calls for the same root are no-ops.
func (w *workspaceWatcher) Watch(cwd string) {
	if w == nil || cwd == "" {
		return
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	if old := w.roots[abs]; old != nil {
		_, watched := old.dirs[abs]
		if _, err := os.Stat(abs); watched || !old.ready || old.degraded || err != nil {
			w.mu.Unlock()
			return
		}
		// The folder was deleted, which ended its watches, and is back.
		for dir := range old.dirs {
			w.releaseLocked(old, dir)
		}
	}
	wr := newWatchedRoot(abs)
	w.roots[abs] = wr
	w.mu.Unlock()
	// Walking a large tree and asking Git for its directories takes a while; daemon start and checkout status requests must not wait for it.
	go w.setup(wr)
}

// Unwatch stops observing cwd and releases its watches, timers, and cached status.
func (w *workspaceWatcher) Unwatch(cwd string) {
	if w == nil || cwd == "" {
		return
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return
	}
	var canary string
	w.mu.Lock()
	wr := w.roots[abs]
	if wr == nil {
		w.mu.Unlock()
		return
	}
	canary = wr.canaryPath
	wr.canary, wr.canaryPath = "", ""
	w.unwatchLocked(wr)
	delete(w.roots, abs)
	if t, ok := w.timers[abs]; ok {
		t.Stop()
		delete(w.timers, abs)
	}
	delete(w.missed, abs)
	delete(w.entries, abs)
	delete(w.lastStatus, abs)
	delete(w.lastStatusSnap, abs)
	w.mu.Unlock()
	if canary != "" {
		_ = os.Remove(canary)
	}
}

// setup resolves the Git directories, installs the recursive watches, and starts the delivery canary.
func (w *workspaceWatcher) setup(wr *watchedRoot) {
	abs := wr.root
	gitDir, commonDir := resolveGitDirs(abs)
	w.mu.Lock()
	wr.gitDir, wr.commonDir = gitDir, commonDir
	w.mu.Unlock()
	ignored, _ := files.GitIgnoredPaths(abs)
	select {
	case <-w.chosen:
	case <-w.stop:
		return
	}
	w.mu.Lock()
	wr.ignored, wr.ignoredAt = ignored, time.Now()
	// No canary proves the watches of a folder outside Git, so it is read as often as where the system watches folder by folder.
	if w.wholeTrees && gitDir != "" {
		wr.rescan = watchTreeRescan
	}
	opensFiles := w.opensFiles
	w.mu.Unlock()

	ok := w.addTree(wr, abs, ignored)
	if wr.gitDir != "" {
		ok = w.addDir(wr, wr.gitDir) && ok
		if wr.commonDir != "" && wr.commonDir != wr.gitDir {
			ok = w.addDir(wr, wr.commonDir) && ok
		}
		refsRoot := filepath.Join(wr.commonDir, "refs", "heads")
		if wr.commonDir == "" {
			refsRoot = filepath.Join(wr.gitDir, "refs", "heads")
		}
		ok = w.addTree(wr, refsRoot, nil) && ok
		// A push or fetch moves only these. A watch that opens files leaves them to the rescan, as a repository can have thousands.
		if !opensFiles {
			for _, dir := range []string{filepath.Join("refs", "remotes"), "reftable"} {
				ok = w.addTree(wr, filepath.Join(cmp.Or(wr.commonDir, wr.gitDir), dir), nil) && ok
			}
		}
	}

	w.mu.Lock()
	if w.closed || w.roots[abs] != wr {
		w.mu.Unlock()
		return
	}
	wr.ready = true
	if !ok {
		w.markDegradedLocked(wr)
	}
	// A folder outside Git has no place for it that nobody sees: lists would show the file, and tools that want an empty folder would refuse.
	if !wr.degraded && wr.gitDir != "" {
		wr.canary = git.WatchCanaryPrefix + uuid.NewString()[:8]
		wr.canaryPath = filepath.Join(wr.gitDir, wr.canary)
		wr.canaryAt = time.Now()
	}
	canaryPath := wr.canaryPath
	w.mu.Unlock()

	// What changed while the watches were being installed gave no event.
	w.scheduleRoot(abs)

	// Verify the watch round-trips: an event for a throwaway file inside the watched Git directory must arrive, otherwise the platform watcher is not delivering and the root is polled. The file stays until its event arrives or the deadline passes, because kqueue reports a directory entry only if it still exists when the directory is rescanned.
	if canaryPath != "" {
		if err := os.WriteFile(canaryPath, nil, 0o600); err != nil {
			w.mu.Lock()
			wr.canary, wr.canaryPath = "", ""
			w.markDegradedLocked(wr)
			w.mu.Unlock()
			return
		}
		// Close or another watcher may have swept canaries before this one reached the disk.
		w.mu.Lock()
		swept := w.closed || w.roots[abs] != wr
		w.mu.Unlock()
		if swept {
			_ = os.Remove(canaryPath)
		}
	}
}

// addTree watches dir and every descendant directory that is neither a skipped dependency/build directory nor Git-ignored. It returns false when a watch failed or the budget of the root or of all roots ran out, in which case the root is polled instead; a larger tree would otherwise exhaust file descriptors or inotify watches.
func (w *workspaceWatcher) addTree(wr *watchedRoot, dir string, ignored map[string]bool) bool {
	ok := true
	// The folders of refs are named after branches, which may be called build or dist.
	refs := wr.refPath(dir)
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if path != dir {
			if !refs && files.IsSkippedDir(d.Name()) {
				return filepath.SkipDir
			}
			if ignored != nil {
				if rel, rerr := filepath.Rel(wr.root, path); rerr == nil && files.IsIgnored(ignored, filepath.ToSlash(rel)) {
					return filepath.SkipDir
				}
			}
		}
		if !w.addDir(wr, path) {
			ok = false
			return filepath.SkipAll
		}
		return nil
	})
	return ok
}

func (w *workspaceWatcher) addDir(wr *watchedRoot, dir string) bool {
	w.mu.Lock()
	_, watched := wr.dirs[dir]
	stopped := w.closed || wr.unwatched
	opensFiles := w.opensFiles
	w.mu.Unlock()
	if stopped || watched {
		return !stopped
	}
	if opensFiles && files.WatchOpensDatabase(dir) {
		// The rest of the tree is still watched. A workspace in Kaji's home itself is polled.
		return dir != wr.root
	}
	cost := 1
	if opensFiles {
		cost = watchCost(dir)
	}
	w.mu.Lock()
	if w.closed || wr.unwatched {
		w.mu.Unlock()
		return false
	}
	if _, ok := wr.dirs[dir]; ok {
		w.mu.Unlock()
		return true
	}
	if wr.entries+cost > w.maxPerRoot {
		w.mu.Unlock()
		return false
	}
	if w.used+cost > w.budget {
		w.unwatchLocked(wr)
		w.mu.Unlock()
		return false
	}
	// Other roots are set up and give up their watches at the same time, so this one is entered before it opens anything.
	wr.dirs[dir] = cost
	wr.entries += cost
	w.used += cost
	set := w.dirRoots[dir]
	if set == nil {
		set = make(map[string]struct{})
		w.dirRoots[dir] = set
	}
	set[wr.root] = struct{}{}
	watcher := w.watcher
	w.mu.Unlock()
	err := watcher.Add(dir)
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case wr.unwatched:
		if len(w.dirRoots[dir]) == 0 {
			_ = w.watcher.Remove(dir)
		}
		return false
	case errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE):
		w.unwatchLocked(wr)
		return false
	case err != nil:
		w.releaseLocked(wr, dir)
		return false
	}
	w.indexDirLocked(wr, dir)
	return true
}

// releaseLocked ends wr's watch on dir. It is needed after a failed Add too: kqueue keeps the files it opened before it failed.
func (w *workspaceWatcher) releaseLocked(wr *watchedRoot, dir string) {
	wr.entries -= wr.dirs[dir]
	w.used -= wr.dirs[dir]
	delete(wr.dirs, dir)
	delete(w.dirRoots[dir], wr.root)
	if len(w.dirRoots[dir]) == 0 {
		delete(w.dirRoots, dir)
		_ = w.watcher.Remove(dir)
	}
}

// unwatchLocked gives up every watch of wr, which is polled from then on. A root that does not fit makes room for the others this way: with a part of every tree watched, all of them would need the poll.
func (w *workspaceWatcher) unwatchLocked(wr *watchedRoot) {
	wr.unwatched = true
	for dir := range wr.dirs {
		w.releaseLocked(wr, dir)
	}
}

func (w *workspaceWatcher) indexDirLocked(wr *watchedRoot, dir string) {
	if w.dirChildren == nil {
		w.dirChildren = make(map[string]map[string]struct{})
	}
	cur := dir
	for {
		if cur == wr.root || (wr.gitDir != "" && cur == wr.gitDir) || (wr.commonDir != "" && cur == wr.commonDir) {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		children := w.dirChildren[parent]
		if children == nil {
			children = make(map[string]struct{})
			w.dirChildren[parent] = children
		}
		_, already := children[cur]
		children[cur] = struct{}{}
		if already {
			break
		}
		cur = parent
	}
}

func (w *workspaceWatcher) markDegradedLocked(wr *watchedRoot) {
	if wr.degraded {
		return
	}
	wr.degraded = true
	wr.nextRefresh = time.Now().Add(watchDegradedPoll)
}

// resolveGitDirs returns the absolute gitdir and common dir for cwd. For a linked worktree, .git is a file pointing at <common>/worktrees/<name>, which holds HEAD and index while refs live in the common dir.
func resolveGitDirs(cwd string) (gitDir, commonDir string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := gitbin.Command(ctx, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	cmd.Dir = cwd
	if out, err := cmd.Output(); err == nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) == 2 {
			return filepath.Clean(lines[0]), filepath.Clean(lines[1])
		}
	}
	// Older Git without --path-format, or git missing: read the .git entry directly.
	dotGit := filepath.Join(cwd, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return "", ""
	}
	if info.IsDir() {
		return dotGit, dotGit
	}
	f, err := os.Open(dotGit)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return "", ""
	}
	line := strings.TrimSpace(sc.Text())
	if !strings.HasPrefix(line, "gitdir:") {
		return "", ""
	}
	gitDir = strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(cwd, gitDir)
	}
	gitDir = filepath.Clean(gitDir)
	commonDir = gitDir
	if b, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
		c := strings.TrimSpace(string(b))
		if !filepath.IsAbs(c) {
			c = filepath.Join(gitDir, c)
		}
		commonDir = filepath.Clean(c)
	}
	return gitDir, commonDir
}

// loop handles the events of the watcher, and of the one that replaces it.
func (w *workspaceWatcher) loop() {
	var last <-chan fsnotify.Event
	for {
		w.mu.Lock()
		events, errs, closed := w.events, w.errors, w.closed
		w.mu.Unlock()
		if closed || events == last {
			return
		}
		last = events
		w.follow(events, errs)
	}
}

// follow handles the events of one watcher until it is closed.
func (w *workspaceWatcher) follow(events <-chan fsnotify.Event, errs <-chan error) {
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return
			}
			w.handleEvent(ev)
		case _, ok := <-errs:
			if !ok {
				return
			}
			// Queue overflow or a broken watch: events may be lost, so refresh every root now.
			w.mu.Lock()
			roots := make([]string, 0, len(w.roots))
			for r := range w.roots {
				roots = append(roots, r)
			}
			w.mu.Unlock()
			for _, r := range roots {
				w.scheduleRoot(r)
			}
		}
	}
}

func (w *workspaceWatcher) handleEvent(ev fsnotify.Event) {
	base := filepath.Base(ev.Name)
	if strings.HasPrefix(base, git.WatchCanaryPrefix) {
		var done string
		w.mu.Lock()
		for _, wr := range w.roots {
			if wr.canary == base {
				done = wr.canaryPath
				wr.canary, wr.canaryPath = "", ""
			}
		}
		w.mu.Unlock()
		if done != "" {
			_ = os.Remove(done)
		}
		return
	}
	// Ignore pure chmod events and transient git/editor lock files to avoid self-triggering loops.
	if ev.Op == fsnotify.Chmod || shouldIgnoreWatchPath(ev.Name) {
		return
	}
	roots := w.rootsFor(ev.Name)
	if len(roots) == 0 {
		return
	}
	// Invalidate cached gitignore paths when .gitignore changes. Folders that it no longer covers get their watches with the next refresh.
	if base == ".gitignore" {
		w.mu.Lock()
		for _, r := range roots {
			if wr := w.roots[r]; wr != nil {
				wr.ignoredAt, wr.unignore = time.Time{}, true
			}
		}
		w.mu.Unlock()
	}
	// A directory created inside a workspace tree gets watched too, so edits in new folders refresh status.
	if ev.Op&fsnotify.Create != 0 {
		if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
			for _, r := range roots {
				w.mu.Lock()
				wr := w.roots[r]
				if wr != nil && wr.refPath(ev.Name) {
					w.mu.Unlock()
					if !w.addTree(wr, ev.Name, nil) {
						w.mu.Lock()
						w.markDegradedLocked(wr)
						w.mu.Unlock()
					}
					continue
				}
				if files.IsSkippedDir(base) {
					w.mu.Unlock()
					continue
				}
				var ignored map[string]bool
				needIgnored := false
				if wr != nil && hasPathPrefix(ev.Name, wr.root) {
					if time.Since(wr.ignoredAt) > 5*time.Second {
						needIgnored = true
					} else {
						ignored = wr.ignored
					}
				}
				w.mu.Unlock()
				if wr != nil && hasPathPrefix(ev.Name, wr.root) {
					if needIgnored {
						fresh, err := files.GitIgnoredPaths(wr.root)
						w.mu.Lock()
						if err == nil {
							wr.ignored = fresh
						}
						ignored, wr.ignoredAt = wr.ignored, time.Now()
						w.mu.Unlock()
					}
					if !w.addTree(wr, ev.Name, ignored) {
						w.mu.Lock()
						w.markDegradedLocked(wr)
						w.mu.Unlock()
					}
				}
			}
		}
	}
	if ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
		w.forgetDir(ev.Name)
	}
	if ev.Op&(fsnotify.Create|fsnotify.Remove|fsnotify.Rename) != 0 {
		w.mu.Lock()
		for _, r := range roots {
			if wr := w.roots[r]; wr != nil && hasPathPrefix(ev.Name, r) && !wr.gitPath(ev.Name) {
				w.entries[r] = true
			}
		}
		w.mu.Unlock()
	}
	for _, r := range roots {
		w.scheduleRoot(r)
	}
}

// gitPath reports whether path is the root's .git or in its Git directories, whose files come and go with every Git command.
func (wr *watchedRoot) gitPath(path string) bool {
	return hasPathPrefix(path, filepath.Join(wr.root, ".git")) || wr.gitDir != "" && hasPathPrefix(path, wr.gitDir) || wr.commonDir != "" && hasPathPrefix(path, wr.commonDir)
}

// refPath reports whether path is in the folder of the branches and remote branches of the root's repository.
func (wr *watchedRoot) refPath(path string) bool {
	return wr.gitDir != "" && hasPathPrefix(path, filepath.Join(cmp.Or(wr.commonDir, wr.gitDir), "refs"))
}

func (w *workspaceWatcher) rootsFor(path string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	s1 := w.dirRoots[path]
	s2 := w.dirRoots[filepath.Dir(path)]
	if len(s1) == 0 && len(s2) == 0 {
		return nil
	}
	if len(s1) == 0 {
		out := make([]string, 0, len(s2))
		for r := range s2 {
			out = append(out, r)
		}
		return out
	}
	if len(s2) == 0 {
		out := make([]string, 0, len(s1))
		for r := range s1 {
			out = append(out, r)
		}
		return out
	}
	out := make([]string, 0, len(s1)+len(s2))
	for r := range s1 {
		out = append(out, r)
	}
	for r := range s2 {
		if _, dup := s1[r]; !dup {
			out = append(out, r)
		}
	}
	return out
}

// forgetDir drops bookkeeping for a removed or renamed watched directory and everything below it; the kernel watch is already gone.
func (w *workspaceWatcher) forgetDir(path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, isWatched := w.dirRoots[path]
	_, hasChildren := w.dirChildren[path]
	if !isWatched && !hasChildren {
		return
	}
	parent := filepath.Dir(path)
	if parent != path {
		if siblings := w.dirChildren[parent]; siblings != nil {
			delete(siblings, path)
			if len(siblings) == 0 {
				delete(w.dirChildren, parent)
			}
		}
	}
	stack := []string{path}
	for len(stack) > 0 {
		n := len(stack) - 1
		dir := stack[n]
		stack = stack[:n]
		if children := w.dirChildren[dir]; children != nil {
			for child := range children {
				stack = append(stack, child)
			}
			delete(w.dirChildren, dir)
		}
		if set, ok := w.dirRoots[dir]; ok {
			for r := range set {
				if wr := w.roots[r]; wr != nil {
					wr.entries -= wr.dirs[dir]
					w.used -= wr.dirs[dir]
					delete(wr.dirs, dir)
				}
			}
			delete(w.dirRoots, dir)
			_ = w.watcher.Remove(dir)
		}
	}
}

func shouldIgnoreWatchPath(path string) bool {
	base := filepath.Base(path)
	if base == "" {
		return true
	}
	if strings.HasSuffix(base, ".lock") || strings.HasSuffix(base, ".tmp") || strings.HasSuffix(base, ".swp") || strings.HasSuffix(base, "~") {
		return true
	}
	return false
}

// tickLoop runs safety rescans, degraded polling, and canary deadlines.
func (w *workspaceWatcher) tickLoop() {
	t := time.NewTicker(watchTick)
	defer t.Stop()
	for {
		select {
		case <-w.stop:
			return
		case now := <-t.C:
			var due, expired []string
			w.mu.Lock()
			severeFn := w.severePressure
			w.mu.Unlock()
			severe := severeFn != nil && severeFn()
			w.mu.Lock()
			for r, wr := range w.roots {
				if wr.canary != "" && now.Sub(wr.canaryAt) > watchCanaryTimeout {
					expired = append(expired, wr.canaryPath)
					wr.canary, wr.canaryPath = "", ""
					w.markDegradedLocked(wr)
				}
				if now.After(wr.nextRefresh) {
					if severe && !wr.degraded {
						// Defer non-urgent safety rescans while host pressure is severe; live FS events still refresh.
						wr.nextRefresh = now.Add(wr.rescanAfter())
						continue
					}
					interval := wr.rescanAfter()
					if severe && wr.degraded {
						interval = max(interval, watchSevereDegradedPoll)
					}
					wr.nextRefresh = now.Add(interval)
					due = append(due, r)
				}
			}
			w.mu.Unlock()
			for _, p := range expired {
				_ = os.Remove(p)
			}
			for _, r := range due {
				w.scheduleRoot(r)
			}
		}
	}
}

// rescanAfter is the time from one periodic read to the next.
func (wr *watchedRoot) rescanAfter() time.Duration {
	interval := cmp.Or(wr.rescan, watchHealthyRescan)
	if wr.degraded {
		interval = watchDegradedPoll
	}
	return max(interval, min(wr.readTook*watchReadShare, watchSlowRescan))
}

func (w *workspaceWatcher) scheduleRoot(root string) {
	w.dirty(root)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	if t, ok := w.timers[root]; ok {
		t.Reset(watchDebounce)
		return
	}
	w.timers[root] = time.AfterFunc(watchDebounce, func() { w.refresh(root) })
}

func (w *workspaceWatcher) refresh(root string) {
	w.mu.Lock()
	delete(w.timers, root)
	if w.closed || w.onChange == nil {
		w.mu.Unlock()
		return
	}
	if w.inFlight[root] {
		w.missed[root] = true
		w.mu.Unlock()
		return
	}
	w.inFlight[root] = true
	moved := w.entries[root]
	delete(w.entries, root)
	onTouch := w.onTouch
	w.mu.Unlock()
	if onTouch != nil {
		go onTouch(root)
	}

	defer func() {
		w.mu.Lock()
		delete(w.inFlight, root)
		again := w.missed[root]
		delete(w.missed, root)
		if wr := w.roots[root]; again && wr != nil {
			wr.known = nil
		}
		w.mu.Unlock()
		if again {
			w.scheduleRoot(root)
		}
	}()

	w.watchUnignored(root)
	st, err := w.read(root)
	if err != nil {
		// Nothing is known of what changed: the last report stands until the next rescan.
		if moved {
			w.mu.Lock()
			w.entries[root] = true
			w.mu.Unlock()
		}
		return
	}

	// Deduplicate identical snapshots (ignoring UpdatedAt) so benign FS touches and safety rescans never spam clients.
	changed, closed := w.recordStatus(root, st)
	if closed || !changed && !moved {
		return
	}
	w.onChange(root, st)
}

var checkoutStatusFastEqual = reflect.TypeOf(protocol.CheckoutStatus{}).NumField() == 24 &&
	reflect.TypeOf(protocol.PullRequestInfo{}).NumField() == 22 &&
	reflect.TypeOf(protocol.CICheck{}).NumField() == 5 &&
	reflect.TypeOf(protocol.ForgeInfo{}).NumField() == 6

// watchUnignored watches the folders of root that a changed .gitignore no longer covers.
func (w *workspaceWatcher) watchUnignored(root string) {
	w.mu.Lock()
	wr := w.roots[root]
	if wr == nil || !wr.unignore {
		w.mu.Unlock()
		return
	}
	wr.unignore = false
	w.mu.Unlock()
	ignored, err := files.GitIgnoredPaths(root)
	w.mu.Lock()
	if err != nil {
		wr.unignore = true
		w.mu.Unlock()
		return
	}
	wr.ignored, wr.ignoredAt = ignored, time.Now()
	w.mu.Unlock()
	if !w.addTree(wr, root, ignored) {
		w.mu.Lock()
		w.markDegradedLocked(wr)
		w.mu.Unlock()
	}
}

func boolPtrEqual(a, b *bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func timePtrEqual(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func forgeInfoEqual(a, b *protocol.ForgeInfo) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID == b.ID &&
		a.Host == b.Host &&
		a.RepoPath == b.RepoPath &&
		a.WebURL == b.WebURL &&
		a.CLIInstalled == b.CLIInstalled &&
		boolPtrEqual(a.SignedIn, b.SignedIn)
}

func ciChecksEqual(a, b []protocol.CICheck) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name ||
			a[i].Status != b[i].Status ||
			a[i].Conclusion != b[i].Conclusion ||
			a[i].URL != b[i].URL ||
			!slices.Equal(a[i].Traits, b[i].Traits) {
			return false
		}
	}
	return true
}

func pullRequestEqualIgnoreTime(a, b *protocol.PullRequestInfo) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Number == b.Number &&
		a.Title == b.Title &&
		a.Body == b.Body &&
		a.State == b.State &&
		a.URL == b.URL &&
		a.Author == b.Author &&
		a.HeadBranch == b.HeadBranch &&
		a.BaseBranch == b.BaseBranch &&
		a.Draft == b.Draft &&
		boolPtrEqual(a.Mergeable, b.Mergeable) &&
		a.MergeStateStatus == b.MergeStateStatus &&
		a.AutoMerge == b.AutoMerge &&
		timePtrEqual(a.MergedAt, b.MergedAt) &&
		a.HeadSHA == b.HeadSHA &&
		a.Forge == b.Forge &&
		a.ProjectPath == b.ProjectPath &&
		a.ReviewDecision == b.ReviewDecision &&
		a.Additions == b.Additions &&
		a.Deletions == b.Deletions &&
		a.ChangedFiles == b.ChangedFiles &&
		ciChecksEqual(a.Checks, b.Checks)
}

func checkoutStatusEqualIgnoreTime(a, b *protocol.CheckoutStatus) bool {
	return a.Cwd == b.Cwd &&
		a.IsGitRepo == b.IsGitRepo &&
		a.GitMissing == b.GitMissing &&
		a.Dir == b.Dir &&
		a.Branch == b.Branch &&
		a.BaseBranch == b.BaseBranch &&
		a.Upstream == b.Upstream &&
		a.Ahead == b.Ahead &&
		a.Behind == b.Behind &&
		a.Dirty == b.Dirty &&
		a.StagedCount == b.StagedCount &&
		a.ModifiedCount == b.ModifiedCount &&
		a.Untracked == b.Untracked &&
		a.ChangedFiles == b.ChangedFiles &&
		a.Additions == b.Additions &&
		a.Deletions == b.Deletions &&
		a.HeadSHA == b.HeadSHA &&
		a.HasOrigin == b.HasOrigin &&
		a.Unmerged == b.Unmerged &&
		a.Operation == b.Operation &&
		slices.Equal(a.ConflictFiles, b.ConflictFiles) &&
		forgeInfoEqual(a.Forge, b.Forge) &&
		pullRequestEqualIgnoreTime(a.PullRequest, b.PullRequest)
}

// cloneCheckoutStatus copies st with its times: the copy is also given out as the status that was read then, and clients take the newest of two by them. The comparison of statuses leaves the times out by itself.
func cloneCheckoutStatus(st protocol.CheckoutStatus) protocol.CheckoutStatus {
	if len(st.ConflictFiles) > 0 {
		st.ConflictFiles = slices.Clone(st.ConflictFiles)
	}
	if st.Forge != nil {
		f := *st.Forge
		if f.SignedIn != nil {
			v := *f.SignedIn
			f.SignedIn = &v
		}
		st.Forge = &f
	}
	if st.PullRequest != nil {
		pr := *st.PullRequest
		if pr.Mergeable != nil {
			v := *pr.Mergeable
			pr.Mergeable = &v
		}
		if pr.MergedAt != nil {
			t := *pr.MergedAt
			pr.MergedAt = &t
		}
		if len(pr.Checks) > 0 {
			checks := make([]protocol.CICheck, len(pr.Checks))
			for i, c := range pr.Checks {
				if len(c.Traits) > 0 {
					c.Traits = slices.Clone(c.Traits)
				}
				checks[i] = c
			}
			pr.Checks = checks
		}
		st.PullRequest = &pr
	}
	return st
}

func (w *workspaceWatcher) recordStatus(root string, st protocol.CheckoutStatus) (changed, closed bool) {
	if checkoutStatusFastEqual {
		w.mu.Lock()
		closed = w.closed
		if !closed {
			prev, ok := w.lastStatusSnap[root]
			changed = !ok || !checkoutStatusEqualIgnoreTime(&prev, &st)
			if changed {
				if w.lastStatusSnap == nil {
					w.lastStatusSnap = make(map[string]protocol.CheckoutStatus)
				}
				w.lastStatusSnap[root] = cloneCheckoutStatus(st)
			}
		}
		w.mu.Unlock()
		return changed, closed
	}

	norm := st
	norm.UpdatedAt = time.Time{}
	if norm.PullRequest != nil {
		pr := *norm.PullRequest
		pr.UpdatedAt = time.Time{}
		norm.PullRequest = &pr
	}
	sigBytes, _ := json.Marshal(norm)
	sig := string(sigBytes)

	w.mu.Lock()
	closed = w.closed
	prev := w.lastStatus[root]
	changed = prev != sig
	if !closed && changed {
		w.lastStatus[root] = sig
	}
	w.mu.Unlock()
	return changed, closed
}

func (w *workspaceWatcher) read(root string) (protocol.CheckoutStatus, error) {
	select {
	case w.reads <- struct{}{}:
	case <-w.stop:
		return protocol.CheckoutStatus{}, context.Canceled
	}
	defer func() { <-w.reads }()
	ctx, cancel := context.WithTimeout(context.Background(), w.readTimeout)
	defer cancel()
	w.dirty(root)
	w.mu.Lock()
	baseOf := w.baseOf
	w.mu.Unlock()
	base := ""
	if baseOf != nil {
		base = baseOf(root)
	}
	start := time.Now()
	st, err := w.git.WatchStatus(ctx, ctx, root, base)
	w.mu.Lock()
	if wr := w.roots[root]; wr != nil {
		wr.known = nil
		if err == nil {
			wr.known = &knownStatus{status: cloneCheckoutStatus(st), base: base, began: start}
		}
		wr.readTook = time.Since(start)
		// The time of the next read was set by the read before this one. After a single slow one, such as a question to the forge, a quick one brings it forward again.
		if next := time.Now().Add(wr.rescanAfter()); next.Before(wr.nextRefresh) {
			wr.nextRefresh = next
		}
	}
	w.mu.Unlock()
	return st, err
}

// Unchanged returns the status of the root cwd when its watches report every change and there was none since it was read against base.
func (w *workspaceWatcher) Unchanged(cwd, base string) (protocol.CheckoutStatus, bool) {
	if w == nil {
		return protocol.CheckoutStatus{}, false
	}
	root := absRootFast(cwd)
	w.mu.Lock()
	wr := w.roots[root]
	// A watch that opens files does not see the remote branches.
	if w.closed || w.opensFiles || wr == nil || !wr.ready || wr.degraded || wr.canary != "" || wr.known == nil || wr.known.base != base || w.timers[root] != nil || w.inFlight[root] {
		w.mu.Unlock()
		return protocol.CheckoutStatus{}, false
	}
	known, gitDir := *wr.known, wr.gitDir
	w.mu.Unlock()
	// An event takes a moment to arrive. Somebody who lists the workspaces right after a commit must see it.
	if gitDir != "" {
		for _, name := range []string{"HEAD", "index", filepath.Join("logs", "HEAD")} {
			if fi, err := os.Stat(filepath.Join(gitDir, name)); err == nil && !fi.ModTime().Before(known.began) {
				return protocol.CheckoutStatus{}, false
			}
		}
	}
	return cloneCheckoutStatus(known.status), true
}

func isCleanAbsUnixPath(p string) bool {
	if len(p) == 0 || p[0] != '/' {
		return false
	}
	if len(p) == 1 {
		return true
	}
	if p[len(p)-1] == '/' {
		return false
	}
	for i := 0; i < len(p); i++ {
		if p[i] == '/' {
			if i+1 < len(p) && p[i+1] == '/' {
				return false
			}
			if i+1 < len(p) && p[i+1] == '.' {
				if i+2 == len(p) || p[i+2] == '/' {
					return false
				}
				if p[i+2] == '.' && (i+3 == len(p) || p[i+3] == '/') {
					return false
				}
			}
		}
	}
	return true
}

// hasPathPrefix reports whether path is root or inside it.
func hasPathPrefix(path, root string) bool {
	if filepath.Separator == '/' && isCleanAbsUnixPath(path) && isCleanAbsUnixPath(root) {
		if len(path) < len(root) || !strings.HasPrefix(path, root) {
			return false
		}
		return len(path) == len(root) || root == "/" || path[len(root)] == '/'
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// isDegraded reports whether root is being polled instead of watched.
func (w *workspaceWatcher) isDegraded(root string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	wr := w.roots[root]
	return wr != nil && wr.degraded
}

func (w *workspaceWatcher) Close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	for _, t := range w.timers {
		t.Stop()
	}
	w.timers = nil
	close(w.stop)
	var canaries []string
	for _, wr := range w.roots {
		if wr.canaryPath != "" {
			canaries = append(canaries, wr.canaryPath)
		}
	}
	watcher := w.watcher
	w.mu.Unlock()
	_ = watcher.Close()
	for _, p := range canaries {
		_ = os.Remove(p)
	}
}
