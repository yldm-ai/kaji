//go:build !js

package server

import (
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The digest, the status and the page count the same inbox, which is not the list of sessions that need input.
func TestControlInboxIsTheSameEverywhere(t *testing.T) {
	b := newFilterBench(t, "[host.offline]")
	since := time.Now().Add(-time.Minute)
	b.state("asks", protocol.HookStateNeedsInput, &since)
	b.state("fails", protocol.HookStateFailed, nil)
	b.state("stopped", protocol.HookStateWaitingInput, nil)
	b.state("works", protocol.HookStateRunning, nil)
	at := time.Now().UTC()
	record := protocol.TaskRecord{ID: "tk-1", ServerID: "srv-h", SessionID: "works", Status: protocol.TaskRunning, CreatedAt: at, UpdatedAt: at, PullRequests: []protocol.TaskPullRequest{{Number: 1, State: "open", Checks: "failed"}}}
	if err := b.d.store.CopyTaskRecords("srv-h", []protocol.TaskRecord{record}, []int64{at.UnixMicro()}); err != nil {
		t.Fatal(err)
	}

	digest := b.c.digest(t.Context())
	page, err := b.d.pages.controlStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	in := digest.Inbox
	if in == nil || in.NeedsInput != 1 || len(digest.NeedsInput) != 1 || in.Reasons[protocol.InboxWait] != 2 || in.Reasons[protocol.InboxFailure] != 1 {
		t.Fatalf("digest: %d need input, inbox %+v", len(digest.NeedsInput), in)
	}
	if !reflect.DeepEqual(page.Inbox, in) || !reflect.DeepEqual(b.c.status(t.Context()).Inbox, in) {
		t.Errorf("the page has %+v, the digest %+v", page.Inbox, in)
	}

	// No answer reaches a session of an offline host, so both leave it out.
	b.c.mu.Lock()
	b.h.online = false
	b.c.mu.Unlock()
	if digest = b.c.digest(t.Context()); len(digest.NeedsInput) != 0 || digest.Inbox.NeedsInput != 0 {
		t.Errorf("offline: %d need input, inbox %+v", len(digest.NeedsInput), digest.Inbox)
	}
}

// A session in needs_input without a request is a leftover on a host that says what its sessions ask. On an older host, which cannot say it, somebody has to answer.
func TestControlDigestLeavesOutAWaitWithNothingToAnswer(t *testing.T) {
	b := newFilterBench(t, "[host.offline]")
	since := time.Now().Add(-time.Minute).UTC()
	b.state("a", protocol.HookStateNeedsInput, &since)
	waits := func(what string, reports bool, requests []protocol.ControlNeed, progress *protocol.SessionProgress, want int) {
		t.Helper()
		b.c.mu.Lock()
		b.h.reportsProgress = reports
		s := b.h.sessions["a"]
		s.Requests, s.Progress = requests, progress
		b.h.sessions["a"] = s
		b.c.mu.Unlock()
		if digest, status := b.c.digest(t.Context()).NeedsInput, b.c.status(t.Context()).NeedsInput; len(digest) != want || len(status) != want {
			t.Errorf("%s: digest %+v, status %+v, want %d", what, digest, status, want)
		}
	}
	need := protocol.SessionNeed{Kind: protocol.NeedInput, Text: "reply", Since: since}
	waits("nothing to answer", true, nil, nil, 0)
	waits("an open request", true, []protocol.ControlNeed{{RequestID: "q", SessionNeed: need}}, nil, 1)
	waits("a reported need", true, nil, &protocol.SessionProgress{Needs: []protocol.SessionNeed{need}}, 1)
	waits("a host too old to say what is asked", false, nil, nil, 1)
}
