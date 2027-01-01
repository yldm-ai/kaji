package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func machineAt(cpu float64) func() protocol.MachineStatus {
	return func() protocol.MachineStatus {
		total, free := uint64(16<<30), uint64(12<<30)
		return protocol.MachineStatus{Cores: 4, CPUBusyPercent: &cpu, MemoryTotal: &total, MemoryAvailable: &free}
	}
}

// kaji run --on auto lets the daemon choose the host and does the whole run there.
func TestCLIRunOnTheLeastLoadedHost(t *testing.T) {
	d, remote := startLoadedCLIDaemon(t, machineAt(95)), startLoadedCLIDaemon(t, machineAt(10))
	repo, origin := newShipRepo(t)
	// Both checkouts pull from the bare repository on disk.
	testGit(t, repo, "remote", "set-url", "origin", origin)
	testGit(t, repo, "push", "--quiet", "origin", "main")
	there := filepath.Join(t.TempDir(), "checkout")
	testGit(t, repo, "clone", "--quiet", "-b", "main", origin, there)
	if _, err := remote.cl.CreateProject(remote.ctx, protocol.CreateProjectRequest{Path: there}); err != nil {
		t.Fatal(err)
	}
	host := linkHost(t, d, remote, buildServer)

	// The list can be some seconds older than the link; tolerate transient RPC stalls under heavy host load.
	var st protocol.PlacementStatus
	waitUntil(t, "the host to get the next work", func() bool {
		out, err := runCLI(t, "--host", d.Addr(), "--json", "cluster", "load")
		if err != nil {
			return false
		}
		var cur protocol.PlacementStatus
		if err := json.Unmarshal([]byte(out), &cur); err != nil {
			return false
		}
		st = cur
		return len(st.Hosts) == 2 && st.Hosts[1].Next
	})
	if st.Hosts[0].Reason != protocol.PlacementCPU || st.Hosts[1].ID != host.ID {
		t.Fatalf("cluster load: %+v", st)
	}
	out, err := runCLI(t, "--host", d.Addr(), "cluster", "load")
	if err != nil || !strings.Contains(out, "no: CPU is 95% used") || !strings.Contains(out, "0 running, ") || !strings.Contains(out, "95% / 80%") || !strings.Contains(out, "0 / 3") || !strings.Contains(out, "FREE SLOTS") || !strings.Contains(out, "Next: Build Server at ") {
		t.Errorf("the table is\n%s%v", out, err)
	}

	res := cliJSON[struct{ SessionID, Status, Host string }](t, d.Addr(), "run", "--on", "auto", "--cwd", repo, "--provider", "demo", "Say hello")
	if res.Host != host.ID || res.Status != "completed" {
		t.Fatalf("run: %+v", res)
	}
	ag, err := remote.cl.GetSession(remote.ctx, res.SessionID)
	if err != nil || strings.HasPrefix(ag.Cwd, repo) {
		t.Errorf("the session on the host: %+v, %v", ag.Cwd, err)
	}
	if list, err := d.cl.ListSessions(d.ctx, "", true); err != nil || len(list) != 0 {
		t.Errorf("this host has %d sessions, %v", len(list), err)
	}

	for _, args := range [][]string{{"--workspace", "ws-1"}, {"--profile", "Reviewer"}} {
		if err := runCLIError(d.Addr(), append([]string{"run", "--on", "auto", "Say hello"}, args...)...); err == nil || !strings.Contains(err.Error(), "--on auto") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// A control host gives new work to the others, however busy they are, and keeps the sessions it has. The commands name hosts as kaji cluster load does.
func TestCLIClusterRolesCordonAndDrain(t *testing.T) {
	d, remote := startLoadedCLIDaemon(t, machineAt(10)), startLoadedCLIDaemon(t, machineAt(50))
	repo, origin := newShipRepo(t)
	testGit(t, repo, "remote", "set-url", "origin", origin)
	testGit(t, repo, "push", "--quiet", "origin", "main")
	there := filepath.Join(t.TempDir(), "checkout")
	testGit(t, repo, "clone", "--quiet", "-b", "main", origin, there)
	if _, err := remote.cl.CreateProject(remote.ctx, protocol.CreateProjectRequest{Path: there}); err != nil {
		t.Fatal(err)
	}
	host := linkHost(t, d, remote, buildServer)
	self := d.ServerID()
	type result struct{ SessionID, Status, Host string }
	run := func(args ...string) result {
		t.Helper()
		return cliJSON[result](t, d.Addr(), append([]string{"run", "--on", "auto", "--cwd", repo, "--provider", "demo", "Say hello"}, args...)...)
	}
	cluster := func(args ...string) protocol.PlacementConfig {
		t.Helper()
		return cliJSON[protocol.PlacementConfig](t, d.Addr(), append([]string{"cluster"}, args...)...)
	}
	before := run()
	if before.Host != "" {
		t.Fatalf("the idle control computer did not get the first work: %+v", before)
	}

	if c := cluster("role", self, "control"); c.Role != protocol.HostRoleControl {
		t.Fatalf("role: %+v", c)
	}
	for _, args := range [][]string{nil, {"--toleration", "*"}} {
		if got := run(args...); got.Host != host.ID || got.Status != "completed" {
			t.Errorf("%v: %+v, want it on %s", args, got, host.ID)
		}
	}
	// Uncordoning does not lift the role.
	cluster("uncordon", self)
	// The room of the last work is given back a moment after it started.
	waitUntil(t, "the other host to be next", func() bool {
		st := cliJSON[protocol.PlacementStatus](t, d.Addr(), "cluster", "load")
		return len(st.Hosts) == 2 && st.Hosts[0].Reason == protocol.PlacementControlOnly && !st.Hosts[0].Next && st.Hosts[1].Next
	})
	if out, err := runCLI(t, "--host", d.Addr(), "cluster", "load"); err != nil || !strings.Contains(out, "ROLE") || !strings.Contains(out, "is a control host") {
		t.Errorf("the table is\n%s%v", out, err)
	}
	if list, err := d.cl.ListSessions(d.ctx, "", true); err != nil || len(list) != 1 || list[0].ID != before.SessionID {
		t.Errorf("the control host has the sessions %+v, %v, want only %s", list, err, before.SessionID)
	}

	// The other host is changed through this one, by its name.
	if c := cluster("label", buildServer, "gpu=yes", "zone=home"); c.Labels["gpu"] != "yes" {
		t.Errorf("label: %+v", c)
	}
	if c := cluster("label", buildServer, "zone-"); len(c.Labels) != 1 {
		t.Errorf("label removal: %+v", c)
	}
	if c := cluster("taint", buildServer, "ci", "team=web"); len(c.Taints) != 2 {
		t.Errorf("taint: %+v", c)
	}
	if c := cluster("taint", buildServer, "team-", "ci-"); len(c.Taints) != 0 {
		t.Errorf("taint removal: %+v", c)
	}
	cliFails(t, d.Addr(), "no host is called", "cluster", "cordon", "nowhere")
	cliFails(t, d.Addr(), "unknown role", "cluster", "role", self, "boss")
	cliFails(t, d.Addr(), "control promote", "cluster", "role", self, "worker")
	if c, err := remote.cl.GetDaemonConfig(remote.ctx); err != nil || c.Placement.Labels["gpu"] != "yes" {
		t.Errorf("the other host has %+v, %v", c.Placement, err)
	}

	// With both closed, nobody takes the work.
	cluster("cordon", buildServer)
	cliFails(t, d.Addr(), "no host", "run", "--on", "auto", "--cwd", repo, "--provider", "demo", "Say hello")
	cluster("uncordon", buildServer)

	// A session at work keeps the drain waiting and is not stopped.
	busy := cliJSON[result](t, d.Addr(), "run", "--on", "auto", "--no-wait", "--cwd", repo, "--provider", "demo", "Hang forever")
	waitUntil(t, "the session to be at work", func() bool {
		s, err := remote.cl.GetSession(remote.ctx, busy.SessionID)
		return err == nil && s.Status == protocol.SessionStatusRunning
	})
	cliFails(t, d.Addr(), "still run", "cluster", "drain", buildServer, "--timeout", "3s")
	s, err := remote.cl.GetSession(remote.ctx, busy.SessionID)
	if err != nil || s.Status != protocol.SessionStatusRunning {
		t.Fatalf("the drain touched the session at work: %+v, %v", s, err)
	}
	if c, err := remote.cl.GetDaemonConfig(remote.ctx); err != nil || !c.Placement.Disabled {
		t.Errorf("the host is not cordoned after the drain: %+v, %v", c.Placement, err)
	}
	if err := remote.cl.AbortSession(remote.ctx, busy.SessionID); err != nil {
		t.Fatal(err)
	}

	// Idle sessions move to the host that takes work again. The drained host sends them itself, so it has to know the other one, as every host of a fleet does; addresses on the loopback are not shared.
	linkHost(t, remote, d, "Control")
	cluster("role", self, "any")
	drained := cliJSON[struct {
		Moved  []struct{ SessionID, Host string }
		Stayed []struct{ SessionID, Reason string }
	}](t, d.Addr(), "cluster", "drain", buildServer, "--move", "--timeout", "2m")
	if len(drained.Moved) == 0 {
		t.Errorf("no idle session moved: %+v", drained)
	}
}

// Labels and taints set with kaji daemon config set decide where kaji run --on auto goes.
func TestCLIPlacementByLabelsAndTaints(t *testing.T) {
	d, remote := startLoadedCLIDaemon(t, machineAt(10)), startLoadedCLIDaemon(t, machineAt(50))
	repo, origin := newShipRepo(t)
	testGit(t, repo, "remote", "set-url", "origin", origin)
	testGit(t, repo, "push", "--quiet", "origin", "main")
	there := filepath.Join(t.TempDir(), "checkout")
	testGit(t, repo, "clone", "--quiet", "-b", "main", origin, there)
	if _, err := remote.cl.CreateProject(remote.ctx, protocol.CreateProjectRequest{Path: there}); err != nil {
		t.Fatal(err)
	}
	host := linkHost(t, d, remote, buildServer)
	if out, err := runCLI(t, "--host", d.Addr(), "cluster", "load"); err != nil || strings.Contains(out, "LABELS") || strings.Contains(out, "TAINTS") {
		t.Errorf("the table without labels is\n%s%v", out, err)
	}
	cfg, err := remote.cl.GetDaemonConfig(remote.ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Placement.Labels, cfg.Placement.Taints = map[string]string{"gpu": "yes"}, []string{"ci"}
	if _, err := remote.cl.SetDaemonConfig(remote.ctx, cfg); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) string {
		t.Helper()
		return cliJSON[struct{ SessionID, Status, Host string }](t, d.Addr(), append([]string{"run", "--on", "auto", "--cwd", repo, "--provider", "demo", "Say hello"}, args...)...).Host
	}
	if got := run("--node-selector", "gpu=yes", "--toleration", "slow,ci"); got != host.ID {
		t.Errorf("work for the gpu ran on %q", got)
	}
	if got := run(); got != "" {
		t.Errorf("work without a toleration ran on %q", got)
	}
	st := cliJSON[protocol.PlacementStatus](t, d.Addr(), "cluster", "load")
	if c := st.Hosts[1].Load.Caps; c.Labels["gpu"] != "yes" || c.Labels["os"] == "" || c.Labels["arch"] == "" || len(c.Taints) != 1 || st.Hosts[1].Reason != protocol.PlacementTaint {
		t.Errorf("cluster load: %+v", st.Hosts[1])
	}
	out, err := runCLI(t, "--host", d.Addr(), "cluster", "load")
	if err != nil || !strings.Contains(out, "LABELS") || !strings.Contains(out, "TAINTS") || !strings.Contains(out, "gpu=yes") || !strings.Contains(out, "no: has the taint ci") || strings.Contains(out, "arch=") {
		t.Errorf("the table is\n%s%v", out, err)
	}

	task := []string{"control", "register", "PROJ-1", "Say hello", "--cwd", repo, "--provider", "demo"}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"run", "--on", "auto", "--cwd", repo, "Say hello", "--node-selector", "gpu=no"}, "lacks the label gpu=no"},
		{[]string{"run", "--on", "auto", "--cwd", repo, "Say hello", "--node-selector", "gpu=yes"}, "has the taint ci"},
		{[]string{"run", "Say hello", "--node-selector", "gpu=yes"}, "need --on auto"},
		{[]string{"run", "Say hello", "--toleration", "ci"}, "need --on auto"},
		{[]string{"run", "--on", "auto", "Say hello", "--node-selector", "gpu"}, "key=value"},
		{[]string{"run", "--on", "auto", "Say hello", "--toleration", "=x"}, "--toleration"},
		{append(task, "--toleration", "ci"), "need --on auto"},
	} {
		if err := runCLIError(d.Addr(), tc.args...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestCLISetsHostLabelsAndTaints(t *testing.T) {
	home := t.TempDir()
	set := func(args ...string) error {
		_, err := runCLI(t, append([]string{"--home", home, "daemon", "config", "set"}, args...)...)
		return err
	}
	placement := func() protocol.PlacementConfig {
		t.Helper()
		mgr, err := config.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		return mgr.Config().Placement
	}
	for _, args := range [][]string{{"placement.max_sessions", "3"}, {"placement.labels", "gpu=yes, zone=home"}, {"placement.taints", "ci,team=web"}} {
		if err := set(args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if p := placement(); protocol.FormatHostLabels(p.Labels) != "gpu=yes,zone=home" || strings.Join(p.Taints, " ") != "ci team=web" || p.MaxSessions != 3 {
		t.Errorf("set %+v", p)
	}
	for _, args := range [][]string{{"placement.labels", "gpu"}, {"placement.labels", "a=1,a=2"}, {"placement.taints", "=x"}, {"placement.taints", "[a b]"}} {
		if set(args...) == nil {
			t.Errorf("accepted %v", args)
		}
	}
	for _, args := range [][]string{{"placement.labels", "{zone: work}"}, {"placement.taints", "[night]"}} {
		if err := set(args...); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	if p := placement(); protocol.FormatHostLabels(p.Labels) != "zone=work" || strings.Join(p.Taints, " ") != "night" {
		t.Errorf("set as YAML: %+v", p)
	}
	for _, key := range []string{"placement.labels", "placement.taints"} {
		if err := set(key, ""); err != nil {
			t.Errorf("clear %s: %v", key, err)
		}
	}
	if p := placement(); len(p.Labels)+len(p.Taints) != 0 || p.MaxSessions != 3 {
		t.Errorf("cleared to %+v", p)
	}
}

// A daemon that is replaced while kaji run waits for a host ends neither the command nor the work: the command says why it waits, comes back by itself and starts one session.
func TestCLIRunGoesOnAfterADaemonRestart(t *testing.T) {
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", MachineLoad: machineAt(95)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	addr := d.Addr()
	repo, _ := newShipRepo(t)

	said, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = said
	defer func() { os.Stderr = stderr; _ = said.Close() }()
	read := func() string { b, _ := os.ReadFile(said.Name()); return string(b) }

	restarted := make(chan *server.Daemon, 1)
	go func() {
		defer close(restarted)
		for end := time.Now().Add(30 * time.Second); !strings.Contains(read(), "Queued"); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				break
			}
		}
		d.Close()
		if next, err := server.Start(server.Options{HomeDir: home, ListenAddr: addr, MachineLoad: machineAt(5)}); err == nil {
			restarted <- next
		}
	}()
	res := cliJSON[struct{ SessionID string }](t, addr, "run", "--on", "auto", "--cwd", repo, "--provider", "demo", "Say hello")
	next := <-restarted
	if next == nil {
		t.Fatal("the daemon did not start again")
	}
	t.Cleanup(next.Close)
	if out := read(); !strings.Contains(out, "Queued") || !strings.Contains(out, "80%") || !strings.Contains(out, "The daemon went away") {
		t.Errorf("the command said %q", out)
	}
	list := cliJSON[[]protocol.SessionSnapshot](t, addr, "ls")
	if len(list) != 1 || list[0].ID != res.SessionID {
		t.Errorf("sessions %+v, want only %s", list, res.SessionID)
	}
}

// With --no-wait a run that has to wait for a host is left to the daemon, and the command says which task it is.
func TestCLINoWaitLeavesAQueuedRun(t *testing.T) {
	var free atomic.Bool
	busy, idle := machineAt(95), machineAt(5)
	d := startLoadedCLIDaemon(t, func() protocol.MachineStatus {
		if free.Load() {
			return idle()
		}
		return busy()
	})
	repo, _ := newShipRepo(t)
	res := cliJSON[struct{ SessionID, TaskID, Status string }](t, d.Addr(), "run", "--on", "auto", "--no-wait", "--cwd", repo, "--provider", "demo", "Say hello")
	if res.Status != "queued" || res.SessionID != "" || res.TaskID == "" {
		t.Fatalf("run --no-wait without a free host = %+v", res)
	}
	if task := cliJSON[protocol.TaskRecord](t, d.Addr(), "tasks", "show", res.TaskID); task.Status != protocol.TaskQueued || task.Prompt != "Say hello" {
		t.Fatalf("task of the queued run = %+v", task)
	}
	free.Store(true)
	waitUntil(t, "the queued run to start by itself", func() bool {
		task, err := d.cl.GetTask(d.ctx, res.TaskID)
		return err == nil && task.SessionID != ""
	})
}

// The daemon keeps an environment in memory only, so work that has one would be lost with the daemon: the command stays with it although it was told not to wait, and says why.
func TestCLINoWaitStaysWithAnEnvironment(t *testing.T) {
	var free atomic.Bool
	busy, idle := machineAt(95), machineAt(5)
	d := startLoadedCLIDaemon(t, func() protocol.MachineStatus {
		if free.Load() {
			return idle()
		}
		return busy()
	})
	repo, _ := newShipRepo(t)
	said, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = said
	defer func() { os.Stderr = stderr; _ = said.Close() }()
	read := func() string { b, _ := os.ReadFile(said.Name()); return string(b) }
	go func() {
		defer free.Store(true)
		for end := time.Now().Add(20 * time.Second); !strings.Contains(read(), "--env") && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		}
	}()
	res := cliJSON[struct{ SessionID, TaskID, Status string }](t, d.Addr(), "run", "--on", "auto", "--no-wait", "--env", "GREETING=hello", "--cwd", repo, "--provider", "demo", "Say hello")
	if !free.Load() || res.SessionID == "" || res.TaskID != "" {
		t.Errorf("run --no-wait --env without a free host = %+v", res)
	}
	if out := read(); strings.Count(out, "The daemon never writes --env to disk") != 1 {
		t.Errorf("the command said %q", out)
	}
	if out := read(); !strings.Contains(out, "The work is queued as task tk-") || strings.Contains(out, "nobody waits for it here") {
		t.Errorf("the command that has to stay said %q", out)
	}
}

// Work that kaji run leaves to the daemon is a task while it still waits for a host, and the command follows it from there.
func TestCLIQueuedRunIsATask(t *testing.T) {
	var free atomic.Bool
	busy, idle := machineAt(95), machineAt(5)
	d := startLoadedCLIDaemon(t, func() protocol.MachineStatus {
		if free.Load() {
			return idle()
		}
		return busy()
	})
	repo, _ := newShipRepo(t)
	queued := make(chan []protocol.TaskRecord, 1)
	go func() {
		defer free.Store(true)
		var tasks []protocol.TaskRecord
		for end := time.Now().Add(20 * time.Second); len(tasks) == 0 && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if res, err := d.cl.ListTasks(d.ctx, protocol.TaskListRequest{}); err == nil {
				tasks = res.Tasks
			}
		}
		queued <- tasks
	}()
	res := cliJSON[struct{ SessionID, Status string }](t, d.Addr(), "run", "--on", "auto", "--cwd", repo, "--provider", "demo", "--title", "Greeting", "Say hello")
	if tasks := <-queued; len(tasks) != 1 || tasks[0].Status != protocol.TaskQueued || tasks[0].Title != "Greeting" || tasks[0].Prompt != "Say hello" {
		t.Errorf("tasks while the run waited: %+v", tasks)
	}
	if list, err := d.cl.ListSessions(d.ctx, "", true); res.Status != "completed" || err != nil || len(list) != 1 || list[0].ID != res.SessionID {
		t.Errorf("run %+v, sessions %+v, %v", res, list, err)
	}
}
