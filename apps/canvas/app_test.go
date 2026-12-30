//go:build !js

package main

import (
	"github.com/yldm-ai/kaji/apps/canvas/internal/shell"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) { fixture.Main(m) }

func TestFocusedCanvas(t *testing.T) {
	a := focused.Start(t, shell.Client, false)
	checkHandoff(t, a, a.First.ID, a.Second.ID, "")
}

func TestLiveCanvasHandoff(t *testing.T) {
	a := focused.Live(t, shell.Client)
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
	}
	a.Press(pass)
	a.WaitFor("id:session-composer-input", wait)
	a.WaitUntil(wait, func() bool {
		draft := a.Find("id:session-composer-input").Text
		return draft != "" && strings.Contains(draft, expected)
	})
	a.Press("id:focus-back")
	a.WaitFor(pass, wait)
	a.Press("id:canvas-remove-" + two)
	a.WaitForGone(pass, wait)
}
