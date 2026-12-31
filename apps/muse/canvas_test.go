//go:build !js

package main

import (
	"github.com/yldm-ai/kaji/apps/muse/internal/shell"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFocusedCanvas(t *testing.T) {
	a := focused.Start(t, shell.Client, "canvas", false)
	checkHandoff(t, a, a.First.ID, a.Second.ID, "")
}

func TestLiveCanvasHandoff(t *testing.T) {
	a := focused.Live(t, shell.Client, "canvas")
	prompt, answer := a.FileChallenge(t)
	src := a.StartTask(t, "Read release ID", prompt)
	dst := a.StartTask(t, "Draft release announcement", "Reply only Ready for ID. Do not use tools.")
	a.WaitForReply(t, answer)
	a.WaitForReply(t, "Ready for ID")
	checkHandoff(t, a, src.ID, dst.ID, answer)
}

func checkHandoff(t *testing.T, a *focused.Team, one, two, expected string) {
	t.Helper()
	const wait = 30 * time.Second
	a.WaitFor("id:canvas-add-"+one, wait)
	a.WaitFor("id:canvas-add-"+two, wait)
	a.Press("id:canvas-add-" + one)
	a.Press("id:canvas-add-" + two)
	a.Press("id:canvas-link-" + one)
	a.Press("id:canvas-link-" + two)
	pass := "id:canvas-pass-" + one + "-" + two
	a.WaitUntil(wait, func() bool { return a.Enabled(pass) })
	a.Press("id:zoom-out")
	a.Press("id:canvas-reset")
	if expected == "" {
		a.Screenshot("canvas")
		if _, err := a.Client.ArchiveSession(t.Context(), two, true); err != nil {
			t.Fatal(err)
		}
		a.WaitForGone("id:canvas-add-"+two, wait)
		a.Settle()
		a.Screenshot("archived")
		if a.Exists(pass) {
			t.Error("an archived session still offers a handoff")
		}
		if _, err := a.Client.ArchiveSession(t.Context(), two, false); err != nil {
			t.Fatal(err)
		}
		a.WaitFor(pass, wait)
	}
	page, err := a.Client.FetchTimeline(t.Context(), protocol.FetchTimelineRequest{SessionID: one, Direction: protocol.TimelineDirectionTail, Limit: protocol.DefaultTimelinePageSize, WholeTurns: true})
	if err != nil {
		t.Fatal(err)
	}
	answer := state.SideChatAnswer(page.Rows)
	if expected == "" && len([]rune(answer)) <= protocol.PreviewMaxRunes || answer == "" || !strings.Contains(answer, expected) {
		t.Fatalf("unexpected source reply (%d bytes)", len(answer))
	}
	const unsent = "Review before sharing"
	a.Press("id:canvas-open-" + two)
	a.WaitFor("id:session-composer-input", wait)
	a.Type("id:session-composer", unsent)
	a.Press("id:focus-back")
	for range 2 {
		a.WaitFor(pass, wait)
		a.Press(pass)
		a.WaitFor("id:session-composer-input", wait)
		a.WaitUntil(wait, func() bool {
			draft := a.Find("id:session-composer-input").Text
			return strings.Count(draft, answer) == 1 && strings.Count(draft, unsent) == 1
		})
		a.Press("id:focus-back")
	}
	a.WaitFor(pass, wait)
	a.Press("id:canvas-remove-" + two)
	a.WaitForGone(pass, wait)
	a.Press("id:zoom-out")
	a.Press("id:canvas-undo")
	a.WaitFor(pass, wait)
	a.WaitFor("text:90%", wait)
	a.Press("id:canvas-redo")
	a.WaitForGone(pass, wait)
	a.Press("id:canvas-undo")
	a.WaitFor(pass, wait)
	a.Press("id:canvas-unlink-" + one + "-" + two)
	a.WaitForGone(pass, wait)
	if a.Enabled("id:canvas-redo") || !a.Exists("id:canvas-node-"+two) {
		t.Fatal("a new edit kept the abandoned redo or removed the destination")
	}
}
