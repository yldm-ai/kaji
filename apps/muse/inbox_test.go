//go:build !js

package main

import (
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/apps/muse/internal/shell"
	"github.com/yldm-ai/kaji/packages/protocol"
	"testing"
	"time"
)

func TestFocusedInbox(t *testing.T) {
	a := focused.Start(t, shell.Client, "inbox", true)
	const wait = 15 * time.Second
	a.WaitFor("id:inbox-needs-input", wait)
	a.Press("id:inbox-needs-input")
	a.WaitFor("id:tool-page-inbox >> text:/^Release checks$/", wait)
	a.Screenshot("inbox")
	a.Press("id:tool-page-inbox >> text:/^Release checks$/")
	a.WaitFor("id:perm-allow-once", wait)
	a.Press("id:focus-settings")
	a.WaitFor("id:btn-settings-back", wait)
	a.Press("id:btn-settings-back")
	a.WaitFor("id:perm-allow-once", wait)
	a.Advance(state.CardGuard)
	if a.Exists("id:compact-explorer-sheet") {
		t.Fatal("the file sheet covers the permission request")
	}
	a.Press("id:perm-allow-once")
	a.WaitForGone("id:permission-card", wait)
	a.Press("id:focus-back")
	a.WaitForGone("id:tool-page-inbox >> text:/^Release checks$/", wait)
}

func TestLiveFailedSession(t *testing.T) {
	a := focused.Live(t, shell.Client, "inbox")
	const title = "Check release metadata"
	session, err := a.Client.CreateSession(t.Context(), protocol.CreateSessionRequest{WorkspaceID: a.Workspace.ID, Cwd: a.Workspace.Cwd, Config: protocol.SessionConfig{Title: title, Provider: "codex", Model: "kaji-acceptance-unavailable-model"}, Prompt: "Reply only OK. Do not use tools."})
	if err != nil {
		t.Fatal(err)
	}
	a.WaitUntil(90*time.Second, func() bool {
		s, err := a.Client.GetSession(t.Context(), session.ID)
		return err == nil && s.LastError != ""
	})
	const wait = 30 * time.Second
	a.WaitFor("id:inbox-failed", wait)
	a.Press("id:inbox-failed")
	a.WaitFor("text:"+title, wait)
	a.Press("text:" + title)
	a.WaitFor("id:session-composer", wait)
	a.Press("id:focus-back")
	a.WaitFor("text:"+title, wait)
}

func TestInboxKeepsSearchAcrossChatAndTeam(t *testing.T) {
	a := focused.Start(t, shell.Client, "inbox", true)
	const wait = 10 * time.Second
	a.WaitFor("id:tool-page-inbox >> text:/^Release checks$/", wait)
	a.Press("id:inbox-needs-input")
	a.Type("id:focus-search", "release")
	a.Press("id:tool-page-inbox >> text:/^Release checks$/")
	a.WaitFor("id:perm-allow-once", wait)
	a.Press("id:focus-back")
	a.WaitFor("id:inbox-refresh", wait)
	focused.Open(a.App, "chat")
	focused.Open(a.App, "inbox")
	a.WaitFor("id:tool-page-inbox >> text:/^Release checks$/", wait)
	if got := a.Find("id:focus-search").Text; got != "release" {
		t.Fatalf("search after returning = %q", got)
	}
	a.Type("id:focus-search", "x")
	a.WaitFor("id:inbox-needs-input >> text:Requests   0", wait)
	a.WaitForGone("id:tool-page-inbox >> text:/^Release checks$/", wait)
	a.Press("id:inbox-reset")
	a.WaitFor("id:tool-page-inbox >> text:/^Release checks$/", wait)
	if a.Find("id:focus-search").Text != "" {
		t.Fatal("reset kept the search")
	}
}
