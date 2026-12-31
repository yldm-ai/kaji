//go:build !js && !ios && !android

package state

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

func TestRemoteEditorArgs(t *testing.T) {
	ed := func(id string) ExternalEditor { return ExternalEditor{ID: id, Label: id, Command: id} }
	box := sshtunnel.Target{Host: "dev@build-box"}
	cases := []struct {
		editor string
		target sshtunnel.Target
		want   []string
	}{
		{"vscode", box, []string{"--remote", "ssh-remote+dev@build-box", "/srv/app"}},
		{"windsurf", sshtunnel.Target{Host: "build-box", SSHPort: 22}, []string{"--remote", "ssh-remote+build-box", "/srv/app"}},
		{"cursor", box, []string{"--new-window", "--remote", "ssh-remote+dev@build-box", "/srv/app"}},
		{"zed", box, []string{"ssh://dev@build-box/srv/app"}},
		{"zed", sshtunnel.Target{Host: "dev@build-box", SSHPort: 2222}, []string{"ssh://dev@build-box:2222/srv/app"}},
		{"zed", sshtunnel.Target{Host: "fe80::1"}, []string{"ssh://[fe80::1]/srv/app"}},
	}
	for _, c := range cases {
		got, err := RemoteEditorArgs(ed(c.editor), c.target, "/srv/app")
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Fatalf("%s %+v: got %q, %v; want %q", c.editor, c.target, got, err, c.want)
		}
	}
	if _, err := RemoteEditorArgs(ed("goland"), box, "/srv/app"); !errors.Is(err, ErrRemoteEditorUnsupported) {
		t.Fatalf("goland: %v", err)
	}
	if _, err := RemoteEditorArgs(ed("vscode"), sshtunnel.Target{Host: "box", SSHPort: 2222}, "/srv/app"); err == nil {
		t.Fatal("a custom port needs an ssh config alias for Remote-SSH")
	}
	if _, err := RemoteEditorArgs(ed("zed"), box, "relative/path"); err == nil {
		t.Fatal("relative remote paths must be rejected")
	}
}

func TestExternalEditorsOpenFilesAtALine(t *testing.T) {
	ed := func(id string) ExternalEditor { return ExternalEditor{ID: id, Label: id, Command: id} }
	const file = "/srv/app/a.go"
	for _, c := range []struct {
		editor       string
		line, column int
		want         []string
	}{
		{"vscode", 12, 4, []string{"--goto", file + ":12:4"}},
		{"cursor", 12, 0, []string{"--goto", file + ":12"}},
		{"windsurf", 0, 0, []string{file}},
		{"zed", 12, 4, []string{file + ":12:4"}},
		{"goland", 12, 4, []string{"--line", "12", file}},
		{"xcode", 12, 0, []string{"--line", "12", file}},
	} {
		if got := ed(c.editor).fileArgs(file, c.line, c.column); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s at %d:%d: got %q, want %q", c.editor, c.line, c.column, got, c.want)
		}
	}
	box := sshtunnel.Target{Host: "dev@build-box"}
	want := []string{"--remote", "ssh-remote+dev@build-box", "--goto", file + ":12"}
	if got, err := ed("vscode").remoteFileArgs(box, file, 12, 0); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("over SSH: got %q, %v; want %q", got, err, want)
	}
	for _, id := range []string{"zed", "goland", "finder"} {
		if _, err := ed(id).remoteFileArgs(box, file, 12, 0); !errors.Is(err, ErrRemoteEditorUnsupported) {
			t.Errorf("%s over SSH: %v", id, err)
		}
	}
	if ed("finder").OpensFiles(false) {
		t.Error("Finder is offered to open a file")
	}
}

func TestEditorsAreFoundUnderTheirNewName(t *testing.T) {
	system, own := t.TempDir(), t.TempDir()
	folders := []string{system, own}
	install := func(dir, name string) string {
		t.Helper()
		p := filepath.Join(dir, name+".app")
		if err := os.Mkdir(p, 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cursor := ExternalEditor{ID: "cursor", Label: "Cursor", Command: "cursor", AppName: "Cursor"}
	if _, ok := cursor.findApp(folders); ok {
		t.Error("found an app that is not there")
	}
	old := install(system, "Cursor")
	if ed, ok := cursor.findApp(folders); !ok || ed.Path != old || ed.Label != "Cursor" {
		t.Errorf("the old app: %+v, %v", ed, ok)
	}
	// An update can leave the old app behind.
	renamed := install(own, "Grok Build")
	if ed, ok := cursor.findApp(folders); !ok || ed.Path != renamed || ed.Label != "Grok Build" || ed.ID != "cursor" {
		t.Errorf("the renamed app: %+v, %v", ed, ok)
	}
	goland := install(own, "GoLand")
	if ed, ok := (ExternalEditor{ID: "goland", Label: "GoLand", AppName: "GoLand"}).findApp(folders); !ok || ed.Path != goland || ed.Label != "GoLand" {
		t.Errorf("an app in the user's own folder: %+v, %v", ed, ok)
	}
}

func TestOwnEditor(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string, mode os.FileMode) string {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	plain := write("plain/Slate"+ext, "", 0o700)
	code := write("codium/bin/codium"+ext, "", 0o700)
	write("codium/resources/app/product.json", `{"applicationName":"codium"}`, 0o600)
	if ed, ok := ownEditor(plain); !ok || ed.Label != "Slate" || !ed.OpensFiles(false) || ed.OpensFiles(true) || ed.SupportsRemoteSSH() {
		t.Errorf("a plain app: %+v, %v", ed, ok)
	} else if bin, ok := ed.binary(); ok {
		t.Errorf("a plain app gets the arguments of an editor through %q", bin)
	}
	if ed, ok := ownEditor(code); !ok || ed.Label != "codium" || ed.OpensFiles(true) {
		t.Errorf("an app built on VS Code: %+v, %v", ed, ok)
	} else if bin, ok := ed.binary(); !ok || bin != code || !reflect.DeepEqual(ed.fileArgs("a.go", 3, 0), []string{"--goto", "a.go:3"}) {
		t.Errorf("an app built on VS Code opens a line with %q %q", bin, ed.fileArgs("a.go", 3, 0))
	}
	for _, p := range []string{"", "Slate", dir, filepath.Join(dir, "gone"+ext), write("notes.txt", "text", 0o600)} {
		if ed, ok := ownEditor(p); ok {
			t.Errorf("%q counts as the app %+v", p, ed)
		}
	}
	if runtime.GOOS != "darwin" {
		return
	}
	command := write("Codium.app/Contents/Resources/app/bin/codium", "", 0o700)
	write("Codium.app/Contents/Resources/app/product.json", `{"applicationName":"codium"}`, 0o600)
	if ed, ok := ownEditor(filepath.Join(dir, "Codium.app")); !ok || ed.Label != "Codium" {
		t.Errorf("an app bundle: %+v, %v", ed, ok)
	} else if bin, ok := ed.binary(); !ok || bin != command {
		t.Errorf("the command of an app bundle is %q, %v", bin, ok)
	}
}
