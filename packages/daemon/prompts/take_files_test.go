//go:build !js

package prompts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRenderDate(t *testing.T) {
	p := protocol.SavedPrompt{Name: "standup", Body: "Since {{day}}.", Fields: []protocol.PromptField{{Name: "day", Type: protocol.PromptFieldDate, Default: protocol.PromptDateToday}}}
	if got, err := Render(p, map[string]string{"day": "2026-12-24"}, nil); err != nil || got != "Since 2026-12-24." {
		t.Fatalf("%q, %v", got, err)
	}
	before := time.Now().Format(time.DateOnly)
	got, err := Render(p, nil, nil)
	if after := time.Now().Format(time.DateOnly); err != nil || got != "Since "+before+"." && got != "Since "+after+"." {
		t.Fatalf("today is %q, %v", got, err)
	}
	for _, day := range []string{"24.12.2026", "2026-02-30", "today"} {
		if got, err := Render(p, map[string]string{"day": day}, nil); err == nil {
			t.Errorf("%s passed for a day: %q", day, got)
		}
	}
}

func TestTakeFiles(t *testing.T) {
	root := t.TempDir()
	ws := &protocol.Workspace{Cwd: root}
	cwd := filepath.Join(root, "app")
	outside := filepath.Join(t.TempDir(), "key.png")
	for _, f := range []string{filepath.Join(cwd, "a.png"), filepath.Join(cwd, "IMG.HEIC"), filepath.Join(root, "notes", "plan.md"), outside} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := protocol.SavedPrompt{Name: "compare", Body: "{{shots}} against {{plan}}", Fields: []protocol.PromptField{{Name: "shots", Type: protocol.PromptFieldImage}, {Name: "plan", Type: protocol.PromptFieldFile}, {Name: "note"}}}
	plan := filepath.Join(root, "notes", "plan.md")
	given := map[string]string{"shots": "a.png\n" + filepath.Join(cwd, "IMG.HEIC") + "\n", "plan": plan, "note": "n"}
	values, files, err := takeFiles(p, given, ws, cwd)
	if err != nil {
		t.Fatal(err)
	}
	text, err := Render(p, values, nil)
	if err != nil || text != "a.png, IMG.HEIC against "+plan {
		t.Fatalf("%q, %v", text, err)
	}
	if given["shots"] != "a.png\n"+filepath.Join(cwd, "IMG.HEIC")+"\n" {
		t.Fatal("the values of the caller changed")
	}
	if len(files) != 3 || files[0].Type != "image" || files[0].Name != "a.png" || files[0].Path != filepath.Join(cwd, "a.png") || files[0].MimeType != "image/png" || files[1].MimeType != "image/heic" || files[2].Type != "uploaded_file" || files[2].Path != plan {
		t.Fatalf("files = %+v", files)
	}
	if _, twice, err := takeFiles(p, map[string]string{"shots": "a.png", "plan": "a.png"}, ws, cwd); err != nil || len(twice) != 1 {
		t.Fatalf("one file of two fields: %+v, %v", twice, err)
	}

	for link, target := range map[string]string{"out.png": outside, "in.md": plan} {
		if err := os.Symlink(target, filepath.Join(cwd, link)); err != nil {
			t.Skip(err)
		}
	}
	if _, linked, err := takeFiles(p, map[string]string{"plan": "in.md"}, ws, cwd); err != nil || len(linked) != 1 {
		t.Errorf("a link inside the workspace: %+v, %v", linked, err)
	}

	for name, c := range map[string]struct {
		cwd, field, path, want string
	}{
		"a link out":  {cwd, "shots", "out.png", "outside the workspace"},
		"outside":     {cwd, "plan", outside, "outside the workspace"},
		"climbs":      {cwd, "plan", "../../key.png", "outside the workspace"},
		"missing":     {cwd, "plan", "b.md", "there is no file"},
		"a directory": {cwd, "plan", "../notes", "is not a file"},
		"no picture":  {cwd, "shots", "../notes/plan.md", "is not a picture"},
		"no checkout": {"", "plan", plan, "needs a workspace"},
	} {
		if _, _, err := takeFiles(p, map[string]string{c.field: c.path}, ws, c.cwd); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := takeFiles(p, map[string]string{"plan": outside}, nil, cwd); err == nil {
		t.Error("a session without a workspace took a file from elsewhere")
	}
	many := make([]string, protocol.PromptFilesMax+1)
	for i := range many {
		many[i] = "f" + strings.Repeat("x", i) + ".txt"
		if err := os.WriteFile(filepath.Join(cwd, many[i]), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := takeFiles(p, map[string]string{"plan": strings.Join(many, "\n")}, ws, cwd); err == nil {
		t.Error("a prompt took more files than it may")
	}
}
