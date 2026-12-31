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
	b.c.mu.Lock()
	asked := b.h.sessions["asks"]
	asked.Requests = []protocol.ControlNeed{{RequestID: "q", SessionNeed: protocol.SessionNeed{Kind: protocol.NeedInput, Since: since}}}
	b.h.sessions["asks"] = asked
	b.c.mu.Unlock()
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

func TestControlDigestOmitsNeedsInputWithoutSomethingToAnswer(t *testing.T) {
	b := newFilterBench(t, "[host.offline]")
	since := time.Now().Add(-time.Minute)
	b.state("ghost", protocol.HookStateNeedsInput, &since)

	if got := b.c.digest(t.Context()).NeedsInput; len(got) != 0 {
		t.Fatalf("digest has stale needs-input session: %+v", got)
	}

	needSince := time.Now().Add(-time.Minute).UTC()
	b.c.mu.Lock()
	s := b.h.sessions["ghost"]
	s.Progress = &protocol.SessionProgress{Needs: []protocol.SessionNeed{{Kind: protocol.NeedInput, Text: "reply", Since: needSince}}}
	b.h.sessions["ghost"] = s
	b.c.mu.Unlock()
	if got := b.c.digest(t.Context()).NeedsInput; len(got) != 1 || len(got[0].Needs) != 1 || got[0].Needs[0].Text != "reply" {
		t.Fatalf("digest lost a plain reply need: %+v", got)
	}
}
