//go:build unix && !js

package plugins

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pluginRepo is a git repository that holds one plugin; release commits a version of it and returns the commit.
func pluginRepo(t *testing.T) (repo string, release func(version string) string) {
	t.Helper()
	repo = t.TempDir()
	gitRun(t, repo, "init", "-q", "-b", "main")
	release = func(version string) string {
		t.Helper()
		manifest := "id: review\nname: Review\nversion: " + version + "\nserver:\n  command: [\"sh\", \"-c\", \"exit 0\"]\n"
		if err := os.WriteFile(filepath.Join(repo, "kaji-plugin.yaml"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		gitRun(t, repo, "add", "-A")
		gitRun(t, repo, "commit", "-q", "-m", "v"+version)
		return gitRun(t, repo, "rev-parse", "HEAD")
	}
	return repo, release
}

func update(t *testing.T, mgr *Manager, req protocol.PluginUpdatePreviewRequest) protocol.PluginManifest {
	t.Helper()
	previews, err := mgr.PreviewUpdates(t.Context(), req)
	if err != nil || len(previews) != 1 || previews[0].Proposal == nil {
		t.Fatalf("preview = %+v, err=%v, want an available update", previews, err)
	}
	res := mgr.ApplyUpdates(t.Context(), []protocol.PluginUpdateProposal{*previews[0].Proposal})
	if res[0].Outcome != "updated" || res[0].Plugin == nil {
		t.Fatalf("update = %+v", res[0])
	}
	return *res[0].Plugin
}

func TestUpdateToAnAnnotatedTag(t *testing.T) {
	mgr, _ := newTestManager(t)
	repo, release := pluginRepo(t)
	release("1.0.0")
	if _, err := mgr.installGitForTest(repo, ""); err != nil {
		t.Fatal(err)
	}
	commit := release("1.1.0")
	gitRun(t, repo, "tag", "-a", "v1.1.0", "-m", "Release 1.1.0")

	req := protocol.PluginUpdatePreviewRequest{PluginID: "review", Ref: "v1.1.0"}
	if p := update(t, mgr, req); p.Version != "1.1.0" || p.Installation.Revision != commit {
		t.Fatalf("updated to %s at %s, want 1.1.0 at %s", p.Version, p.Installation.Revision, commit)
	}
	if previews, err := mgr.PreviewUpdates(t.Context(), req); err != nil || previews[0].Outcome != "up_to_date" {
		t.Fatalf("preview of the installed tag = %+v, err=%v", previews, err)
	}
}

// TestARefThatIsAnOptionIsRefused gives an option of git fetch for the ref of a plugin, which fetch would take without a word.
func TestARefThatIsAnOptionIsRefused(t *testing.T) {
	mgr, _ := newTestManager(t)
	repo, release := pluginRepo(t)
	release("1.0.0")
	const want = `invalid ref "--quiet"`
	if _, err := mgr.InstallSource(t.Context(), protocol.PluginSourceInstallRequest{Source: "file://" + repo, Ref: "--quiet"}); err == nil || err.Error() != want {
		t.Errorf("install: %v", err)
	}
	if _, err := mgr.installGitForTest(repo, ""); err != nil {
		t.Fatal(err)
	}
	release("1.1.0")
	previews, err := mgr.PreviewUpdates(t.Context(), protocol.PluginUpdatePreviewRequest{PluginID: "review", Ref: "--quiet"})
	if err != nil || len(previews) != 1 || previews[0].Outcome != "error" || previews[0].Error != want {
		t.Errorf("preview = %+v, err=%v", previews, err)
	}
	res := mgr.ApplyUpdates(t.Context(), []protocol.PluginUpdateProposal{{PluginID: "review", Kind: "git", ExpectedRevision: gitRun(t, repo, "rev-parse", "HEAD~1"), TargetRevision: "--quiet"}})
	if res[0].Outcome != "failed" || res[0].Error != want {
		t.Errorf("update = %+v", res[0])
	}
}

func TestUpdatingADisabledPluginDoesNotStartIt(t *testing.T) {
	mgr, _ := newTestManager(t)
	repo, release := pluginRepo(t)
	release("1.0.0")
	if _, err := mgr.installGitForTest(repo, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SetEnabled("review", false); err != nil {
		t.Fatal(err)
	}
	mgr.SetGlobalEnabled(true)
	release("1.1.0")
	if p := update(t, mgr, protocol.PluginUpdatePreviewRequest{PluginID: "review"}); p.Enabled || p.Version != "1.1.0" {
		t.Fatalf("updated plugin = %s, enabled=%v", p.Version, p.Enabled)
	}
	logs, err := mgr.Logs("review", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range logs {
		if strings.HasPrefix(l.Text, "loading: ") {
			t.Fatalf("the update ran the disabled plugin: %q", l.Text)
		}
	}
}

func TestPluginListIsCurrentAfterAChangeDuringARead(t *testing.T) {
	mgr, _ := newTestManager(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte("id: toggle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.InstallFromDirectory(dir); err != nil {
		t.Fatal(err)
	}
	for i := range 2000 {
		enabled := i%2 == 1
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				mgr.invalidatePluginCache()
				if _, _, err := mgr.listPluginsCached(); err != nil {
					t.Error(err)
				}
			})
		}
		if _, err := mgr.SetEnabled("toggle", enabled); err != nil {
			t.Fatal(err)
		}
		wg.Wait()
		if p, ok := mgr.get("toggle"); !ok || p.Enabled != enabled {
			t.Fatalf("round %d: the plugin is listed as enabled=%v after it was set to %v", i, p.Enabled, enabled)
		}
	}
}

func TestRunToolStopsWithWhatItStarted(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	// The background child keeps the output pipe open after the shell is gone.
	_, err := runTool(ctx, t.TempDir(), "sh", "-c", "sleep 30 & wait")
	if took := time.Since(start); err == nil || took > 20*time.Second {
		t.Fatalf("returned after %s with %v", took, err)
	}
}

func TestExitOfAPluginServerIsSeenWhileItsChildRuns(t *testing.T) {
	mgr, _ := newTestManager(t)
	mgr.SetGlobalEnabled(true)
	dir := t.TempDir()
	for name, body := range map[string]string{
		"kaji-plugin.yaml": "id: lingering\nname: Lingering\nversion: 1.0.0\nserver:\n  command: [\"sh\", \"server.sh\"]\n",
		"server.sh":        "read -r init\necho '{\"type\":\"ready\"}'\nread -r go\nsleep 30 &\nexit 3\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := mgr.InstallFromDirectory(dir); err != nil {
		t.Fatal(err)
	}
	proc := mgr.process("lingering")
	if proc == nil {
		t.Fatal("the plugin server is not running")
	}
	t.Cleanup(func() { procgroup.Kill(proc.cmd) })
	if err := proc.send(map[string]any{"type": "settings.changed"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-proc.done:
	case <-time.After(20 * time.Second):
		t.Fatal("the plugin still counts as running after its server exited")
	}
	if status, reason := proc.currentStatus(); status != protocol.PluginStatusFailed || !strings.Contains(reason, "exit status 3") {
		t.Fatalf("status = %q, %q", status, reason)
	}
}

// A plugin installed from a branch is updated from that branch, not moved to the repository's default one.
func TestUpdateFollowsTheInstalledRef(t *testing.T) {
	mgr, _ := newTestManager(t)
	repo, release := pluginRepo(t)
	release("1.0.0")
	gitRun(t, repo, "checkout", "-q", "-b", "beta")
	release("2.0.0-beta.1")
	remote := "file://" + repo
	st, err := mgr.stageGit(t.Context(), remote, "beta", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.activate(st, "review", &protocol.PluginInstallation{Kind: "git", Spec: remote, Remote: remote, Ref: "beta"}, true); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "checkout", "-q", "main")
	release("1.0.1")

	req := protocol.PluginUpdatePreviewRequest{PluginID: "review"}
	if previews, err := mgr.PreviewUpdates(t.Context(), req); err != nil || previews[0].Outcome != "up_to_date" {
		t.Fatalf("preview while the branch stands still = %+v, err=%v", previews, err)
	}
	gitRun(t, repo, "checkout", "-q", "beta")
	commit := release("2.0.0-beta.2")
	gitRun(t, repo, "checkout", "-q", "main")
	if p := update(t, mgr, req); p.Installation.Revision != commit || p.Installation.Ref != "beta" {
		t.Fatalf("updated to %s (%s) from %q, want %s from beta", p.Version, p.Installation.Revision, p.Installation.Ref, commit)
	}
}

// An update that cannot be registered leaves the installed version in place and at work.
func TestFailedUpdateKeepsTheInstalledVersion(t *testing.T) {
	mgr, _ := newTestManager(t)
	mgr.SetGlobalEnabled(true)
	repo, _ := pluginRepo(t)
	manifest := func(version string) string {
		return "id: review\nname: Review\nversion: " + version + "\nserver:\n  command: [\"sh\", \"server.sh\"]\n"
	}
	for name, body := range map[string]string{"kaji-plugin.yaml": manifest("1.0.0"), "server.sh": "read -r init\necho '{\"type\":\"ready\"}'\nexec sleep 60\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-q", "-m", "v1.0.0")
	installed, err := mgr.installGitForTest(repo, "")
	if err != nil {
		t.Fatal(err)
	}
	st, err := mgr.stageGit(t.Context(), "file://"+repo, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.pluginDir, "kaji-plugin.yaml"), []byte("id: ["), 0o644); err != nil {
		t.Fatal(err)
	}
	inst := *installed.Installation
	if _, err := mgr.activate(st, "review", &inst, true); err == nil {
		t.Fatal("a checkout with a broken manifest was installed")
	}
	if got, err := os.ReadFile(filepath.Join(installed.Path, "kaji-plugin.yaml")); err != nil || string(got) != manifest("1.0.0") {
		t.Errorf("the installed manifest is now %q, err = %v", got, err)
	}
	if proc := mgr.process("review"); proc == nil || !proc.alive() {
		t.Error("the installed version no longer runs")
	}
	if left, _ := filepath.Glob(filepath.Join(mgr.pluginsRoot(), "*.old-*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

// A plugin server that no longer reads its input fills the pipe, which must hold up neither a caller past its deadline nor the end of the plugin.
func TestPluginThatStopsReadingHoldsNobodyUp(t *testing.T) {
	mgr, _ := newTestManager(t)
	mgr.SetGlobalEnabled(true)
	dir := t.TempDir()
	for name, body := range map[string]string{
		"kaji-plugin.yaml": "id: deaf\nname: Deaf\nversion: 1.0.0\nserver:\n  command: [\"sh\", \"server.sh\"]\n",
		"server.sh":        "read -r init\necho '{\"type\":\"ready\"}'\nexec sleep 60\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := mgr.InstallFromDirectory(dir); err != nil {
		t.Fatal(err)
	}
	proc := mgr.process("deaf")
	if proc == nil {
		t.Fatal("the plugin server is not running")
	}
	t.Cleanup(func() { procgroup.Kill(proc.cmd) })

	for range 2 {
		called := make(chan error, 1)
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		go func() {
			_, err := proc.call(ctx, map[string]any{"type": "hook", "input": strings.Repeat("x", 1<<20)})
			called <- err
		}()
		select {
		case err := <-called:
			if err == nil {
				t.Fatal("a call that was never read succeeded")
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the call outlived its deadline")
		}
	}

	stopped := make(chan struct{})
	go func() { mgr.stopPlugin("deaf"); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(pluginStopGrace + 10*time.Second):
		t.Fatal("the plugin could not be stopped")
	}
}

// A plugin writes the input schemas of its tools itself: one that leaves the type out works, and one that MCP refuses is an error of the plugin.
func TestToolSchemasOfAPlugin(t *testing.T) {
	mgr, _ := newTestManager(t)
	mgr.SetToolsBaseURL("http://127.0.0.1:1")
	for schema, ok := range map[string]bool{
		``:                                       true,
		`null`:                                   true,
		`{}`:                                     true,
		`{"properties":{"a":{"type":"string"}}}`: true,
		`{"type":"string"}`:                      false,
		`[]`:                                     false,
	} {
		_, err := mgr.tools.attach("p", toolSession{ID: "se-1"}, []ToolContribution{{Name: "add", InputSchema: json.RawMessage(schema)}})
		if (err == nil) != ok || err != nil && !strings.Contains(err.Error(), "add") {
			t.Errorf("schema %q: err = %v", schema, err)
		}
	}
}
