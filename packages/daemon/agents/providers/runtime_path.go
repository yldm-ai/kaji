//go:build !js

package providers

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// binaryDirs are the folders in which the interpreter of the program at bin can lie although PATH lacks them: its own, and behind a link the bin folder of the npm prefix, or the bin folder, that it leads to.
// Note: no other folder is searched, see .agents/notes/implemented/bug-fix/2026-12-31-agents-find-the-node-beside-them.md.
func binaryDirs(bin string) []string {
	if !filepath.IsAbs(bin) {
		return nil
	}
	dirs := []string{filepath.Dir(bin)}
	real, err := filepath.EvalSymlinks(bin)
	if err != nil || real == bin {
		return dirs
	}
	if src, ok := packageSourceOf(real); ok && src.root != "" {
		dirs = append(dirs, filepath.Join(filepath.FromSlash(src.root), "bin"))
	}
	if dir := filepath.Dir(real); filepath.Base(dir) == "bin" {
		dirs = append(dirs, dir)
	}
	return dirs
}

// appendPath returns path with those of dirs at its end that it lacks. What it has keeps its order and goes first.
func appendPath(path string, dirs ...string) string {
	if len(dirs) == 0 {
		return path
	}
	key := func(dir string) string {
		if runtime.GOOS == "windows" {
			return strings.ToLower(filepath.Clean(dir))
		}
		return filepath.Clean(dir)
	}
	have := map[string]bool{}
	for _, dir := range filepath.SplitList(path) {
		if dir != "" {
			have[key(dir)] = true
		}
	}
	for _, dir := range dirs {
		if have[key(dir)] {
			continue
		}
		have[key(dir)] = true
		if path != "" {
			path += string(os.PathListSeparator)
		}
		path += dir
	}
	return path
}

// pathOf is the PATH in env, whose last entry counts.
func pathOf(env []string) string {
	path := ""
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && (k == "PATH" || runtime.GOOS == "windows" && strings.EqualFold(k, "PATH")) {
			path = v
		}
	}
	return path
}

// withPathDirs returns env, which is the daemon's when nil, with those of dirs at the end of its PATH that it lacks.
func withPathDirs(env []string, dirs ...string) []string {
	if len(dirs) == 0 {
		return env
	}
	all := env
	if all == nil {
		all = childenv.Environ()
	}
	path := pathOf(all)
	if next := appendPath(path, dirs...); next != path {
		return append(slices.Clone(all), "PATH="+next)
	}
	return env
}

// addBinaryDirs lets the program of cmd find its interpreter in its own folders.
func addBinaryDirs(cmd *exec.Cmd) { cmd.Env = withPathDirs(cmd.Env, binaryDirs(cmd.Path)...) }

// searchPath is the PATH of a launch with that PATH, or its own when path is empty, as a program sees it that looks for another one.
func (l LaunchOverride) searchPath(path string) string {
	path = cmp.Or(path, expandHome(l.Env["PATH"]), os.Getenv("PATH"))
	if l.ShimDir != "" {
		path = withoutPath(path, l.ShimDir)
	}
	return appendPath(path, l.PathDirs...)
}

// ownPath is searchPath("") for a launch that changes the PATH, and "" for one that has the daemon's.
func (l LaunchOverride) ownPath() string {
	if l.Env["PATH"] == "" && len(l.PathDirs) == 0 {
		return ""
	}
	return l.searchPath("")
}

var (
	interpreterMu    sync.Mutex
	interpreterCache = map[string]string{}
)

// interpreterOf is what the first line of the script at bin asks for: a path, or a name that env looks up on PATH. It is "" for any other program and for a line that is not plainly one of these. The answer is kept until the file changes.
func interpreterOf(bin string) string {
	if bin == "" || runtime.GOOS == "windows" {
		return ""
	}
	key := binaryStamp(bin)
	interpreterMu.Lock()
	defer interpreterMu.Unlock()
	interpreter, ok := interpreterCache[key]
	if !ok {
		interpreter = readInterpreter(bin)
		interpreterCache[key] = interpreter
	}
	return interpreter
}

func readInterpreter(bin string) string {
	f, err := os.Open(bin)
	if err != nil {
		return ""
	}
	defer f.Close()
	head := make([]byte, 256)
	n, _ := io.ReadFull(f, head)
	line, whole := strings.CutPrefix(string(head[:n]), "#!")
	if !whole {
		return ""
	}
	line, _, whole = strings.Cut(line, "\n")
	words := strings.Fields(line)
	if !whole || len(words) == 0 {
		return ""
	}
	if filepath.Base(words[0]) == "env" {
		words = words[1:]
		if len(words) > 0 && (words[0] == "-S" || words[0] == "--split-string") {
			words = words[1:]
		}
		// Another option or a variable can change where env looks.
		if len(words) == 0 || strings.HasPrefix(words[0], "-") || strings.ContainsAny(words[0], `="'\$`) {
			return ""
		}
		if !strings.Contains(words[0], "/") {
			return words[0]
		}
	}
	if !filepath.IsAbs(words[0]) {
		return ""
	}
	return words[0]
}

// missingInterpreter says that the script at bin cannot start because what runs it, such as node, is neither on path, which is the daemon's when empty, nor beside it. It starts no program, so that a list of the agents never waits for one.
func missingInterpreter(bin, path string) error {
	interpreter := interpreterOf(bin)
	if interpreter == "" {
		return nil
	}
	if filepath.IsAbs(interpreter) {
		if isProgram(interpreter) {
			return nil
		}
		return fmt.Errorf("%s needs %s, which is not on this computer", bin, interpreter)
	}
	if path == "" {
		if _, ok := lookupBinary(interpreter, ""); ok {
			return nil
		}
		path = os.Getenv("PATH")
	}
	for _, dir := range filepath.SplitList(appendPath(path, binaryDirs(bin)...)) {
		if isProgram(filepath.Join(dir, interpreter)) {
			return nil
		}
	}
	return fmt.Errorf("%s needs %s, which is not on the PATH of the daemon", bin, interpreter)
}

func isProgram(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

// installed is what a snapshot says about the program at bin, which found tells is there: whether it can start, its version, and else what it lacks. path is the PATH it is started with, or "" for the daemon's.
func installed(ctx context.Context, bin string, found bool, path string) (status protocol.ProviderStatus, version, problem string) {
	if !found {
		return protocol.ProviderStatusUnavailable, "", ""
	}
	if err := missingInterpreter(bin, path); err != nil {
		return protocol.ProviderStatusUnavailable, "", err.Error()
	}
	return protocol.ProviderStatusReady, probeBinaryVersion(ctx, bin), ""
}

// lookAll returns the programs of that name in the folders of path, in its order, and each file once.
func lookAll(program, path string) []string {
	var found []string
	seen := map[string]bool{}
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		bin, err := exec.LookPath(filepath.Join(dir, program))
		if err != nil {
			continue
		}
		real, err := filepath.EvalSymlinks(bin)
		if err != nil {
			real = bin
		}
		if !seen[real] {
			seen[real] = true
			found = append(found, bin)
		}
	}
	return found
}
