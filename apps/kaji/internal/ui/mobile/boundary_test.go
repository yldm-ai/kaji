package mobile

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The phone's shell stays a leaf: only the frame, which picks a layout, knows it, and what the layouts share knows none. Kaji Studio's shell and Kaji Desktop's know nothing of each other, and the frame of both knows neither. The files are parsed one by one, so those of every platform count.
func TestImportBoundaries(t *testing.T) {
	const app, ui = "github.com/yldm-ai/kaji/apps/kaji", "github.com/yldm-ai/kaji/apps/kaji/internal/ui/"
	var layouts []string
	for _, name := range []string{"screens", "sidebar", "workspace", "mobile", "desktop", "phone", "shell", "ide", "frame", "studio"} {
		layouts = append(layouts, ui+name)
	}
	// in reports whether pkg is parent or lies in it.
	in := func(pkg, parent string) bool { return pkg == parent || strings.HasPrefix(pkg, parent+"/") }

	root := filepath.Join("..", "..", "..")
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".go" {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		pkg := app + "/" + filepath.ToSlash(rel)
		seen[pkg] = true
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			for _, rule := range []struct {
				pkg string
				not []string
			}{
				{"ide", []string{"shell", "studio", "city", "beach"}},
				{"shell", []string{"ide"}},
				{"frame", []string{"ide", "shell", "studio", "city", "beach"}},
			} {
				// A test of the frame may stand on a client.
				if in(pkg, ui+rule.pkg) && !strings.HasSuffix(path, "_test.go") && slices.ContainsFunc(rule.not, func(n string) bool { return in(imported, ui+n) }) {
					t.Errorf("%s imports %s, which internal/ui/%s may not", path, imported, rule.pkg)
				}
			}
			// Cross-layout tests compare the same interaction on two surfaces.
			if !strings.HasSuffix(path, "_test.go") && !in(pkg, app+"/internal/uitest") {
				if in(imported, ui+"desktop") && !in(pkg, ui+"desktop") && !slices.Contains([]string{ui + "frame", ui + "shell", ui + "ide"}, pkg) {
					t.Errorf("%s imports desktop presentation %s outside the frame and its clients", path, imported)
				}
				if in(pkg, ui+"desktop") && (in(imported, ui+"phone") || in(imported, ui+"shell") || in(imported, ui+"ide") || in(imported, ui+"frame")) {
					t.Errorf("%s imports %s from the desktop layout", path, imported)
				}
			}
			if in(imported, ui+"mobile") && !in(pkg, ui+"mobile") && !(pkg == ui+"frame" && imported == ui+"mobile") {
				t.Errorf("%s imports the phone's shell, which only internal/ui/frame may", path)
			}
			if in(pkg, ui+"mobile") && (in(imported, ui+"shell") || in(imported, ui+"ide") || in(imported, ui+"frame") || in(imported, ui+"studio") || imported == ui+"modals") {
				t.Errorf("%s imports desktop entry point %s", path, imported)
			}
			if pkg == ui+"mobile" && (imported == ui+"screens" || imported == ui+"sidebar" || imported == ui+"workspace") {
				t.Errorf("%s must route to a mobile page, got %s", path, imported)
			}
			if in(pkg, ui+"hostview") && slices.ContainsFunc(layouts, func(l string) bool { return in(imported, l) }) {
				t.Errorf("%s imports %s, but hostview is shared by the layouts and may know none", path, imported)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mobile", "mobile/pages", "mobile/spaces", "mobile/thread", "desktop/screens", "desktop/sidebar", "desktop/workspace", "phone/sheets", "shell", "ide", "frame", "hostview"} {
		if !seen[ui+name] {
			t.Errorf("found no files of internal/ui/%s, so the test checks nothing", name)
		}
	}
}
