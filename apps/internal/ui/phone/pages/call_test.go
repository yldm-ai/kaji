//go:build (darwin && !ios) || windows || (linux && !android)

package pages

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestCallPageKeepsItsKeysInReach shows a call upright, on its side and with a request, where the keys stay on the screen, and as a bar, which leaves the page under it in use.
func TestCallPageKeepsItsKeysInReach(t *testing.T) {
	r := startBotPhone(t, func(cx *core.Scope, s *state.AppState) core.Node {
		return core.Group{PhoneCall(cx, s), lunaPage(cx, s)}
	})
	ag := protocol.SessionSnapshot{ID: "home", Title: "Luna (@luna)", Provider: "codex", Status: protocol.SessionStatusRunning}
	r.Post(func() {
		r.s.Bots.Bots.Set([]protocol.Bot{{ID: "luna", Name: "Luna", Provider: "codex", HomeSessionID: "home"}})
		r.s.Sessions.Set([]protocol.SessionSnapshot{ag})
		r.s.Call.SessionID.Set("home")
		r.s.Call.Caption.Set("I looked at the calendar. Tomorrow is free until eleven, so the review fits before the call with Kyoto.")
	})
	reach := func(name string) {
		t.Helper()
		r.WaitFor("id:call-page >> text:Luna", 5*time.Second)
		r.Settle()
		r.Screenshot("call/" + name)
		page := r.Find("id:call-page").WindowFrame()
		for _, id := range []string{"id:call-shrink", "id:call-speaker", "id:call-mic", "id:call-hang-up"} {
			if f := r.Find(id).WindowFrame(); f.Origin.X < 0 || f.Origin.Y < 0 || f.Origin.X+f.Size.Width > page.Size.Width || f.Origin.Y+f.Size.Height > page.Origin.Y+page.Size.Height {
				t.Errorf("%s: %s is at %+v on a page of %+v", name, id, f, page)
			}
		}
	}
	reach("upright")

	ag.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "p", SessionID: "home", ToolName: "Bash", Title: "Publish package", Command: "npm publish --access public", CreatedAt: time.Now()}}
	r.Post(func() { r.s.Sessions.Set([]protocol.SessionSnapshot{ag}) })
	r.WaitFor("id:call-perm-allow", 5*time.Second)
	reach("request")

	ag.PendingPermissions = nil
	r.Post(func() { r.s.Sessions.Set([]protocol.SessionSnapshot{ag}) })
	r.Resize(844, 390)
	reach("side")
	if words, keys := r.Find("id:call-caption").WindowFrame(), r.Find("id:call-mic").WindowFrame(); words.Origin.Y+words.Size.Height > keys.Origin.Y {
		t.Errorf("on its side the words at %+v run under the keys at %+v", words, keys)
	}
	r.Resize(390, 844)

	r.Press("id:call-shrink")
	r.WaitFor("id:call-bar", 5*time.Second)
	r.WaitForGone("id:call-page", 5*time.Second)
	r.Settle()
	r.Screenshot("call/bar")
	r.Resize(320, 568)
	r.Settle()
	back := r.Find("id:call-return").WindowFrame()
	mic := r.Find("id:call-bar-mic").WindowFrame()
	end := r.Find("id:call-bar-hang-up").WindowFrame()
	if back.Origin.X < 0 || back.Size.Width < 44 || back.Origin.X+back.Size.Width > mic.Origin.X || mic.Origin.X+mic.Size.Width > end.Origin.X || end.Origin.X+end.Size.Width > 320 || mic.Size.Width < 44 || mic.Size.Height < 44 || end.Size.Width < 44 || end.Size.Height < 44 {
		t.Errorf("narrow call bar: return %+v, mic %+v, hang up %+v", back, mic, end)
	}
	r.Resize(390, 844)
	r.Settle()
	r.Type("id:bot-chat-input", "Under the bar")
	r.Press("id:call-return")
	r.WaitFor("id:call-page", 5*time.Second)
}
