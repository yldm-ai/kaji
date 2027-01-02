//go:build !js

package sessioncmd

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/automation/eventhooks"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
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
	binary, err := followEvents(ctx, path, cursor, true, out, io.Discard, false, func() string {
		if len(got) == 2 {
			return "/new/kaji"
		}
		return ""
	})
	if binary != "/new/kaji" || err != nil || len(got) != 2 {
		t.Fatalf("binary %q, %v after %q", binary, err, got)
	}
	if binary, err = followEvents(ctx, path, cursor, true, out, io.Discard, false, nil); binary != "" || err != nil {
		t.Fatalf("binary %q, %v", binary, err)
	}
	if s := strings.Join(got, " "); s != "e0 e1 e2 e3 e4" {
		t.Errorf("got %s", s)
	}
}

// A reader that works on each event before it takes the next one gets a new question right after the event it has, however many wait, and what got too old meanwhile as one summary.
func TestFollowKeepsTheBacklogOutOfThePipe(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the writer of a pipe does not learn what is still in it")
	}
	path := filepath.Join(t.TempDir(), "events.jsonl")
	cursor := path + ".cursor"
	f, err := eventhooks.OpenFollower(path, cursor)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	add := func(id, typ string, at time.Time) {
		t.Helper()
		file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := fmt.Fprintf(file, "{\"ts\":1,\"body\":%q}\n", fmt.Sprintf(`{"id":%q,"type":%q,"time":%q,"serverId":"b","session":{"id":%q}}`, id, typ, at.UTC().Format(time.RFC3339Nano), id)); err != nil {
			t.Fatal(err)
		}
	}
	// They are told one by one now, and too old in a few seconds.
	old := time.Now().Add(5*time.Second - protocol.StaleEventAge)
	for i := range 50 {
		add(fmt.Sprintf("old%d", i), protocol.HookSessionFailed, old)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	ended := make(chan error, 1)
	go func() {
		_, err := followEvents(ctx, path, cursor, true, w, io.Discard, false, nil)
		_ = w.Close()
		ended <- err
	}()
	lines := bufio.NewReader(r)
	next := func() string {
		t.Helper()
		line, err := lines.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return line
	}
	if line := next(); !strings.Contains(line, `"old0"`) {
		t.Fatalf("first %s", line)
	}
	add("new", protocol.HookSessionQuestion, time.Now())
	time.Sleep(time.Until(old.Add(protocol.StaleEventAge + 100*time.Millisecond)))
	// One more was in the pipe already.
	var got []string
	for range 3 {
		got = append(got, next())
	}
	if !strings.Contains(got[0], `"old1"`) || !strings.Contains(got[1], `"new"`) || !strings.Contains(got[2], `"count":48`) {
		t.Errorf("after the first event came\n%s", strings.Join(got, ""))
	}
	cancel()
	if err := <-ended; err != nil {
		t.Error(err)
	}
}

// Without a file, the events come from the control center itself, which has no webhook here.
func TestFollowReadsTheControlComputer(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("control_center:\n  enabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{providers.NewMockProvider()}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	last := cmdutil.FlagHome
	cmdutil.FlagHome = home
	t.Cleanup(func() { cmdutil.FlagHome = last })
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	created := ""
	out := writerFunc(func(b []byte) (int, error) {
		if strings.Contains(string(b), protocol.HookSessionCreated) {
			created = string(b)
			cancel()
		}
		return len(b), nil
	})
	// The first read says where it is; what happens after that is printed.
	log := writerFunc(func(b []byte) (int, error) {
		if strings.HasPrefix(string(b), "Reading the events of the control computer") {
			go func() {
				if _, err := cl.CreateSession(t.Context(), protocol.CreateSessionRequest{Cwd: home, Config: protocol.SessionConfig{Provider: "demo"}}); err != nil {
					t.Error(err)
				}
			}()
		}
		return len(b), nil
	})
	if _, err := followEvents(ctx, "", filepath.Join(home, "reader.cursor"), false, out, log, false, nil); err != nil {
		t.Fatal(err)
	}
	if created == "" {
		t.Error("the new session was not told of")
	}
}
