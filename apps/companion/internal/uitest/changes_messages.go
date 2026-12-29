//go:build !js

package mobile

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MobileChangesMessages does on a phone what the desktop's conversation can do with one's own messages: change one, send it again, and draw on a picture before it goes out.
func MobileChangesMessages(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Login", InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "Explain the login flow"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	app := startPhoneOn(t, d, nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(core.IdiomPhone), nsgotest.DrawingRenderer(func(_ *core.Drawing, size core.Size, _ float64) (*image.RGBA, error) {
		return image.NewRGBA(image.Rect(0, 0, int(size.Width), int(size.Height))), nil
	}))
	app.WaitFor("id:tab-bar", 10*time.Second)
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:ws-row-"+res.Workspace.ID, 10*time.Second)
	app.Press("id:ws-row-" + res.Workspace.ID)
	const input, asked = "id:session-composer-input", "id:session-conversation >> id:user-message >> text:Explain the login flow"
	app.WaitFor(asked, 10*time.Second)
	idle := func() bool {
		s, err := cl.GetSession(ctx, res.Session.ID)
		return err == nil && s.Status == protocol.SessionStatusIdle
	}
	app.WaitUntil(20*time.Second, idle)

	// What was being written comes back when the change is left.
	app.Type(input, "And the cookie?")
	app.LongPress("id:user-message")
	app.WaitFor("id:message-edit", 3*time.Second)
	app.Press("id:message-edit")
	app.WaitFor("id:message-editing", 3*time.Second)
	if got := app.Find(input).Text; got != "Explain the login flow" {
		t.Fatalf("the composer changes %q", got)
	}
	app.WaitForGone("id:thread-message", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile-change/editing")
	app.Press("id:message-edit-cancel")
	app.WaitForGone("id:message-editing", 3*time.Second)
	if got := app.Find(input).Text; got != "And the cookie?" {
		t.Fatalf("after the change the composer has %q", got)
	}

	app.LongPress("id:user-message")
	app.WaitFor("id:message-edit", 3*time.Second)
	app.Press("id:message-edit")
	app.WaitFor("id:message-editing", 3*time.Second)
	app.Clear(input)
	app.Type(input, "Explain the logout flow")
	app.Press("id:composer-send")
	app.WaitFor("id:session-conversation >> id:user-message >> text:Explain the logout flow", 15*time.Second)
	app.WaitForGone(asked, 5*time.Second)
	app.WaitUntil(20*time.Second, idle)

	// Sending the last message again needs no question, as nothing of the user's comes after it.
	prompt := func() time.Time {
		list, err := cl.ListTimelinePrompts(ctx, res.Session.ID)
		if err != nil || len(list.Prompts) != 1 {
			return time.Time{}
		}
		return list.Prompts[0].Timestamp
	}
	sent := prompt()
	if sent.IsZero() {
		t.Fatal("the host does not have the changed message alone")
	}
	app.LongPress("id:user-message")
	app.WaitFor("id:message-resend", 3*time.Second)
	app.Press("id:message-resend")
	app.WaitUntil(20*time.Second, func() bool { return prompt().After(sent) })
	app.WaitUntil(20*time.Second, func() bool {
		rows := app.Query("id:session-conversation >> id:user-message")
		return len(rows) == 1 && app.Exists("id:session-conversation >> id:assistant-message")
	})
	app.WaitUntil(20*time.Second, idle)

	// What was being written before the change is back after it went out.
	if got := app.Find(input).Text; got != "And the cookie?" {
		t.Fatalf("after the changed message the composer has %q", got)
	}
	app.Clear(input)
	img := image.NewRGBA(image.Rect(0, 0, 900, 600))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{0xf4, 0xf5, 0xf7, 255}), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(60, 420, 360, 500), image.NewUniform(color.RGBA{0x25, 0x63, 0xeb, 255}), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	app.Paste(input, core.PasteEvent{Files: []core.PastedFile{{Name: "page.png", MIME: "image/png", Data: b.Bytes()}}})
	app.WaitFor("id:composer-picture", 10*time.Second)
	app.Press("id:composer-picture")
	app.WaitFor("id:picture-viewer >> id:lightbox-markup", 5*time.Second)
	app.Press("id:lightbox-markup")
	app.WaitFor("id:markup-picture", 10*time.Second)
	app.WaitForGone("id:picture-viewer", 3*time.Second)
	size := app.Find("id:markup-picture").Frame.Size
	if size.Width < 340 {
		t.Errorf("the picture is %v wide on a page of 390", size.Width)
	}
	app.Drag("id:markup-picture", core.Point{X: size.Width * .3, Y: size.Height * .3})
	app.Press("id:markup-note")
	app.PressAt("id:markup-picture", core.Point{X: size.Width * .2, Y: size.Height * .8})
	app.WaitFor("id:markup-note-text", 3*time.Second)
	app.Type("id:markup-note-text", "Make it red")
	app.Settle()
	app.Screenshot("mobile-change/markup")
	fits(t, app, 390, "id:markup-close", "id:markup-save", "id:markup-box", "id:markup-note")
	app.Press("id:markup-save")
	app.WaitForGone("id:markup-picture", 15*time.Second)
	app.WaitFor("id:composer-picture >> label:page-marked.png", 5*time.Second)
	if got := app.Find(input).Text; got != "page-marked.png:\n1. Make it red" {
		t.Fatalf("the composer has %q", got)
	}
	app.Settle()
	app.Screenshot("mobile-change/marked")
	// The end of the card takes it out.
	app.Press("id:composer-attachment")
	app.WaitForGone("id:composer-picture", 3*time.Second)
}
