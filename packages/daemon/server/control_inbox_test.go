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

// A session in needs_input without a request is a leftover on a host that says what its sessions ask, and nothing in the digest counts it. One that said what it needs is blocked. On an older host, which cannot say it, somebody has to answer.
func TestControlDigestLeavesOutAWaitWithNothingToAnswer(t *testing.T) {
	b := newFilterBench(t, "[session.question]")
	since := time.Now().Add(-time.Minute).UTC()
	need := protocol.SessionNeed{Kind: protocol.NeedInput, Text: "reply", Since: since}
	for _, c := range []struct {
		what     string
		reports  bool
		requests []protocol.ControlNeed
		progress *protocol.SessionProgress
		want     int
		blocked  int
	}{
		{"nothing to answer", true, nil, nil, 0, 0},
		{"an open request", true, []protocol.ControlNeed{{RequestID: "q", SessionNeed: need}}, nil, 1, 0},
		{"a reported need", true, nil, &protocol.SessionProgress{Needs: []protocol.SessionNeed{need}}, 0, 1},
		{"a host too old to say what is asked", false, nil, nil, 1, 0},
	} {
		b.c.mu.Lock()
		b.h.reportsProgress = c.reports
		clear(b.h.sessions)
		b.c.mu.Unlock()
		s := protocol.ControlSession{HookSession: protocol.HookSession{ID: "a"}, State: protocol.HookStateNeedsInput, NeedsInputSince: &since, Requests: c.requests, Progress: c.progress}
		b.host(protocol.HookEvent{Type: protocol.HookSessionState, Session: &s.HookSession, State: s.State, NeedsInputSince: &since, Needs: s.AllNeeds(), Progress: c.progress})
		check := func(from string) {
			t.Helper()
			digest, status := b.c.digest(t.Context()), b.c.status(t.Context())
			got := [4]int{len(digest.NeedsInput), len(status.NeedsInput), digest.Inbox.NeedsInput, 0}
			blocked := [3]int{len(digest.Blocked), len(status.Blocked), 0}
			for _, h := range digest.Hosts {
				got[3] += h.Sessions[protocol.HookStateNeedsInput]
				blocked[2] += h.Sessions[protocol.HookStateBlocked]
			}
			if want := [3]int{c.blocked, c.blocked, c.blocked}; blocked != want {
				t.Errorf("%s, by %s: digest, status and hosts have %v blocked, want %v", c.what, from, blocked, want)
			}
			if want := [4]int{c.want, c.want, c.want, c.want}; got != want {
				t.Errorf("%s, by %s: digest, status, inbox and hosts have %v, want %v", c.what, from, got, want)
			}
		}
		check("an event")
		// A new link brings the state itself.
		b.c.watching(b.h, b.h.cli, protocol.ControlWatchResponse{Epoch: "one", Sequence: b.seq, Resumed: true, Sessions: []protocol.ControlSession{s}, Progress: c.reports})
		check("a watch")
	}
}

func TestControlBlockedListKeepsBlockedStateWithoutTimestamp(t *testing.T) {
	b := newFilterBench(t, "[session.question]")
	b.c.mu.Lock()
	b.h.sessions["se-877ac84c"] = protocol.ControlSession{
		HookSession: protocol.HookSession{ID: "se-877ac84c"},
		State:       protocol.HookStateBlocked,
	}
	b.c.mu.Unlock()

	blocked := b.c.asksLocked(protocol.HookStateBlocked, time.Now().UTC())
	if len(blocked) != 1 || blocked[0].Session.ID != "se-877ac84c" {
		t.Fatalf("blocked = %+v, want the blocked session", blocked)
	}
}
