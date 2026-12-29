//go:build !js

package modals

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestThePromptEditorKeepsItsTextOnAnotherComputer types into the editor, goes to another computer and saves there, then goes back and saves again.
func TestThePromptEditorKeepsItsTextOnAnotherComputer(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgPromptUpsertReq, func(raw json.RawMessage) (any, string) {
			var req protocol.PromptUpsertRequest
			_ = json.Unmarshal(raw, &req)
			return protocol.PromptUpsertResponse{Prompt: req.Prompt}, ""
		})
	}, promptEditorDialog, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	home := r.State.ActiveHostID.GetUntracked()
	visit := func(id string) {
		r.Post(func() { r.State.ActiveHostID.Set(id) })
		r.Settle()
	}
	r.Post(func() {
		r.State.Prompts.OpenEditor(protocol.SavedPrompt{Name: "deploy", Title: "Deploy", Body: "Deploy the shop."})
	})
	r.WaitFor("id:prompt-editor-body", 3*time.Second)
	r.Type("id:prompt-editor-body", " And the docs.")
	r.Settle()
	typed := r.Find("id:prompt-editor-body").Text

	visit("second")
	r.Press("id:prompt-editor-save")
	r.WaitFor("text:/Go back to that computer/", 5*time.Second)
	if n := len(r.Host.Got(protocol.MsgPromptUpsertReq)); n != 0 {
		t.Errorf("the other computer was sent %d prompts", n)
	}
	if got := r.Find("id:prompt-editor-body").Text; got != typed {
		t.Errorf("the editor has %q, before %q", got, typed)
	}

	visit(home)
	if r.Exists("text:/Go back to that computer/") {
		t.Error("back on its computer the editor still sends the user there")
	}
	r.Press("id:prompt-editor-save")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgPromptUpsertReq)) == 1 })
	var req protocol.PromptUpsertRequest
	if err := json.Unmarshal(r.Host.Got(protocol.MsgPromptUpsertReq)[0], &req); err != nil || req.Prompt.Body != typed {
		t.Errorf("saved %q, want %q (%v)", req.Prompt.Body, typed, err)
	}
	r.WaitUntil(5*time.Second, func() bool { return r.State.Prompts.Editor.GetUntracked() == nil })
}
