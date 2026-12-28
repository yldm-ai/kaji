//go:build !js

package scripts

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeProject(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestDeclaredCommands(t *testing.T) {
	const makefile = "CC := gcc\nNAME = a:b\nexport V ::= 1\n.PHONY: run \\\n\ttest\n\nrun: build ; ./app\ntest: CFLAGS = -g\ntest: # checks\n\tgo test: x\nbuild main.o: main.c\n\tcc\n%.o: %.c\n$(BIN): x\n"
	for name, c := range map[string]struct {
		files map[string]string
		want  []string // ID=command
	}{
		"nothing":                         {files: map[string]string{"README.md": "x"}},
		"npm":                             {files: map[string]string{"package.json": `{"scripts":{"zip":"a","build":"b","dev":"c"}}`}, want: []string{"dev=npm run dev", "build=npm run build", "zip=npm run zip"}},
		"the manager of the lockfile":     {files: map[string]string{"package.json": `{"packageManager":"yarn@4","scripts":{"dev":"a"}}`, "pnpm-lock.yaml": ""}, want: []string{"dev=pnpm run dev"}},
		"the manager the project names":   {files: map[string]string{"package.json": `{"packageManager":"yarn@4","scripts":{"dev":"a"}}`}, want: []string{"dev=yarn run dev"}},
		"what the manager runs by itself": {files: map[string]string{"package.json": `{"scripts":{"build":"a","prebuild":"b","postinstall":"c","prepare":"d","preview":"e","empty":" "}}`}, want: []string{"build=npm run build", "preview=npm run preview"}},
		"a name is one word":              {files: map[string]string{"package.json": `{"scripts":{"a b; rm -rf ~":"x","$(id)":"x","--prefix=/":"x","it\u202es":"x","new\nline":"x","test:unit":"x"}}`}, want: []string{"$(id)=npm run '$(id)'", "a b; rm -rf ~=npm run 'a b; rm -rf ~'", "test:unit=npm run test:unit"}},
		"a broken package.json":           {files: map[string]string{"package.json": "{"}},
		"the commands of a makefile":      {files: map[string]string{"Makefile": makefile}, want: []string{"run=make run", "test=make test"}},
		"a makefile without .PHONY":       {files: map[string]string{"Makefile": "define HELP\nUsage: x\nendef\nall: app\napp.o: a.c\nout/app: x\nclean:\n"}, want: []string{"all=make all", "clean=make clean"}},
		"the makefile that make takes":    {files: map[string]string{"GNUmakefile": "one:\n", "Makefile": "two:\n"}, want: []string{"one=make one"}},
		"rust with a program":             {files: map[string]string{"Cargo.toml": "", "src/main.rs": ""}, want: []string{"run=cargo run", "test=cargo test"}},
		"a rust library":                  {files: map[string]string{"Cargo.toml": ""}, want: []string{"test=cargo test"}},
		"several tools": {files: map[string]string{"package.json": `{"scripts":{"test":"a"}}`, "Makefile": "test:\n", "go.mod": "module x\n"},
			want: []string{"test=npm run test", "make:test=make test", "go:test=go test ./...", "vet=go vet ./..."}},
	} {
		t.Run(name, func(t *testing.T) {
			list, err := NewManager(nil).Discover(writeProject(t, c.files))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, sc := range list {
				got = append(got, sc.ID+"="+sc.Command)
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestDeclaredCommandsAreBounded(t *testing.T) {
	var targets strings.Builder
	for c := 'a'; c <= 'z'; c++ {
		targets.WriteString(string(c) + ":\n")
	}
	dir := writeProject(t, map[string]string{"Makefile": targets.String()})
	if list := declared(dir); len(list) != maxDeclared {
		t.Fatalf("%d commands", len(list))
	}
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte("run:\n"+strings.Repeat("#", maxDeclaringFile)), 0o644); err != nil {
		t.Fatal(err)
	}
	if list := declared(dir); len(list) != 0 {
		t.Fatalf("a file beyond the limit was read: %+v", list)
	}
}

// A lockfile, a makefile or another tool that comes later shows at once, though the list is cached.
func TestDeclaredCommandsFollowTheProject(t *testing.T) {
	dir := writeProject(t, map[string]string{"package.json": `{"scripts":{"dev":"a"}}`})
	m := NewManager(nil)
	check := func(want ...string) {
		t.Helper()
		list, err := m.Discover(dir)
		var got []string
		for _, sc := range list {
			got = append(got, sc.Command)
		}
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("got %q, %v, want %q", got, err, want)
		}
	}
	check("npm run dev")
	for _, step := range []struct {
		file, body string
		want       []string
	}{
		{"bun.lock", "", []string{"bun run dev"}},
		{"Makefile", "all:\n", []string{"bun run dev", "make all"}},
		{"kaji.yaml", "scripts:\n  - id: own\n    command: ./own\n", []string{"./own"}},
	} {
		if err := os.WriteFile(filepath.Join(dir, step.file), []byte(step.body), 0o644); err != nil {
			t.Fatal(err)
		}
		check(step.want...)
	}
}

// cmd has no quoting that holds, so there only plain names stand in a command line.
func TestShellWordOnWindows(t *testing.T) {
	for name, want := range map[string]bool{"test:unit": true, "a&b": false, "a b": false, "%PATH%": false, "": false, "-x": false} {
		if _, ok := shellWord(name, "windows"); ok != want {
			t.Errorf("%q: %v", name, ok)
		}
	}
}
