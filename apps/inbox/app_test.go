//go:build !js

package main

import (
	"github.com/yldm-ai/kaji/apps/inbox/internal/shell"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"testing"
	"time"
)

func TestMain(m *testing.M) { fixture.Main(m) }

func TestFocusedInbox(t *testing.T) {
	a := focused.Start(t, shell.Client, true)
	const wait = 15 * time.Second
	a.WaitFor("id:inbox-needs-input", wait)
	a.Press("id:inbox-needs-input")
	a.WaitFor("text:Release checks", wait)
	a.Screenshot("inbox")
	a.Press("text:Release checks")
	a.WaitFor("id:perm-allow-once", wait)
	// The session history can replace the initial permission row on opening.
	a.Settle()
	a.Advance(2 * state.CardGuard)
	a.Press("id:perm-allow-once")
	a.WaitForGone("id:permission-card", wait)
	a.Press("id:focus-back")
	a.WaitForGone("text:Release checks", wait)
}
