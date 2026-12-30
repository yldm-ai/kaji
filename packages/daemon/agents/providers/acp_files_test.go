//go:build !js

package providers

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
)

// fileAgent is an agent that asks Kaji for files, with a workspace of two folders next to one that does not belong to it.
type fileAgent struct {
	t                *testing.T
	ws, lib, outside string
	conn             *stdiorpc.Conn
}

func newFileAgent(t *testing.T) fileAgent {
	t.Helper()
	base := t.TempDir()
	a := fileAgent{t: t, ws: filepath.Join(base, "ws"), lib: filepath.Join(base, "lib"), outside: filepath.Join(base, "outside")}
	for _, dir := range []string{a.ws, a.lib, a.outside} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	agentIn, kajiOut := io.Pipe()
	kajiIn, agentOut := io.Pipe()
	t.Cleanup(func() { _ = kajiOut.Close(); _ = agentOut.Close() })
	p := &ACPProvider{}
	stdiorpc.New(kajiOut, kajiIn, stdiorpc.Options{Name: "acp", Handle: func(r *stdiorpc.Request) {
		if r.Method == "fs/read_text_file" {
			p.handleACPReadTextFile(r, a.ws, a.lib)
			return
		}
		p.handleACPWriteTextFile(r, a.ws, a.lib)
	}})
	a.conn = stdiorpc.New(agentOut, agentIn, stdiorpc.Options{Name: "agent"})
	return a
}

func (a fileAgent) write(path, text string) error {
	_, err := a.conn.Call(a.t.Context(), "fs/write_text_file", map[string]any{"path": path, "content": text})
	return err
}

func (a fileAgent) read(path string) (string, error) {
	raw, err := a.conn.Call(a.t.Context(), "fs/read_text_file", map[string]any{"path": path})
	var res struct {
		Content string `json:"content"`
	}
	_ = json.Unmarshal(raw, &res)
	return res.Content, err
}

func (a fileAgent) link(target, name string) {
	a.t.Helper()
	if err := os.Symlink(target, name); err != nil {
		if runtime.GOOS == "windows" {
			a.t.Skip(err)
		}
		a.t.Fatal(err)
	}
}

func (a fileAgent) put(path, text string, perm os.FileMode) {
	a.t.Helper()
	if err := os.WriteFile(path, []byte(text), perm); err != nil {
		a.t.Fatal(err)
	}
}

func TestAgentFilesThroughLinksThatLeadOut(t *testing.T) {
	a := newFileAgent(t)
	a.put(filepath.Join(a.outside, "secret"), "theirs", 0o600)
	a.link(a.outside, filepath.Join(a.ws, "docs"))
	a.link(filepath.Join(a.ws, "docs"), filepath.Join(a.ws, "again"))
	a.link(filepath.Join(a.outside, "secret"), filepath.Join(a.ws, "file"))
	a.link(filepath.Join("..", "outside", "made"), filepath.Join(a.ws, "empty"))
	a.link(a.outside, filepath.Join(a.lib, "docs"))

	for path, link := range map[string]string{
		"docs/secret":                          filepath.Join(a.ws, "docs"),
		"docs/new":                             filepath.Join(a.ws, "docs"),
		"docs/a/b/new":                         filepath.Join(a.ws, "docs"),
		"again/secret":                         filepath.Join(a.ws, "again"),
		"file":                                 filepath.Join(a.ws, "file"),
		"empty":                                filepath.Join(a.ws, "empty"),
		"empty/new":                            filepath.Join(a.ws, "empty"),
		filepath.Join(a.lib, "docs", "secret"): filepath.Join(a.lib, "docs"),
	} {
		text, readErr := a.read(path)
		for how, err := range map[string]error{"read": readErr, "write": a.write(path, "ours")} {
			if err == nil || !strings.Contains(err.Error(), "leads out") || !strings.Contains(err.Error(), filepath.Base(link)) {
				t.Errorf("%s %s: %v", how, path, err)
			}
		}
		if text != "" {
			t.Errorf("%s was read: %q", path, text)
		}
	}
	entries, _ := os.ReadDir(a.outside)
	secret, _ := os.ReadFile(filepath.Join(a.outside, "secret"))
	if len(entries) != 1 || string(secret) != "theirs" {
		t.Errorf("the folder outside now holds %v and %q", entries, secret)
	}
}

func TestAgentFilesThroughLinksInTheWorkspace(t *testing.T) {
	a := newFileAgent(t)
	if err := os.MkdirAll(filepath.Join(a.ws, "releases", "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.link(filepath.Join("releases", "1"), filepath.Join(a.ws, "current"))
	a.link(a.lib, filepath.Join(a.ws, "shared"))
	a.link(a.ws, filepath.Join(a.lib, "app"))
	a.link(filepath.Join(a.lib, "later", "made"), filepath.Join(a.ws, "empty"))
	for path, real := range map[string]string{
		"current/a.txt":                     filepath.Join(a.ws, "releases", "1", "a.txt"),
		"shared/deep/b.txt":                 filepath.Join(a.lib, "deep", "b.txt"),
		filepath.Join(a.lib, "app", "c"):    filepath.Join(a.ws, "c"),
		"shared/app/current/d":              filepath.Join(a.ws, "releases", "1", "d"),
		"empty":                             filepath.Join(a.lib, "later", "made"),
		"new/folder/e":                      filepath.Join(a.ws, "new", "folder", "e"),
		filepath.Join(a.ws, "written", "f"): filepath.Join(a.ws, "written", "f"),
	} {
		if err := a.write(path, "one\r\ntwo"); err != nil {
			t.Errorf("write %s: %v", path, err)
			continue
		}
		if got, err := os.ReadFile(real); err != nil || string(got) != "one\r\ntwo" {
			t.Errorf("%s holds %q, %v", real, got, err)
		}
		if got, err := a.read(path); err != nil || got != "one\r\ntwo" {
			t.Errorf("read %s: %q, %v", path, got, err)
		}
	}
}

// The workspace is often opened through a link itself, such as /tmp on a Mac.
func TestAgentFilesInAWorkspaceBehindALink(t *testing.T) {
	a := newFileAgent(t)
	named := filepath.Join(filepath.Dir(a.ws), "named")
	a.link(a.ws, named)
	for cwd, path := range map[string]string{named: "a", a.ws: filepath.Join(a.ws, "b")} {
		root, name, err := openACPFile(cwd, path, named)
		if err != nil {
			t.Errorf("%s in %s: %v", path, cwd, err)
			continue
		}
		if err := root.WriteFile(name, []byte("x"), 0o644); err != nil {
			t.Error(err)
		}
		_ = root.Close()
	}
}

func TestAgentWriteKeepsTheMode(t *testing.T) {
	a := newFileAgent(t)
	path := filepath.Join(a.ws, "run.sh")
	a.put(path, "old and longer", 0o700)
	if err := a.write("run.sh", "new"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(path); string(text) != "new" || runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Errorf("%q with mode %v", text, info.Mode())
	}
}

func TestAgentFileBehindACircle(t *testing.T) {
	a := newFileAgent(t)
	a.link("b", filepath.Join(a.ws, "a"))
	a.link("a", filepath.Join(a.ws, "b"))
	if err := a.write("a/x", ""); err == nil || !strings.Contains(err.Error(), "circle") {
		t.Errorf("err = %v", err)
	}
}

// A program that runs beside Kaji puts a link in the place of a folder again and again, also between the check of a path and the write.
func TestAgentWriteWhileAFolderIsSwapped(t *testing.T) {
	a := newFileAgent(t)
	dir := filepath.Join(a.ws, "dir")
	a.link(a.outside, filepath.Join(a.ws, "probe"))
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = os.RemoveAll(dir)
			_ = os.Mkdir(dir, 0o755)
			_ = os.RemoveAll(dir)
			_ = os.Symlink(a.outside, dir)
		}
	}()
	for range 2000 {
		_ = a.write("dir/x", "x") // may fail, but only ever writes into the workspace
	}
	close(stop)
	<-stopped
	if entries, _ := os.ReadDir(a.outside); len(entries) != 0 {
		t.Errorf("a write reached %v outside the workspace", entries)
	}
}
