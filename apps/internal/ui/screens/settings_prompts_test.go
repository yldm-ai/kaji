//go:build !js

package screens

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPromptFilesAreImportedInTheBrowser picks prompt files that name no path, one of them too large.
func TestPromptFilesAreImportedInTheBrowser(t *testing.T) {
	r := fakehost.Start(t, nil, settingsPrompts)
	web := func(name, text string) core.File {
		return core.File{Name: name, Size: int64(len(text)), Opener: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(text)), nil }}
	}
	pick := []core.File{web("deploy.md", "Deploy the shop."), web("triage.md", "Sort the issues.")}
	r.PickFiles = func(nsgotest.FilePick) []core.File { return pick }
	r.WaitFor("id:settings-prompt-import", 5*time.Second)
	r.Press("id:settings-prompt-import")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgPromptImportReq)) == 1 })
	var req protocol.PromptImportRequest
	if err := json.Unmarshal(r.Host.Got(protocol.MsgPromptImportReq)[0], &req); err != nil {
		t.Fatal(err)
	}
	if len(req.Files) != 2 || req.Files[0] != (protocol.PromptFile{Name: "deploy.md", Content: "Deploy the shop."}) || req.Files[1].Name != "triage.md" {
		t.Fatalf("imported %+v", req.Files)
	}

	pick = []core.File{web("large.md", strings.Repeat("a", protocol.PromptFileMaxBytes+1))}
	r.Press("id:settings-prompt-import")
	r.WaitFor("text:/large.md/", 5*time.Second)
	if n := len(r.Host.Got(protocol.MsgPromptImportReq)); n != 1 {
		t.Errorf("a file that is too large was sent: %d imports", n)
	}
}
