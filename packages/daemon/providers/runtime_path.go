//go:build !js

package providers

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// binaryRuntimeDirs returns the directories that hold companion runtimes (such as `node`) for bin: its own folder and, when bin is a symlink into an npm package tree or another bin folder, that tree's bin folder.
func binaryRuntimeDirs(bin string) []string {
	if bin == "" {
		return nil
	}
	var dirs []string
	add := func(dir string) {
		if dir == "" || !filepath.IsAbs(dir) {
			return
		}
		dir = filepath.Clean(dir)
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	if filepath.IsAbs(bin) {
		add(filepath.Dir(bin))
	}
	if real, err := filepath.EvalSymlinks(bin); err == nil && real != bin {
		if src, ok := packageSourceOf(real); ok && src.root != "" {
			if binDir := filepath.Join(src.root, "bin"); isExistingDir(binDir) {
				add(binDir)
			}
		}
		if realDir := filepath.Dir(real); filepath.Base(realDir) == "bin" && isExistingDir(realDir) {
			add(realDir)
		}
	}
	return dirs
}

func isExistingDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func pathKey(dir string) string {
	cleaned := filepath.Clean(dir)
	if runtime.GOOS == "windows" {
		return strings.ToLower(cleaned)
	}
	return cleaned
}

// appendPathDirs appends any of dirs that pathEnv lacks, keeping existing entries and their order intact.
func appendPathDirs(pathEnv string, dirs ...string) string {
	if len(dirs) == 0 {
		return pathEnv
	}
	have := make(map[string]bool)
	for _, entry := range filepath.SplitList(pathEnv) {
		if entry != "" {
			have[pathKey(entry)] = true
		}
	}
	out := pathEnv
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		k := pathKey(dir)
		if have[k] {
			continue
		}
		have[k] = true
		if out != "" {
			out += string(os.PathListSeparator)
		}
		out += filepath.Clean(dir)
	}
	return out
}

func isPathEnvKey(k string) bool {
	return k == "PATH" || (runtime.GOOS == "windows" && strings.EqualFold(k, "PATH"))
}

func pathFromEnv(env []string) string {
	if env == nil {
		return os.Getenv("PATH")
	}
	found := false
	path := ""
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && isPathEnvKey(k) {
			path = v
			found = true
		}
	}
	if !found {
		return os.Getenv("PATH")
	}
	return path
}

// withPathDirs returns env with dirs appended to its PATH when any are missing. When env is nil and nothing needs to be added, it returns nil so callers keep the inherited environment without copying it.
func withPathDirs(env []string, dirs ...string) []string {
	if len(dirs) == 0 {
		return env
	}
	cur := pathFromEnv(env)
	next := appendPathDirs(cur, dirs...)
	if next == cur {
		return env
	}
	base := env
	if base == nil {
		base = os.Environ()
	}
	return append(slices.Clone(base), "PATH="+next)
}

func withBinaryPath(env []string, bin string) []string {
	return withPathDirs(env, binaryRuntimeDirs(bin)...)
}

func applyPathDirs(cmd *exec.Cmd, dirs ...string) {
	if cmd == nil || len(dirs) == 0 {
		return
	}
	if next := withPathDirs(cmd.Env, dirs...); next != nil {
		cmd.Env = next
	}
}

func applyBinaryPath(cmd *exec.Cmd) {
	if cmd == nil || cmd.Path == "" {
		return
	}
	if next := withBinaryPath(cmd.Env, cmd.Path); next != nil {
		cmd.Env = next
	}
}

type cachedShebang struct {
	interp string
	isPath bool
	ok     bool
}

var (
	shebangCacheMu sync.RWMutex
	shebangCache   = make(map[string]cachedShebang)
)

// shebangInterpreter parses the `#!` interpreter line of bin, cached by binaryStamp so snapshots do not re-read unchanged files or spawn subprocesses.
func shebangInterpreter(bin string) (interp string, isPath bool, ok bool) {
	if runtime.GOOS == "windows" || bin == "" {
		return "", false, false
	}
	key := binaryStamp(bin)
	shebangCacheMu.RLock()
	if hit, found := shebangCache[key]; found {
		shebangCacheMu.RUnlock()
		return hit.interp, hit.isPath, hit.ok
	}
	shebangCacheMu.RUnlock()

	res := readShebang(bin)
	shebangCacheMu.Lock()
	shebangCache[key] = res
	shebangCacheMu.Unlock()
	return res.interp, res.isPath, res.ok
}

func readShebang(bin string) cachedShebang {
	f, err := os.Open(bin)
	if err != nil {
		return cachedShebang{}
	}
	defer f.Close()
	var buf [256]byte
	n, err := io.ReadFull(f, buf[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return cachedShebang{}
	}
	data := buf[:n]
	if len(data) < 2 || data[0] != '#' || data[1] != '!' {
		return cachedShebang{}
	}
	line := string(data[2:])
	if nl := strings.IndexByte(line, '\n'); nl >= 0 {
		line = line[:nl]
	}
	fields := strings.Fields(strings.TrimRight(line, "\r"))
	if len(fields) == 0 {
		return cachedShebang{}
	}
	first := fields[0]
	if filepath.Base(first) != "env" {
		return cachedShebang{interp: first, isPath: true, ok: true}
	}
	// Parse `#!/usr/bin/env [-S] [flags] [VAR=VAL...] <interpreter>`.
	for i := 1; i < len(fields); i++ {
		tok := fields[i]
		if tok == "--" {
			if i+1 < len(fields) {
				interp := fields[i+1]
				return cachedShebang{interp: interp, isPath: strings.ContainsRune(interp, '/'), ok: true}
			}
			return cachedShebang{}
		}
		if strings.HasPrefix(tok, "-") {
			if tok == "-u" || tok == "-C" || tok == "-P" || tok == "--unset" || tok == "--chdir" {
				i++
			}
			continue
		}
		if strings.ContainsRune(tok, '=') {
			continue
		}
		return cachedShebang{interp: tok, isPath: strings.ContainsRune(tok, '/'), ok: true}
	}
	return cachedShebang{}
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return info.Mode()&0o111 != 0
}

// missingInterpreter checks that a script executable's `#!` interpreter (such as `node` for npm-installed Codex) can be resolved on pathEnv or beside bin, without spawning a process.
func missingInterpreter(bin, pathEnv string) error {
	interp, isPath, ok := shebangInterpreter(bin)
	if !ok {
		return nil
	}
	if isPath {
		if isExecutableFile(interp) {
			return nil
		}
		return fmt.Errorf("%s requires %s, which was not found", bin, interp)
	}
	search := appendPathDirs(cmp.Or(pathEnv, os.Getenv("PATH")), binaryRuntimeDirs(bin)...)
	for _, dir := range filepath.SplitList(search) {
		if dir == "" {
			continue
		}
		if isExecutableFile(filepath.Join(dir, interp)) {
			return nil
		}
	}
	return fmt.Errorf("%s requires %s, which was not found on PATH", bin, interp)
}

func binarySnapshotStatus(bin string, ok bool, pathEnv string) (protocol.ProviderStatus, string) {
	if !ok {
		return protocol.ProviderStatusUnavailable, ""
	}
	if err := missingInterpreter(bin, pathEnv); err != nil {
		return protocol.ProviderStatusUnavailable, err.Error()
	}
	return protocol.ProviderStatusReady, ""
}

// lookAllPrograms returns every distinct executable named program across the absolute directories in path, in PATH order.
func lookAllPrograms(program, path string) []string {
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
