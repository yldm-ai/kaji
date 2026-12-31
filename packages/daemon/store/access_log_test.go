//go:build !js

package store

import (
	"fmt"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAccessLogKeepsTheNewest(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	add := func(principal, session string) {
		t.Helper()
		if err := st.AddAccessLog(protocol.AccessLogEntry{Action: protocol.AccessDenied, By: protocol.AccessActor{PrincipalID: principal}, SessionID: session, Subject: principal + session}); err != nil {
			t.Fatal(err)
		}
	}
	list := func(req protocol.AccessLogRequest) []protocol.AccessLogEntry {
		t.Helper()
		out, err := st.ListAccessLog(req)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := list(protocol.AccessLogRequest{}); got == nil || len(got) != 0 {
		t.Fatalf("empty log: %#v", got)
	}
	for i := range 6 {
		add(fmt.Sprintf("p%d", i%2), fmt.Sprintf("s%d", i%3))
	}
	if got := list(protocol.AccessLogRequest{PrincipalID: "p1", SessionID: "s0"}); len(got) != 1 || got[0].ID != 4 || got[0].Subject != "p1s0" {
		t.Fatalf("filtered: %+v", got)
	}
	if got := list(protocol.AccessLogRequest{Before: 4, Limit: 2}); len(got) != 2 || got[0].ID != 3 || got[1].ID != 2 {
		t.Fatalf("page: %+v", got)
	}
	// As if the log were full: the next entry takes the place of the oldest.
	if _, err := st.db.Exec(`UPDATE sqlite_sequence SET seq = ? WHERE name = 'access_log'`, accessLogKept+2); err != nil {
		t.Fatal(err)
	}
	add("p0", "s0")
	if got := list(protocol.AccessLogRequest{}); len(got) != 4 || got[3].ID != 4 {
		t.Fatalf("after the limit: %+v", got)
	}
}
