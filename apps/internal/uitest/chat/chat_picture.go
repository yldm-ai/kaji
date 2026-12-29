//go:build !js

package chat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
)

// ConversationPicture chooses messages of a conversation in its menu and saves and copies them as a picture.
func ConversationPicture(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("saving opens the system's dialog")
	}
	app, d := fixture.StartTestApp(t, 1280, 820, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, HasWebView: true, WebViewCapabilities: core.WebViewCapabilities{FilterNavigation: true, RestrictSubresources: true}}))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	res := seedLongConversation(t, d, 30)
	app.WaitFor("id:ws-row-"+res.Workspace.ID, 5*time.Second)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("text:Follow-up 30") })

	const page = "id:chat-picture-page"
	app.Press("id:chat-more")
	app.Press("id:chat-more-save")
	app.Press("id:save-conversation-picture")
	app.WaitFor(page, 10*time.Second)
	html := func() string { return app.FindMounted(page).Web.Source.HTML }
	// The last question and its answer are chosen, and turns the chat has not loaded are there to choose.
	if got := html(); !strings.Contains(got, "Follow-up 30") || strings.Contains(got, "Follow-up 29") {
		t.Fatalf("the picture starts with %.1500q", got)
	}
	if app.Enabled("id:chat-picture-save") {
		t.Fatal("the picture can be saved before its page is loaded")
	}
	app.Press("id:chat-picture-all")
	app.WaitUntil(5*time.Second, func() bool { return strings.Contains(html(), "Follow-up 01") })
	app.Press("id:chat-picture-all")
	app.WaitUntil(5*time.Second, func() bool { return !strings.Contains(html(), "Follow-up") })
	app.Press("id:chat-picture-messages >> role:checkbox >> nth=0")
	app.Navigate(page, core.WebNavigation{URL: "about:blank"})
	app.Settle()

	var full bool
	app.SnapshotWeb = func(_ *nsgotest.View, opts core.WebSnapshot) ([]byte, error) {
		full = opts.FullPage
		return []byte("\x89PNG picture"), nil
	}
	saved := filepath.Join(t.TempDir(), "saved.png")
	app.SaveFile = func(nsgotest.FileSave) string { return saved }
	app.Press("id:chat-picture-save")
	app.WaitFor("text:/^Saved .+\\.png$/", 10*time.Second)
	if got, err := os.ReadFile(saved); err != nil || string(got) != "\x89PNG picture" || !full {
		t.Fatalf("saved %q, whole page %v: %v", got, full, err)
	}
	app.Press("id:chat-picture-copy")
	app.WaitUntil(5*time.Second, func() bool { return string(app.ClipboardImage) == "\x89PNG picture" })
}
