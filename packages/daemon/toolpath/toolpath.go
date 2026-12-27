//go:build !js

// Package toolpath completes the PATH of a daemon that was not started from a terminal.
package toolpath

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-deployer/login"
	"golang.org/x/mod/semver"
)

// homebrewOptRoots is where Homebrew links keg-only formulas such as node@22; tests replace it.
var homebrewOptRoots = []string{"/opt/homebrew/opt", "/usr/local/opt"}

// Augment appends the folders that package managers, runtime version managers and the installers of provider CLIs use to this process's PATH, which everything it starts inherits. launchd, systemd and a command over SSH start the daemon without the user's shell profile, which is where those folders are usually added.
// Note: folders that do not exist yet are added as well, see .agents/notes/implemented/bug-fix/2026-12-26-the-daemon-completes-its-path.md.
func Augment() error {
	// It knows Homebrew, /usr/local/bin and ~/.local/bin.
	if err := login.ExtendPath(); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return nil
	}
	return os.Setenv("PATH", extend(os.Getenv("PATH"), folders(home)))
}

// folders lists where the installers of provider CLIs, package managers and Node version managers put programs, apart from the folders of login.ExtendPath.
func folders(home string) []string {
	rel := []string{"bin", ".bun/bin", ".opencode/bin", ".npm-global/bin", ".volta/bin", ".cargo/bin", "go/bin"}
	dirs := make([]string, 0, len(rel)+12)
	for _, dir := range rel {
		dirs = append(dirs, filepath.Join(home, filepath.FromSlash(dir)))
	}
	// Version manager shims and global package bins.
	dirs = append(dirs,
		envSubdir("MISE_DATA_DIR", filepath.Join(home, ".local", "share", "mise"), "shims"),
		envSubdir("ASDF_DATA_DIR", filepath.Join(home, ".asdf"), "shims"),
		envSubdir("NODENV_ROOT", filepath.Join(home, ".nodenv"), "shims"),
	)
	if pnpm := absEnv("PNPM_HOME"); pnpm != "" {
		dirs = append(dirs, pnpm)
	}
	if runtime.GOOS == "darwin" {
		dirs = append(dirs, filepath.Join(home, "Library", "pnpm"))
	}
	if runtime.GOOS != "windows" {
		dirs = append(dirs, filepath.Join(home, ".local", "share", "pnpm"))
	}
	if nPrefix := absEnv("N_PREFIX"); nPrefix != "" {
		dirs = append(dirs, filepath.Join(nPrefix, "bin"))
	}
	dirs = append(dirs, filepath.Join(home, "n", "bin"))

	// fnm default alias directories (added even before installation) and fallback to installed versions.
	for _, root := range fnmRoots(home) {
		def := filepath.Join(root, "aliases", "default", "bin")
		dirs = append(dirs, def)
		if !isDir(def) {
			if fallback := latestFnmBin(root); fallback != "" {
				dirs = append(dirs, fallback)
			}
		}
	}
	// nvm keeps each Node release in its own folder without shims; resolve its default alias or newest installed release.
	if nvmBin := resolveNVMBin(home); nvmBin != "" {
		dirs = append(dirs, nvmBin)
	}
	// Homebrew keg-only node@XX formulas are not linked into /opt/homebrew/bin or /usr/local/bin.
	if runtime.GOOS != "windows" {
		dirs = append(dirs, homebrewNodeDirs()...)
	}
	return dirs
}

func absEnv(name string) string {
	v := strings.TrimSpace(os.Getenv(name))
	if v != "" && filepath.IsAbs(v) {
		return filepath.Clean(v)
	}
	return ""
}

func envSubdir(envName, fallbackRoot, sub string) string {
	root := absEnv(envName)
	if root == "" {
		root = fallbackRoot
	}
	return filepath.Join(root, sub)
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func fnmRoots(home string) []string {
	var roots []string
	if dir := absEnv("FNM_DIR"); dir != "" {
		roots = append(roots, dir)
	}
	if runtime.GOOS == "darwin" {
		roots = append(roots, filepath.Join(home, "Library", "Application Support", "fnm"))
	}
	roots = append(roots, filepath.Join(home, ".local", "share", "fnm"), filepath.Join(home, ".fnm"))
	return roots
}

func latestFnmBin(root string) string {
	entries, err := os.ReadDir(filepath.Join(root, "node-versions"))
	if err != nil {
		return ""
	}
	var versions []string
	for _, e := range entries {
		name := e.Name()
		if canonicalSemver(name) == "" {
			continue
		}
		if isDir(filepath.Join(root, "node-versions", name, "installation", "bin")) {
			versions = append(versions, name)
		}
	}
	if len(versions) == 0 {
		return ""
	}
	sortSemverDesc(versions)
	return filepath.Join(root, "node-versions", versions[0], "installation", "bin")
}

func resolveNVMBin(home string) string {
	root := absEnv("NVM_DIR")
	if root == "" {
		root = filepath.Join(home, ".nvm")
	}
	versionsDir := filepath.Join(root, "versions", "node")
	entries, err := os.ReadDir(versionsDir)
	if err != nil {
		return ""
	}
	var versions []string
	for _, e := range entries {
		name := e.Name()
		if canonicalSemver(name) == "" {
			continue
		}
		if isDir(filepath.Join(versionsDir, name, "bin")) {
			versions = append(versions, name)
		}
	}
	if len(versions) == 0 {
		return ""
	}
	sortSemverDesc(versions)
	if target := resolveNVMAlias(root, "default", versions); target != "" {
		return filepath.Join(versionsDir, target, "bin")
	}
	return filepath.Join(versionsDir, versions[0], "bin")
}

// resolveNVMAlias follows ~/.nvm/alias/<name> (including lts/* chains and major/minor prefixes) to an installed version in versions (sorted newest first).
func resolveNVMAlias(root, alias string, versions []string) string {
	cur := alias
	for range 8 {
		// Prevent path traversal out of alias directory.
		clean := filepath.Clean(filepath.FromSlash(cur))
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return ""
		}
		b, err := os.ReadFile(filepath.Join(root, "alias", clean))
		if err != nil {
			break
		}
		val := strings.TrimSpace(string(b))
		if val == "" {
			return ""
		}
		if val == "node" || val == "stable" {
			return versions[0]
		}
		if match := matchNVMVersion(val, versions); match != "" {
			return match
		}
		cur = val
	}
	return matchNVMVersion(cur, versions)
}

func matchNVMVersion(spec string, versions []string) string {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return ""
	}
	want := spec
	if want[0] >= '0' && want[0] <= '9' {
		want = "v" + want
	}
	if !strings.HasPrefix(want, "v") {
		return ""
	}
	for _, v := range versions {
		if v == want || strings.HasPrefix(v, want+".") {
			return v
		}
	}
	return ""
}

func homebrewNodeDirs() []string {
	type keg struct {
		ver string
		dir string
	}
	var found []keg
	for _, root := range homebrewOptRoots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			suffix, ok := strings.CutPrefix(e.Name(), "node@")
			if !ok || suffix == "" {
				continue
			}
			ver := canonicalSemver(suffix)
			if ver == "" {
				continue
			}
			bin := filepath.Join(root, e.Name(), "bin")
			if isDir(bin) {
				found = append(found, keg{ver: ver, dir: bin})
			}
		}
	}
	slices.SortFunc(found, func(a, b keg) int {
		if c := semver.Compare(b.ver, a.ver); c != 0 {
			return c
		}
		return strings.Compare(a.dir, b.dir)
	})
	out := make([]string, len(found))
	for i, k := range found {
		out[i] = k.dir
	}
	return out
}

func canonicalSemver(s string) string {
	if s == "" {
		return ""
	}
	if s[0] != 'v' {
		s = "v" + s
	}
	if !semver.IsValid(s) {
		return ""
	}
	return s
}

func sortSemverDesc(versions []string) {
	slices.SortFunc(versions, func(a, b string) int {
		return semver.Compare(canonicalSemver(b), canonicalSemver(a))
	})
}

// extend appends the dirs that path lacks. What path has keeps its order and goes first, so no program that was found before is replaced by another one.
func extend(path string, dirs []string) string {
	have := filepath.SplitList(path)
	for i := range have {
		have[i] = filepath.Clean(have[i])
	}
	for _, dir := range dirs {
		if slices.Contains(have, dir) {
			continue
		}
		have = append(have, dir)
		// An empty entry would mean the current directory.
		if path != "" {
			path += string(os.PathListSeparator)
		}
		path += dir
	}
	return path
}
