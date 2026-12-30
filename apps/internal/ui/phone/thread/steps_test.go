//go:build !js

package thread

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneStepShowsItsEdit opens the page of an edit on a phone.
func TestPhoneStepShowsItsEdit(t *testing.T) {
	items := []protocol.TimelineItem{{Type: protocol.TimelineToolCall, ToolName: "Edit", CallID: "e", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "a.go", OldString: "one\ntwo\n", NewString: "one\n2\n", Output: "Updated a.go"}}}
	s := startPhone(t, core.Environment{Locale: "en", FontScale: 1}, core.Size{Width: 390, Height: 700}, items, func(cx *core.Scope, app *state.AppState) core.Node {
		return outputPage(cx, app, "a:1")
	})
	s.WaitFor("id:thread-output-text >> id:thread-output-diff", 3*time.Second)
	s.WaitFor("id:thread-output-text >> text:Updated a.go", 3*time.Second)
	if v := s.Find("id:thread-output-diff"); v.Frame.Size.Height < 40 || v.Frame.Size.Width < 300 {
		t.Errorf("the diff takes %v", v.Frame.Size)
	}
}

// TestPhoneStepFollowsItsCall keeps the page of a running command open while the command writes and ends.
func TestPhoneStepFollowsItsCall(t *testing.T) {
	call := func(output string, status protocol.ToolCallStatus) protocol.TimelineItem {
		return protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", CallID: "b", ToolStatus: status, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./...", Output: output}}
	}
	s := startPhone(t, core.Environment{Locale: "en", FontScale: 1}, core.Size{Width: 390, Height: 700}, []protocol.TimelineItem{call("compiling", protocol.ToolCallRunning)}, func(cx *core.Scope, app *state.AppState) core.Node {
		return outputPage(cx, app, "a:1")
	})
	const page = "id:thread-output-text >> "
	s.WaitFor(page+"text:/compiling/", 3*time.Second)
	s.Post(func() {
		// As a streamed row does, in place.
		timeline := s.state.TimelineSignal("a")
		rows := timeline.GetUntracked()
		rows[0].Item = call("all tests passed", protocol.ToolCallCompleted)
		timeline.Set(rows)
	})
	s.WaitFor(page+"text:/all tests passed/", 3*time.Second)
}

func TestChunksOfAgreesWithSplitAndJoin(t *testing.T) {
	refChunks := func(s string, n int) []string {
		all := strings.Split(s, "\n")
		var out []string
		for len(all) > n {
			out, all = append(out, strings.Join(all[:n], "\n")), all[n:]
		}
		return append(out, strings.Join(all, "\n"))
	}
	for _, s := range []string{"", "one", "a\nb", "a\nb\nc\nd\ne", "a\nb\nc\nd\n", strings.Repeat("line\n", 15)} {
		for _, n := range []int{1, 2, 3, 5, 12} {
			gotC, wantC := chunksOf(s, n), refChunks(s, n)
			if len(gotC) != len(wantC) {
				t.Fatalf("chunksOf(%q, %d) len=%d, want %d", s, n, len(gotC), len(wantC))
			}
			for i := range gotC {
				if gotC[i] != wantC[i] {
					t.Errorf("chunksOf(%q, %d)[%d] = %q, want %q", s, n, i, gotC[i], wantC[i])
				}
			}
		}
	}
}
