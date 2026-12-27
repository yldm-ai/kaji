package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// CacheEnv resolves Go build/module cache settings so that all git worktrees on the same
// host reuse compiled objects and cached test results via -trimpath and a shared GOCACHE.
type CacheEnv struct {
	GoCache    string
	GoModCache string
	GoPath     string
	GoEnv      string
	WorkFile   string // optional generated go.work for backend-only runs
	Cleanup    func()
}

// PrepareCacheEnv inspects the active Go environment and returns an environment slice
// ready for running `go test` / `go list` with shared cross-worktree build caching.
//
// When scope == "backend" and the repository go.work includes ./apps/kaji, it creates a
// temporary go.work excluding ./apps/kaji so public backend + CLI tests work without
// private desktop module credentials, without modifying tracked go.work.
func PrepareCacheEnv(repoRoot, scope string) (CacheEnv, []string, error) {
	ce := CacheEnv{Cleanup: func() {}}

	// Query the host's configured Go cache paths (honoring go env -w and env vars).
	out, err := exec.Command("go", "env", "-json", "GOCACHE", "GOMODCACHE", "GOPATH", "GOENV").Output()
	if err != nil {
		return ce, nil, fmt.Errorf("go env: %w", err)
	}
	var goEnv map[string]string
	if err := json.Unmarshal(out, &goEnv); err != nil {
		return ce, nil, fmt.Errorf("parse go env: %w", err)
	}

	ce.GoCache = resolveSharedGoCache(repoRoot, goEnv["GOCACHE"])
	ce.GoModCache = strings.TrimSpace(goEnv["GOMODCACHE"])
	ce.GoPath = strings.TrimSpace(goEnv["GOPATH"])
	ce.GoEnv = strings.TrimSpace(goEnv["GOENV"])

	if ce.GoCache != "" && ce.GoCache != "off" {
		if err := os.MkdirAll(ce.GoCache, 0o755); err != nil {
			return ce, nil, fmt.Errorf("create GOCACHE %s: %w", ce.GoCache, err)
		}
	}

	env := sanitizeEnv(os.Environ())
	if ce.GoCache != "" {
		env = setEnv(env, "GOCACHE", ce.GoCache)
	}
	if ce.GoModCache != "" {
		env = setEnv(env, "GOMODCACHE", ce.GoModCache)
	}
	if ce.GoPath != "" {
		env = setEnv(env, "GOPATH", ce.GoPath)
	}
	if ce.GoEnv != "" {
		env = setEnv(env, "GOENV", ce.GoEnv)
	}

	// If GOTMPDIR points to a missing/unwritable directory, drop it so Go uses the system default.
	if tmp := os.Getenv("GOTMPDIR"); tmp != "" && !isWritableDir(tmp) {
		env = unsetEnv(env, "GOTMPDIR")
	}

	// If GOWORK=off was set solely to invoke this helper module, restore workspace mode for the repo.
	goWork := os.Getenv("GOWORK")
	if goWork == "off" {
		env = unsetEnv(env, "GOWORK")
		goWork = ""
	}

	// For backend-only scope, build a temporary workspace file excluding ./apps/kaji
	// unless the caller already pinned a specific GOWORK file.
	if scope == "backend" && goWork == "" {
		workPath, cleanup, err := makeBackendWorkFile(repoRoot)
		if err != nil {
			return ce, nil, err
		}
		if workPath != "" {
			ce.WorkFile = workPath
			ce.Cleanup = cleanup
			env = setEnv(env, "GOWORK", workPath)
		}
	}

	return ce, env, nil
}

// resolveSharedGoCache ensures GOCACHE is not scoped inside an individual worktree
// (which would prevent build cache sharing across worktrees).
func resolveSharedGoCache(repoRoot, current string) string {
	current = strings.TrimSpace(current)
	if current == "off" {
		return current
	}
	if current != "" && !isInsideDir(current, repoRoot) {
		return current
	}
	// Fall back to the user's shared cache directory so every worktree shares one GOCACHE.
	if cacheDir, err := os.UserCacheDir(); err == nil && cacheDir != "" {
		return filepath.Join(cacheDir, "go-build")
	}
	return current
}

func isInsideDir(path, dir string) bool {
	if path == "" || dir == "" {
		return false
	}
	p, err1 := filepath.Abs(path)
	d, err2 := filepath.Abs(dir)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(d, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func isWritableDir(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	f, err := os.CreateTemp(dir, ".gotest-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// makeBackendWorkFile parses repoRoot/go.work and writes a temporary go.work with
// absolute paths to every module except ./apps/kaji.
func makeBackendWorkFile(repoRoot string) (string, func(), error) {
	data, err := os.ReadFile(filepath.Join(repoRoot, "go.work"))
	if err != nil {
		return "", func() {}, nil
	}
	absRoot, err := filepath.Abs(repoRoot)
	if err != nil {
		return "", func() {}, err
	}
	if resolved, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = resolved
	}

	var goLine string
	var uses []string
	inUse := false
	hasDesktop := false
	for raw := range strings.Lines(string(data)) {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if strings.HasPrefix(line, "go ") {
			goLine = line
			continue
		}
		if strings.HasPrefix(line, "use (") {
			inUse = true
			continue
		}
		if inUse && line == ")" {
			inUse = false
			continue
		}
		if inUse {
			mod := strings.Trim(line, `"`)
			if filepath.ToSlash(filepath.Clean(mod)) == "apps/kaji" {
				hasDesktop = true
				continue
			}
			uses = append(uses, filepath.Join(absRoot, filepath.FromSlash(mod)))
			continue
		}
		if rest, ok := strings.CutPrefix(line, "use "); ok {
			mod := strings.Trim(strings.TrimSpace(rest), `"`)
			if filepath.ToSlash(filepath.Clean(mod)) == "apps/kaji" {
				hasDesktop = true
				continue
			}
			uses = append(uses, filepath.Join(absRoot, filepath.FromSlash(mod)))
		}
	}
	if !hasDesktop || len(uses) == 0 {
		return "", func() {}, nil
	}

	var b strings.Builder
	if goLine != "" {
		b.WriteString(goLine)
		b.WriteString("\n\n")
	}
	b.WriteString("use (\n")
	for _, u := range uses {
		fmt.Fprintf(&b, "\t%q\n", u)
	}
	b.WriteString(")\n")

	f, err := os.CreateTemp("", "kaji-backend-*.work")
	if err != nil {
		return "", func() {}, err
	}
	path := f.Name()
	if _, err := f.WriteString(b.String()); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", func() {}, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", func() {}, err
	}
	return path, func() { _ = os.Remove(path) }, nil
}

func sanitizeEnv(env []string) []string {
	return slices.Clone(env)
}

func setEnv(env []string, key, value string) []string {
	prefix := key + "="
	for i, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			env[i] = prefix + value
			return env
		}
	}
	return append(env, prefix+value)
}

func unsetEnv(env []string, key string) []string {
	prefix := key + "="
	return slices.DeleteFunc(env, func(kv string) bool {
		return strings.HasPrefix(kv, prefix)
	})
}

// BuildGoTestArgs constructs the `go test` argument list with -trimpath, parallel caps,
// and user-supplied extra flags (avoiding duplicate -trimpath / -p / -parallel).
func BuildGoTestArgs(caps Caps, timeout string, jsonOutput bool, extraFlags, packages []string) []string {
	args := []string{"test"}
	if !hasFlag(extraFlags, "-trimpath") {
		args = append(args, "-trimpath")
	}
	if !hasFlag(extraFlags, "-p") {
		args = append(args, fmt.Sprintf("-p=%d", caps.Packages))
	}
	if !hasFlag(extraFlags, "-parallel") {
		args = append(args, fmt.Sprintf("-parallel=%d", caps.Parallel))
	}
	if timeout != "" && !hasFlag(extraFlags, "-timeout") {
		args = append(args, "-timeout", timeout)
	}
	if jsonOutput && !hasFlag(extraFlags, "-json") {
		args = append(args, "-json")
	}
	args = append(args, extraFlags...)
	args = append(args, packages...)
	return args
}

func hasFlag(flags []string, name string) bool {
	alt := "-" + name // supports both -foo and --foo
	for _, f := range flags {
		if f == name || f == alt || strings.HasPrefix(f, name+"=") || strings.HasPrefix(f, alt+"=") {
			return true
		}
	}
	return false
}
