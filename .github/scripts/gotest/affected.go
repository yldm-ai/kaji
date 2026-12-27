package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// PackageInfo is the subset of `go list -json` metadata used to build the workspace
// import graph and map changed files to affected packages.
type PackageInfo struct {
	ImportPath   string   `json:"ImportPath"`
	Dir          string   `json:"Dir"`
	Imports      []string `json:"Imports"`
	TestImports  []string `json:"TestImports"`
	XTestImports []string `json:"XTestImports"`
	TestGoFiles  []string `json:"TestGoFiles"`
	XTestGoFiles []string `json:"XTestGoFiles"`
	Module       *struct {
		Path string `json:"Path"`
		Dir  string `json:"Dir"`
	} `json:"Module"`
}

// Selection describes which packages are affected by a set of changed files and why.
type Selection struct {
	Packages []string            // sorted import paths to test
	All      bool                // true when a workspace-wide trigger selected everything
	Reasons  map[string][]string // package (or "*") -> triggering files
}

// SelectAffected computes the transitive closure of Go packages affected by changedFiles
// (paths relative to repoRoot, forward-slash separated).
func SelectAffected(repoRoot string, pkgs []PackageInfo, changedFiles []string) Selection {
	sel := Selection{Reasons: map[string][]string{}}
	if len(pkgs) == 0 || len(changedFiles) == 0 {
		return sel
	}

	absRoot, _ := filepath.Abs(repoRoot)
	if resolved, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = resolved
	}

	byImport := make(map[string]PackageInfo, len(pkgs))
	pkgRelDir := make(map[string]string, len(pkgs))
	modPkgs := map[string][]string{} // rel module dir -> []importPath
	rev := map[string][]string{}     // imported pkg -> []importer pkg

	for _, p := range pkgs {
		byImport[p.ImportPath] = p
		if rel := relSlash(absRoot, p.Dir); rel != "" {
			pkgRelDir[p.ImportPath] = rel
		}
		if p.Module != nil && p.Module.Dir != "" {
			mrel := relSlash(absRoot, p.Module.Dir)
			modPkgs[mrel] = append(modPkgs[mrel], p.ImportPath)
		}
	}

	// Build reverse dependency graph across Imports, TestImports, and XTestImports.
	for _, p := range pkgs {
		seenDep := map[string]bool{}
		addDeps := func(deps []string) {
			for _, dep := range deps {
				if dep == p.ImportPath || seenDep[dep] {
					continue
				}
				if _, ok := byImport[dep]; !ok {
					continue
				}
				seenDep[dep] = true
				rev[dep] = append(rev[dep], p.ImportPath)
			}
		}
		addDeps(p.Imports)
		addDeps(p.TestImports)
		addDeps(p.XTestImports)
	}

	// Precompute (relDir, importPath) sorted longest-path-first so a changed file inside
	// a package subdirectory (e.g. testdata/ or embedded assets) maps to the deepest package.
	type dirEntry struct {
		dir string
		pkg string
	}
	dirs := make([]dirEntry, 0, len(pkgRelDir))
	for imp, d := range pkgRelDir {
		dirs = append(dirs, dirEntry{dir: d, pkg: imp})
	}
	slices.SortFunc(dirs, func(a, b dirEntry) int {
		if len(a.dir) != len(b.dir) {
			return len(b.dir) - len(a.dir)
		}
		return strings.Compare(a.dir, b.dir)
	})

	seeds := map[string]bool{}         // propagate through reverse importers
	testOnlySeeds := map[string]bool{} // *_test.go changes only affect their own package
	addSeed := func(imp, file string, propagate bool) {
		if _, ok := byImport[imp]; !ok {
			return
		}
		if propagate {
			seeds[imp] = true
		} else {
			testOnlySeeds[imp] = true
		}
		if !slices.Contains(sel.Reasons[imp], file) {
			sel.Reasons[imp] = append(sel.Reasons[imp], file)
		}
	}

	for _, raw := range changedFiles {
		file := filepath.ToSlash(filepath.Clean(strings.TrimSpace(raw)))
		if file == "" || file == "." {
			continue
		}
		if isNonGoDocPath(file) {
			continue
		}

		// Workspace-wide triggers.
		if file == "go.work" || file == "go.work.sum" {
			sel.All = true
			sel.Reasons["*"] = append(sel.Reasons["*"], file)
			break
		}

		// Cross-module non-Go scripts read directly by backend tests.
		if strings.HasPrefix(file, ".github/scripts/") {
			if strings.HasPrefix(file, ".github/scripts/gotest/") {
				continue
			}
			addSeed("github.com/yldm-ai/kaji/packages/daemon/devrelease", file, true)
			addSeed("github.com/yldm-ai/kaji/packages/daemon/rollout", file, true)
			continue
		}
		if file == "apps/kaji/nsgo.yaml" {
			addSeed("github.com/yldm-ai/kaji/packages/daemon/devrelease", file, true)
			addSeed("github.com/yldm-ai/kaji/packages/daemon/rollout", file, true)
			for _, imp := range modPkgs["apps/kaji"] {
				addSeed(imp, file, true)
			}
			continue
		}

		// Module dependency manifest changes affect every package in that module.
		base := filepath.Base(file)
		if base == "go.mod" || base == "go.sum" {
			modDir := filepath.ToSlash(filepath.Dir(file))
			if modDir == "." {
				sel.All = true
				sel.Reasons["*"] = append(sel.Reasons["*"], file)
				break
			}
			if list := modPkgs[modDir]; len(list) > 0 {
				for _, imp := range list {
					addSeed(imp, file, true)
				}
				continue
			}
		}

		// Longest package directory match (handles .go files, testdata, and go:embed assets).
		// Changes strictly to *_test.go files cannot affect downstream importers in Go.
		propagate := !strings.HasSuffix(base, "_test.go")
		fileDir := filepath.ToSlash(filepath.Dir(file))
		for _, entry := range dirs {
			if fileDir == entry.dir || strings.HasPrefix(fileDir, entry.dir+"/") {
				addSeed(entry.pkg, file, propagate)
				break
			}
		}
	}

	if sel.All {
		all := make([]string, 0, len(pkgs))
		for _, p := range pkgs {
			all = append(all, p.ImportPath)
		}
		slices.Sort(all)
		sel.Packages = all
		return sel
	}

	// BFS over reverse dependencies for non-test seeds, then union test-only seeds.
	visited := make(map[string]bool, len(seeds)+len(testOnlySeeds))
	queue := make([]string, 0, len(seeds))
	for imp := range seeds {
		visited[imp] = true
		queue = append(queue, imp)
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, importer := range rev[cur] {
			if visited[importer] {
				continue
			}
			visited[importer] = true
			queue = append(queue, importer)
		}
	}
	for imp := range testOnlySeeds {
		visited[imp] = true
	}

	out := make([]string, 0, len(visited))
	for imp := range visited {
		out = append(out, imp)
	}
	slices.Sort(out)
	sel.Packages = out
	return sel
}

func isNonGoDocPath(file string) bool {
	for _, prefix := range []string{".agents/", ".claude/", "docs/", "apps/site/", "deploy/", "docker/"} {
		if strings.HasPrefix(file, prefix) {
			return true
		}
	}
	if !strings.Contains(file, "/") && (strings.HasSuffix(file, ".md") || file == ".gitignore" || file == "LICENSE") {
		return true
	}
	return false
}

func relSlash(root, dir string) string {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return ""
	}
	rel = filepath.ToSlash(filepath.Clean(rel))
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return ""
	}
	return rel
}

// ListWorkspacePackages loads PackageInfo for all packages in the given patterns using `go list -json`.
func ListWorkspacePackages(repoRoot string, env []string, patterns []string) ([]PackageInfo, error) {
	args := append([]string{"list", "-json"}, patterns...)
	cmd := exec.Command("go", args...)
	cmd.Dir = repoRoot
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go list -json: %w\n%s", err, strings.TrimSpace(stderr.String()))
	}
	dec := json.NewDecoder(&stdout)
	var pkgs []PackageInfo
	for {
		var p PackageInfo
		if err := dec.Decode(&p); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("decode go list output: %w", err)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// GitChangedFiles returns the sorted unique list of changed files relative to repoRoot:
// committed changes since merge-base(baseRef, HEAD) plus staged, unstaged, and untracked files.
func GitChangedFiles(repoRoot, baseRef string) ([]string, error) {
	runGit := func(args ...string) ([]string, error) {
		cmd := exec.Command("git", append([]string{"-c", "core.quotePath=false"}, args...)...)
		cmd.Dir = repoRoot
		out, err := cmd.Output()
		if err != nil {
			return nil, err
		}
		var lines []string
		for line := range strings.Lines(string(out)) {
			if s := strings.TrimSpace(line); s != "" {
				lines = append(lines, s)
			}
		}
		return lines, nil
	}

	seen := map[string]bool{}
	add := func(files []string) {
		for _, f := range files {
			seen[filepath.ToSlash(f)] = true
		}
	}

	if baseRef != "" {
		resolved := resolveBaseRef(repoRoot, baseRef)
		if resolved != "" {
			if files, err := runGit("diff", "--name-only", resolved+"...HEAD"); err == nil {
				add(files)
			}
		}
	}
	if files, err := runGit("diff", "--name-only"); err == nil {
		add(files)
	}
	if files, err := runGit("diff", "--name-only", "--cached"); err == nil {
		add(files)
	}
	if files, err := runGit("ls-files", "--others", "--exclude-standard"); err == nil {
		add(files)
	}

	out := make([]string, 0, len(seen))
	for f := range seen {
		out = append(out, f)
	}
	slices.Sort(out)
	return out, nil
}

func resolveBaseRef(repoRoot, baseRef string) string {
	candidates := []string{baseRef}
	if baseRef == "origin/main" {
		candidates = append(candidates, "main", "HEAD~1")
	}
	for _, ref := range candidates {
		cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", ref+"^{commit}")
		cmd.Dir = repoRoot
		if cmd.Run() == nil {
			return ref
		}
	}
	return ""
}
