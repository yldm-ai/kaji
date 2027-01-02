//go:build !js && !ios && !android

// Package apps holds the clients of Kaji, one directory with an nsgo.yaml each, and the code they share in internal. The tests here find the clients by themselves, so that a new one is checked from its first commit.
package apps

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/project"
	"go.yaml.in/yaml/v3"
)

const (
	module = "github.com/yldm-ai/kaji/apps"
	shared = module + "/internal/"
)

// client is a directory below apps with the targets its nsgo.yaml builds.
type client struct {
	dir     string
	targets []string
}

func clients(t *testing.T) []client {
	t.Helper()
	projects, err := filepath.Glob("*/nsgo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var out []client
	for _, path := range projects {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var project struct {
			Build     struct{ Targets []string }
			Resources []string
		}
		if err := yaml.Unmarshal(data, &project); err != nil {
			t.Fatal(err)
		}
		if len(project.Build.Targets) == 0 {
			t.Errorf("%s names no build targets, so nothing is checked for it", path)
		}
		if !slices.Contains(project.Resources, "../internal/resources") {
			t.Errorf("%s does not list ../internal/resources, so the notifications of the client have no sounds", path)
		}
		out = append(out, client{filepath.Dir(path), project.Build.Targets})
	}
	if len(out) < 3 {
		t.Fatalf("found only the clients %v", out)
	}
	return out
}

// TestNSGoAcceptsTheClients loads each nsgo.yaml as the nsgo command does. It refuses a value that a YAML parser takes, and then neither builds nor tests the client, which nothing else here would notice.
func TestNSGoAcceptsTheClients(t *testing.T) {
	for _, c := range clients(t) {
		if _, err := project.Load(c.dir); err != nil {
			t.Errorf("%s: %v", c.dir, err)
		}
	}
}

// in reports whether pkg is parent or lies in it.
func in(pkg, parent string) bool {
	return pkg == parent || strings.HasPrefix(pkg, parent+"/")
}

// layouts are the parts of the shared code that not every client may link, with everything below them, although Go lets it.
var layouts = []string{"ui/desktop", "ui/office", "ui/phone"}

// linksLayouts lists the clients that link other layouts than the console alone, which is what a client gets that is not here.
var linksLayouts = map[string][]string{
	"studio": {"ui/desktop", "ui/office"},
	// The phone has no console and no editor.
	"companion": {"ui/office", "ui/phone"},
}

// TestClientsLinkOnlyTheirOwn looks at everything that goes into each program. The app works with the root package of nsgo-deployer and its panel, while the SDKs of the platforms belong to the daemon: one import of its project package would put them all into every phone and browser. The models of the 3D world are 140 MB.
func TestClientsLinkOnlyTheirOwn(t *testing.T) {
	for _, c := range clients(t) {
		targets := c.targets
		if c.dir == "ade" {
			// It has no release for Windows, but it still builds there.
			targets = append(slices.Clone(targets), "windows_x64")
		}
		for _, target := range targets {
			t.Run(c.dir+"-"+target, func(t *testing.T) {
				t.Parallel()
				system, arch, _ := strings.Cut(target, "_")
				switch system {
				case "macos":
					system = "darwin"
				case "web":
					system, arch = "js", "wasm"
				case "ios":
					arch = "arm64"
				}
				if arch == "x64" {
					arch = "amd64"
				}
				cmd := exec.Command("go", "list", "-deps", "./"+c.dir)
				cmd.Env = append(os.Environ(), "GOOS="+system, "GOARCH="+arch, "CGO_ENABLED=1")
				var problem strings.Builder
				cmd.Stderr = &problem
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("%v\n%s", err, &problem)
				}
				forbidden := []string{"k8s.io", "github.com/moby", "github.com/superfly"}
				allowed, ok := linksLayouts[c.dir]
				if !ok {
					allowed = []string{"ui/desktop"}
				}
				if c.dir != "studio" {
					forbidden = append(forbidden, "github.com/yldm-ai/kaji-assets/runtime/studio", "github.com/yldm-ai/kaji-assets/runtime/city")
				}
				if c.dir != "muse" {
					for _, page := range []string{"coordinator", "chat", "inbox", "flow", "canvas"} {
						forbidden = append(forbidden, shared+"ui/desktop/tools/"+page)
					}
				}
				if c.dir != "ops" {
					for _, page := range []string{"ops", "automation", "pilot"} {
						forbidden = append(forbidden, shared+"ui/desktop/tools/"+page)
					}
				}
				for pkg := range strings.FieldsSeq(string(out)) {
					for _, layout := range layouts {
						if in(pkg, shared+layout) && !slices.Contains(allowed, layout) {
							t.Errorf("it depends on %s: a client that is meant to show %s says so in linksLayouts", pkg, layout)
						}
					}
					if slices.ContainsFunc(forbidden, func(f string) bool { return in(pkg, f) }) {
						t.Errorf("it depends on %s", pkg)
					}
				}
			})
		}
	}
}

// TestClientsAnswerFormulas finds a client on computers that can open a workbook and does not call office.AnswerFormulas before anything else in main. The app starts itself again to calculate formulas: without the call it calculates none, and with a late one a second window could open.
func TestClientsAnswerFormulas(t *testing.T) {
	checked := 0
	for _, c := range clients(t) {
		if !slices.ContainsFunc(c.targets, func(target string) bool {
			system, _, _ := strings.Cut(target, "_")
			return system == "macos" || system == "linux" || system == "windows"
		}) {
			continue
		}
		out, err := exec.Command("go", "list", "-deps", "./"+c.dir).Output()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(strings.Fields(string(out)), shared+"content/office") {
			continue
		}
		checked++
		first := firstStatement(t, filepath.Join(c.dir, "main.go"), "main")
		if calls(first, "desktop", "Run") {
			first = firstStatement(t, "internal/ui/desktop/views.go", "Run")
		}
		if check, ok := first.(*ast.IfStmt); !ok || !calls(check.Cond, "office", "AnswerFormulas") {
			t.Errorf("main of %s does not begin with \"if sshtunnel.AnswerSSH() || office.AnswerFormulas() { return }\"", c.dir)
		}
	}
	if checked < 4 {
		t.Errorf("checked only %d clients", checked)
	}
}

func firstStatement(t *testing.T, path, function string) ast.Stmt {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range file.Decls {
		if f, ok := decl.(*ast.FuncDecl); ok && f.Recv == nil && f.Name.Name == function && len(f.Body.List) > 0 {
			return f.Body.List[0]
		}
	}
	t.Fatalf("%s has no function %s", path, function)
	return nil
}

// calls reports whether node calls function of the package imported as pkg.
func calls(node ast.Node, pkg, function string) (found bool) {
	ast.Inspect(node, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if s, ok := call.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == function {
				from, ok := s.X.(*ast.Ident)
				found = found || ok && from.Name == pkg
			}
		}
		return !found
	})
	return found
}

// TestPhoneFilesHaveEveryPackageOfTheApp compares what Go links into the phone's app with the files that its acceptance covers. A change of a package that is missing there would go to TestFlight without anybody trying it.
func TestPhoneFilesHaveEveryPackageOfTheApp(t *testing.T) {
	cmd := exec.Command("go", "list", "-deps", "./companion")
	cmd.Env = append(os.Environ(), "GOOS=ios", "GOARCH=arm64", "CGO_ENABLED=1")
	var problem strings.Builder
	cmd.Stderr = &problem
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v\n%s", err, &problem)
	}
	var files []string
	for pkg := range strings.FieldsSeq(string(out)) {
		if path, ok := strings.CutPrefix(pkg, "github.com/yldm-ai/kaji/"); ok && path != "apps/internal/changelog" { // The news change with every pull request.
			files = append(files, path+"/a.go")
		}
	}
	if len(files) < 20 {
		t.Fatalf("found only the packages %v", files)
	}
	script := exec.Command("bash", "../.github/scripts/phone-ui-files.sh")
	script.Stdin = strings.NewReader(strings.Join(files, "\n") + "\n")
	covered, err := script.Output()
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Fields(string(covered))
	for _, file := range files {
		if !slices.Contains(got, file) {
			t.Errorf("the app links %s, which phone-ui-files.sh leaves out", filepath.Dir(file))
		}
	}
}

// choosesLayout reports whether pkg is the main package or the shell of a client.
func choosesLayout(pkg string) bool {
	name, rest, _ := strings.Cut(strings.TrimPrefix(pkg, module+"/"), "/")
	return rest == "" && name != "internal" || rest == "internal/shell"
}

// TestSharedCodeIsGrouped keeps a new package from landing beside the groups of apps/internal. localbuild cannot move into system: installed apps recognize a checkout of Kaji by its path.
func TestSharedCodeIsGrouped(t *testing.T) {
	groups := []string{"assets", "changelog", "content", "localbuild", "locales", "resources", "state", "system", "ui", "uitest"}
	entries, err := os.ReadDir("internal")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() && !slices.Contains(groups, entry.Name()) {
			t.Errorf("apps/internal/%s belongs into one of %v", entry.Name(), groups)
		}
	}
	if _, err := os.Stat("internal/localbuild/desktop.go"); err != nil {
		t.Errorf("installed apps recognize a checkout of Kaji by this file: %v", err)
	}
}

// TestImportBoundaries checks what Go's own rule for internal packages leaves open. That one keeps the packages of a client from all others and from the shared code. This parses the files of every platform.
func TestImportBoundaries(t *testing.T) {
	seen := map[string]bool{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != "." && (strings.HasPrefix(name, ".") || name == "testdata" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".go" {
			return nil
		}
		pkg := module + "/" + filepath.ToSlash(filepath.Dir(path))
		seen[pkg] = true
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		test := strings.HasSuffix(path, "_test.go") || in(pkg, shared+"uitest") || in(pkg, module+"/studio/internal/uitest")
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			switch {
			// They are modules of their own, and Go would let them in because they lie below apps.
			case (in(pkg, module+"/cli") || in(pkg, module+"/tools")) && in(imported, module+"/internal"):
				t.Errorf("%s imports %s, but the shared code of the clients needs private modules", path, imported)
			// The console is a whole layout. A client chooses it in its main package or its shell, and nothing else may bring it along.
			case !test && in(imported, shared+"ui/desktop") && !in(pkg, shared+"ui/desktop") && !choosesLayout(pkg):
				t.Errorf("%s imports the console %s, which only the main package or the shell of a client may choose", path, imported)
			// The parts of the phone are for the clients that are apps for phones, and only such a client starts their shell.
			case !test && in(imported, shared+"ui/phone") && in(pkg, module+"/internal") && !in(pkg, shared+"ui/phone"):
				t.Errorf("%s imports %s, which would bring the phone into every client", path, imported)
			case !test && in(imported, shared+"ui/phone/shell") && !choosesLayout(pkg):
				t.Errorf("%s imports %s, which only the main package or the shell of a client may choose", path, imported)
			// The root mounts the dialogs and the views of a remote machine that the desktop has too. The shell under it routes to pages of the phone only.
			case !test && pkg == shared+"ui/phone/shell" && filepath.Base(path) != "root.go" && slices.Contains([]string{"screens", "sidebar", "workspace", "modals"}, strings.TrimPrefix(imported, shared+"ui/")):
				t.Errorf("%s must route to a page of the phone, got %s", path, imported)
			}
			for name, layouts := range map[string][]string{
				"approot":  {"screens", "sidebar", "workspace", "desktop"},
				"hostview": {"screens", "sidebar", "workspace", "desktop", "approot"},
			} {
				if in(pkg, shared+"ui/"+name) && slices.ContainsFunc(layouts, func(l string) bool { return in(imported, shared+"ui/"+l) }) {
					t.Errorf("%s imports %s, but %s is for clients of every layout and may know none", path, imported, name)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range []string{"cli", "tools/kaji-stage", "internal/ui/approot", "internal/ui/hostview", "internal/ui/desktop/workspace", "internal/ui/phone/shell"} {
		if !seen[module+"/"+pkg] {
			t.Errorf("found no files of %s, so its rule checks nothing", pkg)
		}
	}
}

// clientTests is the workflow with the tests of the clients.
const clientTests = "./.github/workflows/clients.yml"

// Each app can be released on a commit that already shipped another app. Check the workflow and the update destination together.
func TestIndependentReleaseChannels(t *testing.T) {
	var workflow struct {
		On struct {
			Dispatch struct {
				Inputs struct{ Client struct{ Options []string } }
			} `yaml:"workflow_dispatch"`
		}
		Jobs map[string]struct {
			Needs any
			If    string
			Uses  string
		}
	}
	read := func(path string, v any) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = yaml.Unmarshal(data, v); err != nil {
			t.Fatal(err)
		}
	}
	read("../.github/workflows/studio-release.yml", &workflow)
	var products []string
	for _, c := range clients(t) {
		products = append(products, c.dir)
	}
	slices.Sort(products)
	if !slices.Equal(products, []string{"ade", "companion", "muse", "ops", "studio"}) {
		t.Fatalf("expected Desktop, Companion, Muse, Ops and Studio, got %v", products)
	}
	options := workflow.On.Dispatch.Inputs.Client.Options
	// A client goes out only when its tests passed for this commit, and the daemon also when they failed.
	if needs := fmt.Sprint(workflow.Jobs["publish"].Needs); workflow.Jobs["clients"].Uses != clientTests || !strings.Contains(needs, "clients") || !strings.Contains(workflow.Jobs["publish"].If, "needs.clients.result == 'success'") {
		t.Error("studio-release.yml publishes a client without its tests")
	}
	var desktop struct {
		Jobs map[string]struct {
			Needs any
			If    string
			Uses  string
			Env   map[string]string
		}
	}
	read("../.github/workflows/backend-release.yml", &desktop)
	if publish := desktop.Jobs["publish"]; desktop.Jobs["clients"].Uses != clientTests || fmt.Sprint(publish.Needs) != "clients" || !strings.Contains(publish.Env["DESKTOP_TARGETS"], "needs.clients.result == 'success'") {
		t.Error("backend-release.yml builds the desktop app without its tests")
	}
	// Whatever builds a version of Kaji publishes a canary. Only `kaji rollout` makes it a release, after it was accepted.
	for _, name := range []string{"backend-release.yml", "release-on-main.yml", "desktop-update.yml"} {
		data, err := os.ReadFile("../.github/workflows/" + name)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(data)) {
			if strings.Contains(line, "gh release edit") || strings.Contains(line, "gh release create") && !strings.Contains(line, " --prerelease --latest=false ") {
				t.Errorf("%s publishes past the canary channel: %s", name, strings.TrimSpace(line))
			}
		}
	}
	// Installed apps update themselves to what this one builds.
	desktop.Jobs = nil
	read("../.github/workflows/desktop-update.yml", &desktop)
	if publish := desktop.Jobs["publish"]; desktop.Jobs["clients"].Uses != clientTests || !strings.Contains(fmt.Sprint(publish.Needs), "clients") || !strings.Contains(publish.If, "(needs.plan.outputs.tested == 'yes' || needs.clients.result == 'success')") {
		t.Error("desktop-update.yml publishes the desktop app without its tests")
	}
	// `kaji rollout` builds the clients on a Mac of the maintainers. The workflows are for a time when it cannot, so none starts by itself, and none takes a Mac that costs money.
	for _, name := range []string{"backend-release.yml", "desktop-update.yml", "studio-release.yml", "clients.yml"} {
		data, err := os.ReadFile("../.github/workflows/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "depot-macos") {
			t.Errorf("%s runs on a Mac that costs money", name)
		}
		var starts struct{ On map[string]any }
		read("../.github/workflows/"+name, &starts)
		for event := range starts.On {
			if event != "workflow_dispatch" && event != "workflow_call" {
				t.Errorf("%s starts by itself on %s", name, event)
			}
		}
	}
	var signer struct{ Updates struct{ Key string } }
	read("studio/nsgo.yaml", &signer)
	if signer.Updates.Key == "" {
		t.Fatal("Studio needs a signing key for the shared release job")
	}
	var expected []string
	for _, c := range clients(t) {
		if c.dir == "ade" || !slices.Contains(c.targets, "macos_arm64") {
			continue
		}
		expected = append(expected, c.dir)
		var cfg struct {
			ID      string
			Release struct {
				GitHub string
				Prefix string `yaml:"tag_prefix"`
			}
			Updates struct {
				Feed, Key, Channel string
				Automatic          bool
				Downloads          bool `yaml:"automatic_downloads"`
			}
		}
		read(filepath.Join(c.dir, "nsgo.yaml"), &cfg)
		if cfg.ID != "ai.yldm.kaji."+c.dir || cfg.Release.GitHub != "yldm-ai/kaji" || cfg.Release.Prefix != c.dir+"-v" {
			t.Errorf("%s lacks its own bundle ID or release prefix", c.dir)
		}
		if cfg.Updates.Feed != "https://github.com/yldm-ai/kaji/releases/download/"+c.dir+"-feed/" || cfg.Updates.Key != signer.Updates.Key || cfg.Updates.Channel != "none" || !cfg.Updates.Automatic || !cfg.Updates.Downloads {
			t.Errorf("%s must use its own signed feed only for distribution builds", c.dir)
		}
	}
	slices.Sort(options)
	slices.Sort(expected)
	if !slices.Equal(options, expected) {
		t.Fatalf("release choices: %v, want %v", options, expected)
	}
}
