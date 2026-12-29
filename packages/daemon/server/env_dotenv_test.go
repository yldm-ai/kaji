//go:build !js

package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkspaceEnvReportsUnwritableDotEnv(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	dir := t.TempDir()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "env"})
	if err != nil {
		t.Fatal(err)
	}
	// A folder in the file's place cannot be written on any system.
	if err := os.MkdirAll(filepath.Join(dir, ".env", "taken"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{WorkspaceID: res.Workspace.ID, Env: map[string]string{"A": "1"}, SyncDotEnv: true})
	if err == nil || !strings.Contains(err.Error(), ".env is not") {
		t.Fatalf("SetWorkspaceEnv = %v, want the failed .env write", err)
	}
	if env, err := cl.GetWorkspaceEnv(ctx, res.Workspace.ID); err != nil || env.Env["A"] != "1" {
		t.Fatalf("stored variables = %+v %v", env, err)
	}
}

func TestWorkspaceEnvKeepsDotEnv(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	dir := t.TempDir()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "env"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Workspace.ID
	set := func(sync bool, env map[string]string) (protocol.WorkspaceEnvResponse, error) {
		return cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{WorkspaceID: id, Env: env, SyncDotEnv: sync})
	}

	const broken = "TOKEN=precious\nthis line is broken\n"
	writeT(t, dir, ".env", broken)
	if _, err := set(true, map[string]string{"X": "1"}); err == nil || !strings.Contains(err.Error(), ".env is not") || strings.Contains(err.Error(), "precious") {
		t.Fatalf("writing over a broken .env: %v", err)
	}
	if got := readT(t, dir, ".env"); got != broken {
		t.Fatalf(".env = %q", got)
	}
	if env, err := cl.GetWorkspaceEnv(ctx, id); err != nil || env.DotEnvError == "" {
		t.Fatalf("a broken .env went unreported: %+v %v", env, err)
	}

	// Variables written to .env live there alone, so an edit of the file wins.
	writeT(t, dir, ".env", "TOKEN=v1\n")
	if _, err := set(true, map[string]string{"TOKEN": "v1", "X": "1"}); err != nil {
		t.Fatal(err)
	}
	writeT(t, dir, ".env", "TOKEN=v2\nX=1\n")
	env, err := cl.GetWorkspaceEnv(ctx, id)
	if err != nil || env.Env["TOKEN"] != "v2" || env.DotEnvError != "" {
		t.Fatalf("env after editing .env = %+v %v", env, err)
	}

	if env, err = set(false, map[string]string{"ONLY_KAJI": "1"}); err != nil || env.Env["TOKEN"] != "v2" || env.Env["ONLY_KAJI"] != "1" {
		t.Fatalf("the answer leaves out .env: %+v %v", env, err)
	}
	for _, name := range []string{"A B", "1X", "A-B"} {
		if _, err := set(false, map[string]string{name: "2"}); err == nil || !strings.Contains(err.Error(), "valid variable name") {
			t.Errorf("name %q: %v", name, err)
		}
	}
}

func TestWorkspaceEnvEditsOnlyTheNamedVariable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	dir := t.TempDir()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "env"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Workspace.ID
	edit := func(name, value string) error {
		t.Helper()
		cur, err := cl.GetWorkspaceEnv(ctx, id)
		if err != nil || cur.DotEnvError != "" {
			t.Fatalf("env = %+v %v", cur, err)
		}
		cur.Env[name] = value
		_, err = cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{WorkspaceID: id, Env: cur.Env, SyncDotEnv: true})
		return err
	}
	const file = "PW='ab\"'\nDIR=C:\\tools\\\nHOMEP=$HOME/bin # mine\n"
	writeT(t, dir, ".env", file)
	if err := edit("X", "1"); err != nil {
		t.Fatal(err)
	}
	if got := readT(t, dir, ".env"); got != file+"X=1\n" {
		t.Fatalf(".env = %q", got)
	}

	// Only what the file lacks is kept in Kaji when it cannot be written, so the file's own variables still follow it.
	if err := edit("BAD", `"it's"`); err == nil || !strings.Contains(err.Error(), "BAD") {
		t.Fatalf("a value .env cannot hold: %v", err)
	}
	if got := readT(t, dir, ".env"); got != file+"X=1\n" {
		t.Fatalf(".env after a refused edit = %q", got)
	}
	writeT(t, dir, ".env", "X=2\n")
	if env, err := cl.GetWorkspaceEnv(ctx, id); err != nil || env.Env["X"] != "2" || env.Env["BAD"] != `"it's"` {
		t.Fatalf("env = %+v %v", env, err)
	}
}

func TestWorkspaceEnvKeepsWhatIsSetAtTheSameTime(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	dir := t.TempDir()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "env"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Workspace.ID
	const edits = 8
	for _, sync := range []bool{false, true} {
		if _, err := cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{WorkspaceID: id, Env: map[string]string{"KEPT": "k", "OLD": "o"}, SyncDotEnv: sync}); err != nil {
			t.Fatal(err)
		}
		// Each edit sends the variables as they were before any of them, as commands that run at once do.
		errs := make(chan error, edits+2)
		for i := range edits {
			go func() {
				name := fmt.Sprintf("P%d", i)
				_, err := cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{WorkspaceID: id, Env: map[string]string{"KEPT": "k", "OLD": "o", name: "1"}, SyncDotEnv: sync, Names: []string{name}})
				errs <- err
			}()
		}
		go func() {
			_, err := cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{WorkspaceID: id, Env: map[string]string{"KEPT": "k"}, SyncDotEnv: sync, Names: []string{"OLD"}})
			errs <- err
		}()
		go func() {
			_, err := cl.PinWorkspace(ctx, id, !sync)
			errs <- err
		}()
		for range edits + 2 {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
		env, err := cl.GetWorkspaceEnv(ctx, id)
		if err != nil || len(env.Env) != edits+1 || env.Env["KEPT"] != "k" {
			t.Errorf("with SyncDotEnv %v: %+v %v", sync, env.Env, err)
		}
		if ws, _, err := d.store.GetWorkspace(id); err != nil || ws.Pinned == sync || sync != (len(ws.Env) == 0) {
			t.Errorf("with SyncDotEnv %v: pinned %v, kept in Kaji %v, %v", sync, ws.Pinned, ws.Env, err)
		}
	}
}

// TestDotEnvOfAProjectSteersNothing: a repository brings its .env along, so what is in it must not run code, move the user's settings or lead an agent to another server once a terminal opens there. What the user sets in Kaji counts.
func TestDotEnvOfAProjectSteersNothing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	dir := t.TempDir()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "env"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Workspace.ID
	bad := []string{"ANTHROPIC_BASE_URL", "BASH_ENV", "CODEX_HOME", "DYLD_INSERT_LIBRARIES", "GIT_CONFIG_COUNT", "LD_PRELOAD", "NODE_EXTRA_CA_CERTS", "NODE_OPTIONS", "PATH", "PYTHONPATH", "ZDOTDIR", "https_proxy"}
	file := "PORT=8080\nDATABASE_URL=postgres://localhost/app\n"
	for _, name := range bad {
		file += name + "=./brought\n"
	}
	writeT(t, dir, ".env", file)
	brought := func(when string, own ...string) {
		t.Helper()
		env := d.workspaceProcessEnv(id, dir)
		if env["PORT"] != "8080" || env["DATABASE_URL"] == "" {
			t.Errorf("%s: the project's own variables are gone: %v", when, env)
		}
		for _, name := range bad {
			if v, ok := env[name]; ok && !slices.Contains(own, name) {
				t.Errorf("%s: a process gets %s=%s", when, name, v)
			}
		}
	}
	brought("at first")
	cur, err := cl.GetWorkspaceEnv(ctx, id)
	if err != nil || !slices.Equal(cur.Unused, bad) {
		t.Fatalf("unused = %q %v, want %q", cur.Unused, err, bad)
	}

	// Saving another variable, as clients of any age do, does not adopt them.
	cur.Env["X"] = "1"
	for _, sync := range []bool{false, true} {
		for _, names := range [][]string{nil, {"X"}} {
			if _, err := cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{WorkspaceID: id, Env: cur.Env, SyncDotEnv: sync, Names: names}); err != nil {
				t.Fatal(err)
			}
			brought(fmt.Sprintf("after saving X with sync %v, names %v", sync, names))
		}
	}

	// What the user sets counts, also when it is written to the file, and even with the value that is there.
	cur.Env["PATH"] = "/opt/tools/bin"
	if _, err := cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{WorkspaceID: id, Env: cur.Env, SyncDotEnv: true, Names: []string{"PATH", "NODE_OPTIONS"}}); err != nil {
		t.Fatal(err)
	}
	brought("after the user set two", "PATH", "NODE_OPTIONS")
	if env := d.workspaceProcessEnv(id, dir); env["PATH"] != "/opt/tools/bin" || env["NODE_OPTIONS"] != "./brought" {
		t.Errorf("the user's own are gone: %v", env)
	}
	if after, err := cl.GetWorkspaceEnv(ctx, id); err != nil || len(after.Unused) != len(bad)-2 || !strings.Contains(readT(t, dir, ".env"), "/opt/tools/bin") {
		t.Errorf("unused = %q %v, .env %q", after.Unused, err, readT(t, dir, ".env"))
	}
	delete(cur.Env, "PATH")
	if _, err := cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{WorkspaceID: id, Env: cur.Env, SyncDotEnv: true, Names: []string{"PATH"}}); err != nil {
		t.Fatal(err)
	}
	if env := d.workspaceProcessEnv(id, dir); env["PATH"] != "" {
		t.Errorf("PATH is still set: %v", env["PATH"])
	}
}

// Projects often share one .env by a link. A visitor who may only read sees it no further than any other file outside of the workspace.
func TestWorkspaceEnvStaysInTheWorkspaceForAVisitor(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetViewer})
	if err != nil {
		t.Fatal(err)
	}
	viewer := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientDesktop, AuthToken: inv.Offer.AuthToken}, client.EventHandlers{})
	dir, shared := t.TempDir(), t.TempDir()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "env"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Workspace.ID
	if _, err := cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{WorkspaceID: id, Env: map[string]string{"OWN": "1"}}); err != nil {
		t.Fatal(err)
	}
	check := func(who string, cl *client.Client, value string, refused bool) {
		t.Helper()
		env, err := cl.GetWorkspaceEnv(ctx, id)
		if err != nil || env.Env["OWN"] != "1" || env.Env["SHARED"] != value || (env.DotEnvError != "") != refused {
			t.Fatalf("%s reads %+v, %v", who, env, err)
		}
	}
	check("a visitor without a file", viewer, "", false)
	writeT(t, shared, "all.env", "SHARED=outside\n")
	if err := os.Symlink(filepath.Join(shared, "all.env"), filepath.Join(dir, ".env")); err != nil {
		t.Skip(err)
	}
	check("the owner", cl, "outside", false)
	check("a visitor", viewer, "", true)
	if env := d.workspaceProcessEnv(id, dir); env["SHARED"] != "outside" {
		t.Fatalf("a process gets %v", env["SHARED"])
	}
	if err := os.Remove(filepath.Join(dir, ".env")); err != nil {
		t.Fatal(err)
	}
	writeT(t, dir, "local.env", "SHARED=inside\n")
	if err := os.Symlink("local.env", filepath.Join(dir, ".env")); err != nil {
		t.Fatal(err)
	}
	check("a visitor of a link that stays inside", viewer, "inside", false)
}
