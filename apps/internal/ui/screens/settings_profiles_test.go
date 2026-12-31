//go:build !js

package screens

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestProfileModeBelongsToItsAgent chooses an agent with a default mode and then one without.
func TestProfileModeBelongsToItsAgent(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgProfileSaveReq, protocol.SessionProfile{ID: "new"})
	}, settingsProfilesAndSkills)
	r.WaitFor("id:profile-name-input", 5*time.Second)
	r.State.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "claude", Label: "Claude", Enabled: true, DefaultModeID: "acceptEdits"}, {Provider: "gemini", Label: "Gemini", Enabled: true}})
	r.Settle()
	r.Type("id:profile-name-input", "Reader")
	for _, agent := range []string{"Claude", "Gemini"} {
		r.Press("id:profile-provider-select")
		r.WaitFor("text:"+agent, 3*time.Second)
		r.Press("text:" + agent)
		r.Settle()
	}
	r.Press("id:profile-save")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgProfileSaveReq)) == 1 })
	var got protocol.SessionProfile
	if err := json.Unmarshal(r.Host.Got(protocol.MsgProfileSaveReq)[0], &got); err != nil {
		t.Fatal(err)
	}
	if got.Provider != "gemini" || got.Mode != "" {
		t.Errorf("a profile for %q was saved with the mode %q", got.Provider, got.Mode)
	}
}
