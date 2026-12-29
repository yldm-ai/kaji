//go:build !js

package pages

import (
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone/navigation"
	orderui "github.com/yldm-ai/kaji/apps/companion/internal/phone/orders"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A phone ends an app that is not in front whenever it likes. What was written for the company and not sent is on the page again afterwards, for the same person.
func TestComposeOpensWithWhatWasNotSent(t *testing.T) {
	const text = "Plan the summer sale"
	staff := []protocol.StudioEmployee{{ID: "ken", Name: "Ken", Room: "engineering"}}
	for _, to := range []string{"staff-ken", orderui.WorkAll} {
		t.Run(to, func(t *testing.T) {
			storage := map[string]string{}
			open := func() *phoneHostRig {
				r := startPhoneHost(t, nil, func(h *phoneHost) { h.always(protocol.MsgStudioStaffReq, staff) }, PhoneCompose, nsgotest.Storage(maps.Clone(storage)))
				r.WaitUntil(5*time.Second, func() bool { return len(r.s.Shell.Studio.GetUntracked().Staff.GetUntracked()) == 1 })
				navigation.Of(r.s.Shell).OpenCompose(navigation.ComposeTarget{})
				r.Settle()
				return r
			}
			keep := func(r *phoneHostRig) {
				for _, key := range []string{"kaji.composerDrafts", "kaji.phone.unsent." + r.s.ActiveHostID.GetUntracked()} {
					storage[key], _ = r.Storage().GetItem(key)
				}
			}
			r := open()
			r.Press("id:compose-to-" + to)
			r.Settle()
			r.Type("id:home-dispatch-input", text)
			r.WaitUntil(5*time.Second, func() bool {
				keep(r)
				return strings.Contains(storage["kaji.composerDrafts"], text)
			})

			r = open()
			if !r.Find("id:compose-to-" + to).Props.Selected {
				t.Fatalf("the page is for %v, want %s", r.composeLine(), to)
			}
			if got := r.Find("id:home-dispatch-input").Text; got != text {
				t.Fatalf("the page reads %q, want %q", got, text)
			}
			r.Clear("id:home-dispatch-input")
			r.WaitUntil(5*time.Second, func() bool {
				keep(r)
				return !strings.Contains(storage["kaji.composerDrafts"], text)
			})
			r = open()
			if r.Find("id:compose-to-"+to).Props.Selected || r.Find("id:home-dispatch-input").Text != "" {
				t.Fatal("the page goes on with a text that was taken away")
			}
		})
	}
}
