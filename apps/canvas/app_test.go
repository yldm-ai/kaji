//go:build !js

package main

import (
	"github.com/yldm-ai/kaji/apps/canvas/internal/shell"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"testing"
	"time"
)

func TestMain(m *testing.M) { fixture.Main(m) }

func TestFocusedCanvas(t *testing.T) {
	a := focused.Start(t, shell.Client, false)
	const wait = 15 * time.Second
	one, two := a.First.ID, a.Second.ID
	a.WaitFor("id:canvas-add-"+one, wait)
	a.Press("id:canvas-add-" + one)
	a.Press("id:canvas-add-" + two)
	a.Press("id:canvas-link-" + one)
	a.Press("id:canvas-link-" + two)
	pass := "id:canvas-pass-" + one + "-" + two
	a.WaitUntil(wait, func() bool { return a.Enabled(pass) })
	a.Press("id:zoom-out")
	a.Press("id:canvas-reset")
	a.Screenshot("canvas")
	a.Press(pass)
	a.WaitFor("id:session-composer-input", wait)
	a.WaitUntil(wait, func() bool { return a.Find("id:session-composer-input").Text != "" })
	a.Press("id:focus-back")
	a.WaitFor(pass, wait)
	a.Press("id:canvas-remove-" + two)
	a.WaitForGone(pass, wait)
}
