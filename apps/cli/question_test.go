//go:build !js

package main

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/sessioncmd"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIQuestionFlow(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cli := func(args ...string) string {
		t.Helper()
		out, err := runCLI(t, append([]string{"--host", d.WSURL(), "-o", "json"}, args...)...)
		if err != nil {
			t.Fatalf("kaji %v: %v\n%s", args, err, out)
		}
		return out
	}
	for _, c := range []struct{ prompt, kind, reply, want string }{
		{"please ask a question", "question", "2", "PostgreSQL"},
		{"write a plan", "plan", "", "Plan approved"},
	} {
		// A question ends the wait of run instead of blocking it for good.
		var run sessioncmd.RunResult
		_ = json.Unmarshal([]byte(cli("run", "--provider", "demo", "--cwd", t.TempDir(), c.prompt)), &run)
		if run.Status != "question" {
			t.Fatalf("%s: run = %+v", c.prompt, run)
		}
		var res sessioncmd.WaitResult
		_ = json.Unmarshal([]byte(cli("wait", run.SessionID, "--timeout", "20s")), &res)
		if res.Status != "question" || !strings.Contains(res.Message, "kaji question") {
			t.Fatalf("%s: wait = %+v", c.prompt, res)
		}
		var pending []protocol.SessionQuestionRequest
		if err := json.Unmarshal([]byte(cli("question", "ls")), &pending); err != nil || len(pending) != 1 || pending[0].SessionID != run.SessionID || pending[0].Kind != c.kind {
			t.Fatalf("%s: question ls = %+v %v", c.prompt, pending, err)
		}
		if c.kind == "plan" {
			cli("question", "approve", run.SessionID)
		} else {
			cli("question", "answer", run.SessionID, c.reply)
		}
		_ = json.Unmarshal([]byte(cli("wait", run.SessionID, "--timeout", "20s")), &res)
		if res.Status != "done" || !strings.Contains(res.Message, c.want) {
			t.Fatalf("%s: result = %+v", c.prompt, res)
		}
	}
	if out := cli("question", "ls"); strings.TrimSpace(out) != "[]" {
		t.Fatalf("answered questions are still listed: %s", out)
	}
}

// The digest, question ls and permit ls count the same waits, whichever way a session asks, and all are empty once every one has its answer.
func TestCLIListsAgreeWithTheDigest(t *testing.T) {
	for _, on := range []string{"", "alpha"} {
		t.Run(cmp.Or(on, "the control center itself"), func(t *testing.T) { listsAgree(t, on) })
	}
}

// listsAgree has sessions ask on the connected host on, or on the control center itself, and reads the lists on the latter.
func listsAgree(t *testing.T, on string) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("control_center:\n  enabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cli := func(out any, args ...string) {
		t.Helper()
		b, err := runCLI(t, append([]string{"--host", d.WSURL(), "-o", "json"}, args...)...)
		if err == nil && out != nil {
			err = json.Unmarshal([]byte(b), out)
		}
		if err != nil {
			t.Fatalf("kaji %v: %v\n%s", args, err, b)
		}
	}
	at, where := d, []string(nil)
	if on != "" {
		if at, err = server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"}); err != nil {
			t.Fatal(err)
		}
		defer at.Close()
		cli(nil, "host", "add", at.Addr(), "--label", on)
		where = []string{"--on", on}
	}
	agree := func(what string, permits, questions, sessions, blocked int) {
		t.Helper()
		var got [8]int
		want := [8]int{permits, questions, permits, questions, sessions, sessions, blocked, blocked}
		for end := time.Now().Add(15 * time.Second); got != want && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			var digest protocol.ControlDigest
			var asked []protocol.SessionQuestionRequest
			var permit []json.RawMessage
			cli(&digest, "control", "digest")
			cli(&asked, "question", "ls")
			cli(&permit, "permit", "ls")
			got = [8]int{len(permit), len(asked), 0, 0, len(digest.NeedsInput), digest.Hosts[len(digest.Hosts)-1].Sessions[protocol.HookStateNeedsInput], len(digest.Blocked), digest.Hosts[len(digest.Hosts)-1].Sessions[protocol.HookStateBlocked]}
			for _, w := range digest.NeedsInput {
				for _, n := range w.Needs {
					got[2+map[string]int{protocol.ListPermit: 0, protocol.ListQuestion: 1}[n.ListedIn()]]++
				}
			}
		}
		if got != want {
			t.Fatalf("%s: permit ls, question ls, both by the digest, its sessions and those of the host, and the blocked ones of both, are %v, want %v", what, got, want)
		}
	}
	run := func(prompt string) string {
		var r sessioncmd.RunResult
		cli(&r, append([]string{"run", "--provider", "demo", "--cwd", t.TempDir(), prompt}, where...)...)
		return r.SessionID
	}
	agree("nothing asked", 0, 0, 0, 0)
	asks, permits, stops := run("please ask a question"), run("please publish with permission"), run("hello")
	cl := client.New(client.Options{URL: at.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if _, err := cl.ReportSessionProgress(t.Context(), protocol.SessionProgressReport{SessionID: stops, Phase: protocol.PhaseBlocked, Needs: []protocol.SessionNeed{{Kind: protocol.NeedCredentials, Text: "A staging key"}}}); err != nil {
		t.Fatal(err)
	}
	agree("a permission, a question and a need", 1, 1, 2, 1)
	cli(nil, append([]string{"permit", "allow", permits}, where...)...)
	cli(nil, append([]string{"question", "answer", asks, "2"}, where...)...)
	cli(nil, append([]string{"question", "answer", stops, "The key is in the vault"}, where...)...)
	agree("all answered", 0, 0, 0, 0)
}

func TestMatchProject(t *testing.T) {
	dir := t.TempDir()
	projects := []protocol.Project{{ID: "p1", Name: "Shop", Path: dir}, {ID: "p2", Name: "api", Path: "/srv/a"}, {ID: "p3", Name: "API", Path: "/srv/b"}}
	for ref, want := range map[string]string{"p2": "p2", "shop": "p1", dir: "p1", dir + "/": "p1", "/srv/b": "p3"} {
		if got, err := matchProject(projects, ref); err != nil || got != want {
			t.Errorf("%q = %q %v, want %q", ref, got, err, want)
		}
	}
	for ref, want := range map[string]string{"api": "p2, p3", "nope": "not found"} {
		if _, err := matchProject(projects, ref); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", ref, err)
		}
	}
}

func TestCheckStudioAction(t *testing.T) {
	for _, c := range []struct {
		req   protocol.StudioControl
		fails string
	}{
		{protocol.StudioControl{Action: "handoff"}, ""},
		{protocol.StudioControl{Action: "hand-off"}, "unknown action"},
		{protocol.StudioControl{Action: "note"}, "--note"},
		{protocol.StudioControl{Action: "note", Assignment: "use the new API"}, ""},
		{protocol.StudioControl{Action: "run-action"}, "--action-id"},
	} {
		if err := checkStudioAction(c.req); (err == nil) != (c.fails == "") || err != nil && !strings.Contains(err.Error(), c.fails) {
			t.Errorf("%+v: %v", c.req, err)
		}
	}
}
