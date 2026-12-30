//go:build !js

package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/system/power"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestKeepAwakeRPCsPersistAndBroadcast(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var mu sync.Mutex
	var pushed []protocol.KeepAwakeStatus
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			if sm.Type != protocol.MsgKeepAwakeChanged {
				return
			}
			var st protocol.KeepAwakeStatus
			if json.Unmarshal(sm.Data, &st) == nil {
				mu.Lock()
				pushed = append(pushed, st)
				mu.Unlock()
			}
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	// Session mode is the default and holds nothing while no session works.
	st, err := cl.KeepAwake(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode != protocol.KeepAwakeSession || st.Active {
		t.Fatalf("default status = %+v", st)
	}

	st, err = cl.SetKeepAwake(ctx, protocol.KeepAwakeOff)
	if err != nil || st.Mode != protocol.KeepAwakeOff {
		t.Fatalf("set off = %+v, %v", st, err)
	}
	if got := d.Config().KeepAwake; got != protocol.KeepAwakeOff {
		t.Fatalf("config keep_awake = %q after set", got)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(pushed)
		mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no daemon.keep_awake.changed event after the mode changed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	if pushed[len(pushed)-1].Mode != protocol.KeepAwakeOff {
		t.Fatalf("pushed status = %+v", pushed[len(pushed)-1])
	}
	mu.Unlock()

	if _, err := cl.SetKeepAwake(ctx, "sometimes"); err == nil {
		t.Fatal("an unknown mode was accepted")
	}

	// The daemon config write path applies the mode too, and an empty mode from an older client means the default.
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.KeepAwake = ""
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if st, _ := cl.KeepAwake(ctx); st.Mode != protocol.KeepAwakeSession {
		t.Fatalf("status after a config write without keepAwake = %+v", st)
	}

	status, err := cl.DaemonStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ka, ok := status["keepAwake"].(map[string]any); !ok || ka["mode"] != string(protocol.KeepAwakeSession) {
		t.Fatalf("daemon status keepAwake = %#v", status["keepAwake"])
	}
	report, err := cl.Diagnostics(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report, "Keep awake\n  Mode: session") {
		t.Fatalf("diagnostics lack the keep-awake section:\n%s", report)
	}
}

type heldAwake struct{}

func (heldAwake) Release()      {}
func (heldAwake) Partial() bool { return false }

func TestAgentsInTerminalsKeepTheComputerAwake(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", SleepAssertion: func(func(error)) (power.Assertion, error) { return heldAwake{}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	info, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(t.TempDir(), "env")
	var token, url string
	for try := 0; url == ""; try++ {
		// A shell that is slow to start can drop what was typed before its first prompt.
		if try%100 == 0 {
			if err := cl.SendTerminalInput(ctx, info.ID, "printf '%s %s ' \"$KAJI_ACTIVITY_TOKEN\" \"$KAJI_TERMINAL_ACTIVITY_URL\" > '"+env+"'\r"); err != nil {
				t.Fatal(err)
			}
		}
		b, _ := os.ReadFile(env)
		if fields := strings.Fields(string(b)); len(fields) == 2 && strings.HasSuffix(string(b), " ") {
			token, url = fields[0], fields[1]
		} else if ctx.Err() != nil {
			screen, err := cl.CaptureTerminalLines(t.Context(), protocol.TerminalCaptureRequest{TerminalID: info.ID})
			t.Fatalf("the terminal did not write its environment: %q; screen %q, %v", b, screen.Output, err)
		} else {
			time.Sleep(30 * time.Millisecond)
		}
	}
	report := func(state string) {
		t.Helper()
		body, _ := json.Marshal(protocol.TerminalActivityReport{TerminalID: info.ID, Token: token, State: state})
		resp, err := http.Post(url, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if _ = resp.Body.Close(); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("report %s: %s", state, resp.Status)
		}
	}
	// The hold outlasts the work by half a minute. Turning it off and on again shows what holds the computer awake now.
	want := func(when string, active bool) {
		t.Helper()
		if _, err := cl.SetKeepAwake(ctx, protocol.KeepAwakeOff); err != nil {
			t.Fatal(err)
		}
		if st, err := cl.SetKeepAwake(ctx, protocol.KeepAwakeSession); err != nil || st.Active != active {
			t.Errorf("%s: %+v, %v", when, st, err)
		}
	}
	want("a shell at its prompt", false)
	report(protocol.HookActivityRunning)
	want("the agent works", true)
	report(protocol.HookActivityNeedsInput)
	want("the agent waits for the user", false)
	report(protocol.HookActivityRunning)
	want("it goes on", true)
	report(protocol.HookActivityIdle)
	want("its turn is over", false)
	report(protocol.HookActivityRunning)
	if err := cl.KillTerminal(ctx, info.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := cl.SetKeepAwake(ctx, protocol.KeepAwakeOff); err != nil {
			t.Fatal(err)
		}
		st, err := cl.SetKeepAwake(ctx, protocol.KeepAwakeSession)
		if err != nil {
			t.Fatal(err)
		}
		if !st.Active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a closed terminal still keeps the computer awake")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
