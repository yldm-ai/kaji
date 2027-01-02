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

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// woken reports whether w wakes within d.
func woken(t *testing.T, w *waker, d time.Duration) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), d)
	defer cancel()
	wake, err := w.wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return wake
}

// An agent is woken once, however much happens before it reads, and what it reads is as old as the moment of reading.
func TestWakesDoNotQueueUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	w := &waker{path: path, cursor: path + ".cursor", every: time.Hour, again: time.Hour}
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
	const look = 600 * time.Millisecond
	if woken(t, w, look) {
		t.Fatal("woken for nothing")
	}
	add("failed", protocol.HookSessionFailed, time.Now())
	if woken(t, w, look) {
		t.Fatal("woken at once for what can wait")
	}
	add("question", protocol.HookSessionQuestion, time.Now())
	if !woken(t, w, 5*time.Second) {
		t.Fatal("not woken for a question")
	}
	// The agent is busy for a day, in which everything else happens.
	for i := range 30 {
		add(fmt.Sprint("old", i), protocol.HookSessionFailed, time.Now().Add(-27*time.Hour))
	}
	add("new", protocol.HookSessionQuestion, time.Now())
	if woken(t, w, look) {
		t.Fatal("woken again before it read")
	}
	var got []string
	out := writerFunc(func(b []byte) (int, error) { got = append(got, string(b)); return len(b), nil })
	if err := followOnce(t.Context(), path, w.cursor, true, out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || !strings.Contains(got[len(got)-1], `"count":30`) {
		t.Errorf("read %d events:\n%s", len(got), strings.Join(got, ""))
	}
	if woken(t, w, look) {
		t.Fatal("woken although all is read")
	}
	add("next", protocol.HookSessionQuestion, time.Now())
	if !woken(t, w, 5*time.Second) {
		t.Fatal("not woken after it read")
	}
	w.again = time.Millisecond
	if !woken(t, w, 5*time.Second) {
		t.Fatal("a wake that got lost is not made up for")
	}
	add("rest", protocol.HookSessionFailed, time.Now())
	if err := followOnce(t.Context(), path, w.cursor, true, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	add("due", protocol.HookSessionFailed, time.Now().Add(-2*time.Hour))
	if !woken(t, w, 5*time.Second) {
		t.Fatal("not woken for what is as old as --every")
	}
}

// The agent runs the command in a shell that knows neither the PATH nor the Kaji home of the hook.
func TestTheReadCommandWorksInAnyShell(t *testing.T) {
	home := filepath.Join(t.TempDir(), "my kaji")
	t.Setenv("KAJI_HOME", home)
	kaji, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	got, err := readCommand("", "/work/manager.cursor")
	if want := kaji + " control follow --once --cursor /work/manager.cursor --home '" + home + "'"; err != nil || got != want {
		t.Fatalf("got %s, %v\nwant %s", got, err, want)
	}
}

// Without a file the news is that of the control computer, and a first wake begins with what happens after it.
func TestWakeWatchesTheControlComputer(t *testing.T) {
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
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	w := &waker{cursor: filepath.Join(home, "manager.cursor"), again: time.Hour}
	if woken(t, w, time.Second) {
		t.Fatal("woken for nothing")
	}
	if _, err := cl.CreateSession(t.Context(), protocol.CreateSessionRequest{Cwd: home, Config: protocol.SessionConfig{Provider: "demo"}}); err != nil {
		t.Fatal(err)
	}
	if !woken(t, w, 10*time.Second) {
		t.Fatal("not woken for a new session")
	}
	if woken(t, w, time.Second) {
		t.Fatal("woken twice")
	}
	var out strings.Builder
	if err := followOnce(t.Context(), "", w.cursor, true, &out, io.Discard); err != nil || !strings.Contains(out.String(), protocol.HookSessionCreated) {
		t.Fatalf("read %q, %v", out.String(), err)
	}
}

// A pull request with a conflict waits for somebody as a session with a question does, so its news does not get old first.
func TestAConflictWakesAtOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	w := &waker{path: path, cursor: path + ".cursor", every: time.Hour, again: time.Hour}
	add := func(id, typ string) {
		t.Helper()
		file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := fmt.Fprintf(file, "{\"ts\":1,\"body\":%q}\n", fmt.Sprintf(`{"id":%q,"type":%q,"time":%q,"serverId":"b","pullRequest":{"number":7,"url":"https://github.com/o/r/pull/7"}}`, id, typ, time.Now().UTC().Format(time.RFC3339Nano))); err != nil {
			t.Fatal(err)
		}
	}
	const look = 600 * time.Millisecond
	if woken(t, w, look) {
		t.Fatal("woken for nothing")
	}
	add("opened", protocol.HookPROpened)
	add("behind", protocol.HookPRBehind)
	if woken(t, w, look) {
		t.Fatal("woken at once for what can wait")
	}
	add("conflict", protocol.HookPRConflict)
	if !woken(t, w, 5*time.Second) {
		t.Fatal("not woken for a conflict")
	}
	add("again", protocol.HookPRConflict)
	if woken(t, w, look) {
		t.Fatal("woken again before it read")
	}
	var out strings.Builder
	if err := followOnce(t.Context(), path, w.cursor, true, &out, io.Discard); err != nil || !strings.Contains(out.String(), protocol.HookPRConflict) {
		t.Fatalf("read %q, %v", out.String(), err)
	}
	if woken(t, w, look) {
		t.Fatal("woken although all is read")
	}
}
