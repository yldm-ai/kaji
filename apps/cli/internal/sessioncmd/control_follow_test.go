//go:build !js

package sessioncmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/eventhooks"
)

// writerFunc is an output that does something with each line.
type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

// A follower with more waiting than its reader takes goes on in the daemon's new build, which neither repeats nor loses an event.
func TestFollowGoesOnInANewBuild(t *testing.T) {
	last := followUpdate
	followUpdate = 0
	t.Cleanup(func() { followUpdate = last })
	path := filepath.Join(t.TempDir(), "events.jsonl")
	cursor := path + ".cursor"
	// The first start begins with what arrives from then on.
	f, err := eventhooks.OpenFollower(path, cursor)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	var lines strings.Builder
	for i := range 5 {
		fmt.Fprintf(&lines, "{\"ts\":1,\"body\":%q}\n", fmt.Sprintf(`{"id":"e%d","type":"session.failed","time":%q,"serverId":"b"}`, i, time.Now().UTC().Format(time.RFC3339Nano)))
	}
	if err := os.WriteFile(path, []byte(lines.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	var got []string
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	out := writerFunc(func(b []byte) (int, error) {
		got = append(got, string(b[len(`{"id":"`):len(`{"id":"e0`)]))
		if len(got) == 5 {
			cancel()
		}
		return len(b), nil
	})
	binary, err := followEvents(ctx, path, cursor, true, out, io.Discard, func() string {
		if len(got) == 2 {
			return "/new/kaji"
		}
		return ""
	})
	if binary != "/new/kaji" || err != nil || len(got) != 2 {
		t.Fatalf("binary %q, %v after %q", binary, err, got)
	}
	if binary, err = followEvents(ctx, path, cursor, true, out, io.Discard, nil); binary != "" || err != nil {
		t.Fatalf("binary %q, %v", binary, err)
	}
	if s := strings.Join(got, " "); s != "e0 e1 e2 e3 e4" {
		t.Errorf("got %s", s)
	}
}
