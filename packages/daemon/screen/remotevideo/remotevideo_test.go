//go:build !js && !ios && !android

package remotevideo

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/xtaci/smux"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const workerEnv = "KAJI_TEST_VIDEO_WORKER"

func TestMain(m *testing.M) {
	if os.Getenv(workerEnv) == "" {
		os.Exit(m.Run())
	}
	// Without a timer the runtime would end a process whose goroutines all wait. It does not in the real one, which has cgo and a main loop.
	time.AfterFunc(time.Hour, func() {})
	out := os.Stdout
	os.Stdout = os.Stderr
	if err := Serve(stdio{os.Stdin, out}, workerSession); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type stdio struct{ in, out *os.File }

func (s stdio) Read(p []byte) (int, error)  { return s.in.Read(p) }
func (s stdio) Write(p []byte) (int, error) { return s.out.Write(p) }
func (s stdio) Close() error                { return errors.Join(s.in.Close(), s.out.Close()) }

// workerSession answers each line with the process's ID and the line, and does what some lines ask for.
func workerSession(ctx context.Context, st io.ReadWriteCloser) error {
	in := bufio.NewScanner(st)
	for in.Scan() {
		switch line := in.Text(); line {
		case "fail":
			return errors.New("no picture here")
		case "fail in an old encoding":
			return errors.New("caf\xe9 has no picture")
		case "crash":
			fmt.Fprintln(os.Stderr, "the encoder crashed")
			os.Exit(3)
		case "hang":
			select {}
		case "flood":
			_, _ = st.Write(make([]byte, 64<<20))
		default:
			fmt.Fprintf(st, "%d %s\n", os.Getpid(), line)
		}
	}
	return in.Err()
}

func testHost(t *testing.T, share bool) *Host {
	h := &Host{Share: share, Command: func(ctx context.Context) *exec.Cmd {
		cmd := exec.CommandContext(ctx, os.Args[0])
		cmd.Env = append(os.Environ(), workerEnv+"=1")
		return cmd
	}}
	t.Cleanup(func() {
		h.mu.Lock()
		w := h.shared
		h.mu.Unlock()
		h.Close()
		if w != nil {
			<-w.done
		}
	})
	return h
}

// viewer is a client of a session.
type viewer struct {
	net.Conn
	in     *bufio.Reader
	served chan error
	done   chan struct{}
}

func view(t *testing.T, h *Host) *viewer {
	t.Helper()
	near, far := net.Pipe()
	v := &viewer{Conn: near, in: bufio.NewReader(near), served: make(chan error, 1), done: make(chan struct{})}
	go func() {
		defer close(v.done)
		v.served <- h.Serve(t.Context(), far)
	}()
	t.Cleanup(func() {
		_ = near.Close()
		<-v.done
	})
	return v
}

// pid is the process that serves v.
func (v *viewer) pid(t *testing.T) string {
	t.Helper()
	_ = v.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err := io.WriteString(v, "hello\n"); err != nil {
		t.Fatal(err)
	}
	line, err := v.in.ReadString('\n')
	pid, rest, _ := strings.Cut(line, " ")
	if err != nil || rest != "hello\n" {
		t.Fatalf("the session answered %q, %v", line, err)
	}
	return pid
}

func (v *viewer) say(t *testing.T, line string) {
	t.Helper()
	if _, err := io.WriteString(v, line+"\n"); err != nil {
		t.Fatal(err)
	}
}

func (v *viewer) result(t *testing.T) error {
	t.Helper()
	select {
	case err := <-v.served:
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("the session does not end")
		return nil
	}
}

func set[T any](t *testing.T, p *T, v T) {
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

func TestSessionsShareAProcess(t *testing.T) {
	h := testHost(t, true)
	a, b := view(t, h), view(t, h)
	pid := a.pid(t)
	if got := b.pid(t); got != pid {
		t.Fatalf("two sessions run in the processes %s and %s", pid, got)
	}
	a.Close()
	if err := a.result(t); err != nil {
		t.Fatalf("a client that left ended its session with %v", err)
	}
	if got := b.pid(t); got != pid {
		t.Fatal("the end of one session moved the other")
	}
	b.Close()
	if err := b.result(t); err != nil {
		t.Fatal(err)
	}
	// One that connects again soon finds the process it left.
	if got := view(t, h).pid(t); got != pid {
		t.Fatalf("the next session runs in %s, not in %s", got, pid)
	}
}

func TestSessionsApart(t *testing.T) {
	h := testHost(t, false)
	a, b := view(t, h), view(t, h)
	if a.pid(t) == b.pid(t) {
		t.Fatal("two sessions share a process")
	}
}

func TestIdleProcessEnds(t *testing.T) {
	set(t, &linger, 50*time.Millisecond)
	h := testHost(t, true)
	v := view(t, h)
	v.pid(t)
	h.mu.Lock()
	w := h.shared
	h.mu.Unlock()
	v.Close()
	select {
	case <-w.done:
	case <-time.After(20 * time.Second):
		t.Fatal("the process stays without a session")
	}
}

func TestFailedSessionGetsANewProcess(t *testing.T) {
	h := testHost(t, true)
	a, b := view(t, h), view(t, h)
	pid := a.pid(t)
	b.pid(t)
	a.say(t, "fail")
	if err := a.result(t); err == nil || err.Error() != "no picture here" {
		t.Fatalf("the session ended with %v", err)
	}
	if got := b.pid(t); got != pid {
		t.Fatal("the failure of one session moved the other")
	}
	if view(t, h).pid(t) == pid {
		t.Fatal("the next session runs in the process one failed in")
	}
}

// A reason with bytes that are no text must neither get lost nor keep the ends of the other sessions from being told.
func TestFailureInAnyEncoding(t *testing.T) {
	h := testHost(t, true)
	a, b := view(t, h), view(t, h)
	a.pid(t)
	b.pid(t)
	a.say(t, "fail in an old encoding")
	if err := a.result(t); err == nil || err.Error() != "caf\ufffd has no picture" {
		t.Fatalf("the session ended with %v", err)
	}
	b.say(t, "fail")
	if err := b.result(t); err == nil || err.Error() != "no picture here" {
		t.Fatalf("the other session ended with %v", err)
	}
}

func TestCrashEndsAllAndTheNextStartsAgain(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after time.Duration
		want  string
	}{
		{"an accident", 0, protocol.RemoteDesktopRestarts},
		{"at once", time.Hour, "the encoder crashed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set(t, &restartAfter, tc.after)
			h := testHost(t, true)
			a, b := view(t, h), view(t, h)
			pid := a.pid(t)
			b.pid(t)
			a.say(t, "crash")
			for _, v := range []*viewer{a, b} {
				if err := v.result(t); err == nil || err.Error() != tc.want {
					t.Fatalf("a session ended with %v, want %q", err, tc.want)
				}
			}
			if view(t, h).pid(t) == pid {
				t.Fatal("the process that crashed answers")
			}
		})
	}
}

func TestHangingSessionLeavesTheOthers(t *testing.T) {
	set(t, &stopWait, 100*time.Millisecond)
	h := testHost(t, true)
	a, b := view(t, h), view(t, h)
	pid := a.pid(t)
	b.pid(t)
	h.mu.Lock()
	w := h.shared
	h.mu.Unlock()
	a.say(t, "hang")
	a.Close()
	if err := a.result(t); err != nil {
		t.Fatal(err)
	}
	if got := b.pid(t); got != pid {
		t.Fatal("the hanging session took the other along")
	}
	b.Close()
	select {
	case <-w.done:
	case <-time.After(20 * time.Second):
		t.Fatal("the process with the hanging session stays")
	}
}

func TestSlowClientHoldsUpNobody(t *testing.T) {
	h := testHost(t, true)
	slow, other := view(t, h), view(t, h)
	slow.pid(t)
	slow.say(t, "flood") // which nobody reads
	time.Sleep(100 * time.Millisecond)
	other.pid(t)
}

// A daemon that ended is not there to kill the worker, which has to go by itself whatever its sessions are at.
func TestWorkerEndsWithTheDaemon(t *testing.T) {
	for _, line := range []string{"hello", "flood", "hang"} {
		t.Run(line, func(t *testing.T) {
			cmd := testHost(t, true).Command(t.Context())
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			mux, err := smux.Client(&pipes{in: in, out: out, eof: make(chan struct{})}, muxConfig())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := mux.OpenStream(); err != nil { // for the results
				t.Fatal(err)
			}
			st, err := mux.OpenStream()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(st, line+"\n"); err != nil {
				t.Fatal(err)
			}
			if line != "hang" { // which answers nothing
				_ = st.SetReadDeadline(time.Now().Add(20 * time.Second))
				if _, err := st.Read(make([]byte, 1)); err != nil {
					t.Fatal(err)
				}
			}
			time.Sleep(100 * time.Millisecond) // for the window to fill
			_ = in.Close()
			ended := make(chan struct{})
			go func() {
				_ = cmd.Wait()
				close(ended)
			}()
			select {
			case <-ended:
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatal("the process stays")
			}
		})
	}
}
