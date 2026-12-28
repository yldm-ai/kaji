//go:build !js

package thread

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// thoughtOf opens the page of a thought on a host that translates it.
func thoughtOf(t *testing.T, automatic bool) (phoneScene, *recordingHost) {
	t.Helper()
	var shown *core.Signal[bool]
	s, host := startLive(t, []protocol.TimelineItem{{Type: protocol.TimelineReasoning, ID: "r1", Text: "Der Speicher wird geteilt."}}, pushed(func(cx *core.Scope, app *state.AppState) core.Node {
		shown = core.NewSignal(cx, false)
		return core.Show{When: shown.Get, Then: func(cx *core.Scope) core.Node { return outputPage(cx, app, "a:1") }}
	}))
	host.answer(protocol.MsgMetadataTranslateReq, protocol.MetadataTranslateResponse{Text: "The store is shared."})
	s.Post(func() {
		s.state.ServerInfo.Update(func(i protocol.ServerInfoPayload) protocol.ServerInfoPayload {
			i.Features.TranslateReplies = true
			i.Access = &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceWrite}}
			return i
		})
		s.state.TranslateReplies.Set(automatic)
		shown.Set(true)
	})
	s.WaitFor("id:thread-output", 3*time.Second)
	return s, host
}

const (
	thoughtBefore = "id:thread-output-text >> text:Der Speicher wird geteilt."
	thoughtAfter  = "id:thread-output-text >> text:The store is shared."
)

// TestPhoneTranslatesAThought translates what the model thought from the page that shows it, copies what shows, and goes back to the original.
func TestPhoneTranslatesAThought(t *testing.T) {
	s, _ := thoughtOf(t, false)
	s.WaitFor(thoughtBefore, 3*time.Second)
	s.Press("id:thread-output-translate")
	s.WaitFor(thoughtAfter, 5*time.Second)
	fitsPhone(t, s, 390)
	s.Press("id:thread-output-copy")
	if s.Clipboard != "The store is shared." {
		t.Errorf("copied %q", s.Clipboard)
	}
	if s.Exists("id:thread-output-translate") {
		t.Error("a translated thought offers its translation")
	}
	s.Press("id:reply-translation-toggle")
	s.WaitFor(thoughtBefore, 3*time.Second)
}

// TestPhoneTranslatesAnOpenedThought has the setting on: a thought shows translated when it is opened, without a press.
func TestPhoneTranslatesAnOpenedThought(t *testing.T) {
	s, _ := thoughtOf(t, true)
	s.WaitFor(thoughtAfter, 5*time.Second)
}
