//go:build !js

package automation

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SavedPromptFiles covers what a saved prompt takes from the user besides text and how it leaves the host: a prompt with a day and pictures is written in the editor, filled in with today, a picked and a pasted picture, and sent with both attached; then it is saved as a file, and imported again over the one that is there.
func SavedPromptFiles(t *testing.T) {
	// A picture opens to draw on only where drawings can be rendered, which a headless Linux cannot by itself.
	app, d := fixture.StartTestApp(t, 1280, 820, nsgotest.DrawingRenderer(func(_ *core.Drawing, size core.Size, _ float64) (*image.RGBA, error) {
		return image.NewRGBA(image.Rect(0, 0, int(size.Width), int(size.Height))), nil
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	dir := t.TempDir()
	picture := func(name string, tint color.Color) string {
		t.Helper()
		img := image.NewRGBA(image.Rect(0, 0, 48, 48))
		for i := range 48 * 48 {
			img.Set(i%48, i/48, tint)
		}
		path := filepath.Join(dir, name)
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	before, after := picture("before.png", color.RGBA{0x2f, 0x6f, 0xed, 0xff}), picture("after.png", color.RGBA{0x22, 0xa0, 0x6b, 0xff})
	saved := func() (protocol.SavedPrompt, bool) {
		t.Helper()
		list, err := cl.ListPrompts(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(list.Prompts, func(p protocol.SavedPrompt) bool { return p.Name == "compare-shots" })
		if i < 0 {
			return protocol.SavedPrompt{}, false
		}
		return list.Prompts[i], true
	}
	choose := func(field, label string) {
		t.Helper()
		app.Press("id:" + field)
		app.WaitFor("role:option >> text:"+label, 3*time.Second)
		app.Press("role:option >> text:" + label)
	}

	// 1. The editor offers the new types, and today as the default of a day.
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("id:workspace-surface >> text:Analysis for", 5*time.Second)
	app.Press("id:nav-settings")
	fixture.SelectSettingsSection(app, "prompts")
	app.WaitFor("id:settings-prompt-new", 5*time.Second)
	app.Press("id:settings-prompt-new")
	app.WaitFor("id:prompt-editor-name", 3*time.Second)
	app.Type("id:prompt-editor-name", "compare-shots")
	app.Type("id:prompt-editor-title", "Compare screenshots")
	app.Type("id:prompt-editor-body", "Compare {{shots}} with the design of {{day}}.")
	app.Press("id:prompt-editor-add-field")
	app.WaitFor("id:prompt-editor-field-name-0", 3*time.Second)
	app.Clear("id:prompt-editor-field-name-0")
	app.Type("id:prompt-editor-field-name-0", "shots")
	choose("prompt-editor-field-type-0", "Picture")
	app.Press("id:prompt-editor-add-field")
	app.WaitFor("id:prompt-editor-field-name-1", 3*time.Second)
	app.Clear("id:prompt-editor-field-name-1")
	app.Type("id:prompt-editor-field-name-1", "day")
	choose("prompt-editor-field-type-1", "Date")
	app.WaitFor("id:prompt-editor-field-default-1", 3*time.Second)
	choose("prompt-editor-field-default-1", "Today")
	if app.Exists("id:prompt-editor-field-default-0") {
		t.Fatal("a picture field has a default")
	}
	app.Settle()
	app.Screenshot("prompt-files/01-editor")
	app.Press("id:prompt-editor-save")
	app.WaitForGone("id:prompt-editor-dialog", 3*time.Second)
	p, _ := saved()
	if len(p.Fields) != 2 || p.Fields[0].Type != protocol.PromptFieldImage || p.Fields[1].Type != protocol.PromptFieldDate || p.Fields[1].Default != protocol.PromptDateToday {
		t.Fatalf("saved %+v", p)
	}

	// 2. The form takes a picked and a pasted picture and starts with today, and the message carries both.
	app.Press("id:btn-settings-back")
	app.WaitFor("id:session-composer-input", 5*time.Second)
	app.Type("id:session-composer", "/compare")
	app.WaitFor("text:/compare-shots", 5*time.Second)
	app.Press("text:/compare-shots")
	app.WaitFor("id:prompt-form-dialog", 3*time.Second)
	app.PickFiles = func(nsgotest.FilePick) []core.File {
		return []core.File{{Name: "before.png", Path: before}, {Name: "notes.txt", Path: filepath.Join(dir, "notes.txt")}}
	}
	app.Press("id:prompt-form-field-shots")
	app.WaitFor("id:prompt-form-dialog >> text:before.png", 5*time.Second)
	raw, err := os.ReadFile(after)
	if err != nil {
		t.Fatal(err)
	}
	second := "pasted.png"
	if fixture.Headless() {
		app.ClipboardImage = raw
		app.Press("id:prompt-form-field-shots-paste")
	} else { // The clipboard of a real computer is not for a test to change.
		second = "after.png"
		app.PickFiles = func(nsgotest.FilePick) []core.File { return []core.File{{Name: second, Path: after}} }
		app.Press("id:prompt-form-field-shots")
	}
	app.WaitFor("id:prompt-form-dialog >> text:"+second, 5*time.Second)
	today := time.Now().Format(time.DateOnly)
	app.WaitFor("id:prompt-form-field-day >> text:"+today, 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:prompt-form-submit") })
	app.Settle()
	app.Screenshot("prompt-files/02-form")
	app.Press("id:prompt-form-submit")
	app.WaitForGone("id:prompt-form-dialog", 3*time.Second)
	composer := func() string { return app.Find("id:session-composer-input").Text }
	app.WaitUntil(5*time.Second, func() bool { return strings.HasPrefix(composer(), "Compare ") })
	if got := composer(); !strings.HasSuffix(got, " with the design of "+today+".") || !strings.Contains(got, "-before.png, ") || !strings.Contains(got, "-"+second) {
		t.Fatalf("composer = %q", got)
	}
	app.WaitUntil(3*time.Second, func() bool { return len(app.Query("id:composer-picture")) == 2 })
	app.Settle()
	app.Screenshot("prompt-files/03-composer")

	// 3. A prompt leaves the host as a file, and a file of the same name replaces the prompt only after a question.
	app.Press("id:nav-settings")
	fixture.SelectSettingsSection(app, "prompts")
	app.WaitFor("id:settings-prompt-export-compare-shots", 5*time.Second)
	app.Settle()
	app.Screenshot("prompt-files/04-list")
	file := filepath.Join(dir, "compare-shots.md")
	app.SaveFile = func(nsgotest.FileSave) string { return file }
	app.Press("id:settings-prompt-export-compare-shots")
	app.WaitUntil(5*time.Second, func() bool { b, _ := os.ReadFile(file); return bytes.Contains(b, []byte("title: Compare screenshots")) })
	p.Title = "Changed since"
	if _, err := cl.UpsertPrompt(ctx, p); err != nil {
		t.Fatal(err)
	}
	app.PickFiles = func(nsgotest.FilePick) []core.File {
		return []core.File{{Name: filepath.Base(file), Path: file}}
	}
	app.Press("id:settings-prompt-import")
	app.WaitFor("id:prompt-import-dialog", 5*time.Second)
	app.Settle()
	app.Screenshot("prompt-files/05-replace")
	if p, _ := saved(); p.Title != "Changed since" {
		t.Fatal("the import did not wait for the answer")
	}
	app.Press("id:prompt-import-confirm")
	app.WaitUntil(5*time.Second, func() bool { p, _ := saved(); return p.Title == "Compare screenshots" && len(p.Fields) == 2 })
	if err := cl.DeletePrompt(ctx, "compare-shots"); err != nil {
		t.Fatal(err)
	}
	app.WaitForGone("id:settings-prompt-compare-shots", 5*time.Second)
	app.Press("id:settings-prompt-import")
	app.WaitFor("id:settings-prompt-compare-shots", 5*time.Second)
}
