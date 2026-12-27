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

	// The list keeps a session of an offline host, and the inbox leaves it out.
	b.c.mu.Lock()
	b.h.online = false
	b.c.mu.Unlock()
	if digest = b.c.digest(t.Context()); len(digest.NeedsInput) != 1 || digest.Inbox.NeedsInput != 0 {
		t.Errorf("offline: %d need input, inbox %+v", len(digest.NeedsInput), digest.Inbox)
	}
}
