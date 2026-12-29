//go:build !js

package worktree

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
)

// maxManifestBytes bounds how much of a package.json is read for its package manager.
const maxManifestBytes = 1 << 20

// SuggestSetup names the command that installs the dependencies of the checkout in dir, for a new worktree of it; empty when there is nothing to install. It goes by the lockfiles and manifests directly in dir, several ecosystems joined by &&, and keeps to a lockfile where the package manager has a switch for that. shared are the folders new worktrees link to instead of installing.
func SuggestSetup(dir string, shared []string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	files := make(map[string]bool, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			files[e.Name()] = true
		}
	}
	var linked map[string]bool
	if len(shared) > 0 {
		linked = make(map[string]bool, len(shared))
		for _, p := range shared {
			linked[path.Clean(filepath.ToSlash(strings.TrimSpace(p)))] = true
		}
	}
	links := func(folder string) bool {
		return linked[folder]
	}
	var commands []string
	if !links("node_modules") {
		commands = append(commands, nodeInstall(dir, files))
	}
	if !links(".venv") {
		commands = append(commands, pythonInstall(files, runtime.GOOS))
	}
	if files["go.mod"] || files["go.work"] {
		commands = append(commands, "go mod download")
	}
	if files["Cargo.toml"] {
		commands = append(commands, "cargo fetch")
	}
	if files["Gemfile"] {
		commands = append(commands, "bundle install")
	}
	if files["composer.json"] && !links("vendor") {
		commands = append(commands, "composer install")
	}
	if files["mix.exs"] && !links("deps") {
		commands = append(commands, "mix deps.get")
	}
	if files["Package.swift"] {
		commands = append(commands, "swift package resolve")
	}
	commands = slices.DeleteFunc(commands, func(c string) bool { return c == "" })
	return strings.Join(commands, " && "), nil
}

// nodeInstall is the install command of the package manager a package.json is used with.
func nodeInstall(dir string, files map[string]bool) string {
	if !files["package.json"] {
		return ""
	}
	switch manager := packageManagerFromFiles(dir, files); {
	case manager == "bun" && (files["bun.lock"] || files["bun.lockb"]), manager == "pnpm" && files["pnpm-lock.yaml"]:
		return manager + " install --frozen-lockfile"
	case manager == "npm" && (files["package-lock.json"] || files["npm-shrinkwrap.json"]):
		return "npm ci"
	default:
		// The switch that keeps to the lockfile differs between Yarn 1 and later ones.
		return manager + " install"
	}
}

func packageManagerFromFiles(dir string, files map[string]bool) string {
	for _, lock := range NodeLockfiles {
		if files[lock.File] {
			return lock.Manager
		}
	}
	var manifest struct {
		PackageManager string `json:"packageManager"`
	}
	if info, err := realpath.StatInRepository(dir, "package.json"); err == nil && info.Mode().IsRegular() && info.Size() <= maxManifestBytes {
		if b, err := realpath.ReadInRepository(dir, "package.json"); err == nil {
			_ = json.Unmarshal(b, &manifest)
		}
	}
	manager, _, _ := strings.Cut(manifest.PackageManager, "@")
	if slices.Contains([]string{"bun", "pnpm", "yarn"}, manager) {
		return manager
	}
	return "npm"
}

// PackageManager is the one that the package.json in dir is used with, one of bun, pnpm, yarn and npm: that of its lockfile, or the one it names, or npm.
func PackageManager(dir string) string {
	for _, lock := range NodeLockfiles {
		if info, err := realpath.StatInRepository(dir, lock.File); err == nil && !info.IsDir() {
			return lock.Manager
		}
	}
	var manifest struct {
		PackageManager string `json:"packageManager"`
	}
	if info, err := realpath.StatInRepository(dir, "package.json"); err == nil && info.Mode().IsRegular() && info.Size() <= maxManifestBytes {
		if b, err := realpath.ReadInRepository(dir, "package.json"); err == nil {
			_ = json.Unmarshal(b, &manifest)
		}
	}
	manager, _, _ := strings.Cut(manifest.PackageManager, "@")
	if slices.Contains([]string{"bun", "pnpm", "yarn"}, manager) {
		return manager
	}
	return "npm"
}

// NodeLockfiles are the lockfiles that tell a package manager, the deciding one first.
var NodeLockfiles = []struct{ File, Manager string }{
	{"bun.lock", "bun"}, {"bun.lockb", "bun"}, {"pnpm-lock.yaml", "pnpm"}, {"yarn.lock", "yarn"}, {"package-lock.json", "npm"}, {"npm-shrinkwrap.json", "npm"},
}

// pythonInstall installs into the project's own environment, never into the Python of the system.
func pythonInstall(files map[string]bool, goos string) string {
	switch {
	case files["uv.lock"]:
		return "uv sync"
	case files["poetry.lock"]:
		return "poetry install"
	case files["Pipfile"]:
		return "pipenv install"
	case !files["requirements.txt"]:
		return ""
	case goos == "windows":
		return `python -m venv .venv && .venv\Scripts\pip install -r requirements.txt`
	}
	return "python3 -m venv .venv && .venv/bin/pip install -r requirements.txt"
}
