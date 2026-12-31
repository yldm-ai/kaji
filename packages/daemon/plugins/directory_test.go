//go:build unix && !js

package plugins

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The list in the repository is right, and every plugin of this repository is in it as its manifest describes it and has nothing that runs.
func TestTheDirectoryFitsItsPlugins(t *testing.T) {
	list, err := parseDirectory(bundledDirectory)
	if err != nil || len(list) == 0 {
		t.Fatalf("%d entries, %v", len(list), err)
	}
	root := filepath.Join("..", "..", "..")
	listed := map[string]bool{}
	for _, e := range list {
		src, err := ParseSource(e.Source)
		if err != nil {
			t.Fatal(err)
		}
		if src.Remote != ownRemote {
			continue
		}
		listed[src.Subdir] = true
		dir := filepath.Join(root, filepath.FromSlash(src.Subdir))
		m, err := loadManifest(dir)
		if err != nil {
			t.Fatal(err)
		}
		if m.ID != e.ID || m.Name != e.Name || m.Description != e.Description || m.Author != e.Author || m.Version == "" {
			t.Errorf("%s says %q, %q, %q by %q; the directory %q, %q, %q by %q", dir, m.ID, m.Name, m.Description, m.Author, e.ID, e.Name, e.Description, e.Author)
		}
		if len(m.Commands) == 0 || !onlyText(dir, m) {
			t.Errorf("%s has no command, or runs something", dir)
		}
	}
	folders, err := os.ReadDir(filepath.Join(root, "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range folders {
		if f.IsDir() && !listed["plugins/"+f.Name()] {
			t.Errorf("plugins/%s is not in the directory", f.Name())
		}
	}
}

func TestDirectoryLeavesOutWhatNobodyReviewed(t *testing.T) {
	const commit = "0123456789abcdef0123456789abcdef01234567"
	entry := func(id, source, ref string) string {
		return fmt.Sprintf("  - {id: %s, name: %s, description: Does it., author: Ann, source: %q, ref: %q}\n", id, id, source, ref)
	}
	for _, c := range []struct{ entry, want string }{
		{entry("a", "git:ann/a", "main"), "full commit"},
		{entry("a", "git:ann/a", commit[:12]), "full commit"},
		{entry("a", "git:ann/a", ""), "full commit"},
		{entry("a", "npm:a@1.0.0", commit), "git:owner/repo"},
		{entry("a", "/tmp/a", commit), "git:owner/repo"},
		{entry("a", "https://github.com/ann/a.git", commit), "git:owner/repo"},
		{entry("a", "git:https://example.com/a.git", commit), "git:owner/repo"},
		{entry("'../a'", "git:ann/a", commit), "ID"},
		{entry("antigravity-provider", "git:ann/a", commit), "ID"},
		{"  - {id: a, name: A, author: Ann, source: 'git:ann/a', ref: " + commit + "}\n", "description"},
		{entry("ok", "git:ann/a", commit), "twice"},
	} {
		list, err := parseDirectory([]byte("plugins:\n" + entry("ok", "git:ann/ok:tools/ok", commit) + c.entry))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.entry, err, c.want)
		}
		if len(list) != 1 || list[0].ID != "ok" || list[0].Website != "https://github.com/ann/ok/tree/"+commit+"/tools/ok" {
			t.Errorf("%s: left %+v", c.entry, list)
		}
	}
}

func TestDirectoryIsReadAnewAndWorksOffline(t *testing.T) {
	mgr, _ := newTestManager(t)
	answer := "plugins:\n  - {id: standup, name: Newer, description: Does it., author: Kaji, source: 'git:yldm-ai/kaji:plugins/standup'}\n"
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		fmt.Fprint(w, answer)
	}))
	defer srv.Close()
	mgr.DirectoryURL = srv.URL
	if got := mgr.Directory(t.Context()); got.Offline || len(got.Entries) != 1 || got.Entries[0].Name != "Newer" {
		t.Fatalf("%+v", got)
	}
	bundled, _ := parseDirectory(bundledDirectory)
	for what, change := range map[string]func(){
		"an error":       func() { status = http.StatusNotFound },
		"something else": func() { status, answer = http.StatusOK, "<html>" },
		"no answer":      srv.Close,
	} {
		change()
		if got := mgr.Directory(t.Context()); !got.Offline || len(got.Entries) != len(bundled) {
			t.Fatalf("after %s: %+v", what, got)
		}
		status, answer = http.StatusOK, "plugins: []"
	}
}

// folderRepo is a repository with a plugin in a folder and other files, which git finds where GitHub would have owner/repo.
func folderRepo(t *testing.T, remote string) (commit func(files map[string]string) string) {
	t.Helper()
	repo := t.TempDir()
	gitRun(t, repo, "init", "-q", "-b", "main")
	gitRun(t, repo, "config", "uploadpack.allowFilter", "true")
	gitRun(t, repo, "config", "uploadpack.allowAnySHA1InWant", "true")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.file://"+repo+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", remote)
	return func(files map[string]string) string {
		t.Helper()
		for name, body := range files {
			path := filepath.Join(repo, name)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		gitRun(t, repo, "add", "-A")
		gitRun(t, repo, "commit", "-q", "-m", "change")
		return gitRun(t, repo, "rev-parse", "HEAD")
	}
}

func textPlugin(version string) string {
	return "id: review\nname: Review\nversion: " + version + "\ncommands:\n  - {name: review-it, description: Review, template: Look at it}\n"
}

func previewOf(t *testing.T, mgr *Manager) protocol.PluginUpdatePreview {
	t.Helper()
	p, err := mgr.PreviewUpdates(t.Context(), protocol.PluginUpdatePreviewRequest{PluginID: "review"})
	if err != nil || len(p) != 1 {
		t.Fatalf("%+v, %v", p, err)
	}
	return p[0]
}

// A plugin of the directory runs the commit that was reviewed and follows the directory, not its repository.
func TestListedPluginFollowsTheDirectory(t *testing.T) {
	mgr, _ := newTestManager(t)
	commit := folderRepo(t, "https://github.com/ann/tools.git")
	first := commit(map[string]string{"plugins/review/kaji-plugin.yaml": textPlugin("1.0.0"), "app/big.bin": "big"})
	second := commit(map[string]string{"plugins/review/kaji-plugin.yaml": textPlugin("1.1.0")})
	commit(map[string]string{"plugins/review/kaji-plugin.yaml": textPlugin("2.0.0-unread")})
	ref := first
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "plugins:\n  - {id: review, name: Review, description: Reviews., author: Ann, source: 'git:ann/tools:plugins/review', ref: %s}\n", ref)
	}))
	defer srv.Close()
	mgr.DirectoryURL = srv.URL

	list := mgr.Directory(t.Context())
	if list.Offline || len(list.Entries) != 1 {
		t.Fatalf("%+v", list)
	}
	p, err := mgr.InstallSource(t.Context(), list.Entries[0].InstallRequest())
	if err != nil {
		t.Fatal(err)
	}
	if p.Version != "1.0.0" || p.Installation.Revision != first {
		t.Fatalf("installed %s at %s", p.Version, p.Installation.Revision)
	}
	if _, err := os.Stat(filepath.Join(p.Installation.Root, "src", "app")); !os.IsNotExist(err) {
		t.Fatalf("the rest of the repository was fetched as well: %v", err)
	}
	if pv := previewOf(t, mgr); pv.Outcome != "up_to_date" {
		t.Fatalf("%+v", pv)
	}
	ref = second
	if p := update(t, mgr, protocol.PluginUpdatePreviewRequest{PluginID: "review"}); p.Version != "1.1.0" || p.Installation.Ref != second {
		t.Fatalf("updated to %s, following %s", p.Version, p.Installation.Ref)
	}
	if pv := previewOf(t, mgr); pv.Outcome != "up_to_date" {
		t.Fatalf("%+v", pv)
	}
}

// In a repository with more in it, only a change of the plugin's own folder is an update.
func TestChangesElsewhereAreNoUpdate(t *testing.T) {
	mgr, _ := newTestManager(t)
	commit := folderRepo(t, "https://github.com/ann/tools.git")
	commit(map[string]string{"plugins/review/kaji-plugin.yaml": textPlugin("1.0.0"), "app/a.txt": "1"})
	if _, err := mgr.InstallSource(t.Context(), protocol.PluginSourceInstallRequest{Source: "git:ann/tools:plugins/review"}); err != nil {
		t.Fatal(err)
	}
	commit(map[string]string{"app/a.txt": "2"})
	if pv := previewOf(t, mgr); pv.Outcome != "up_to_date" {
		t.Fatalf("%+v", pv)
	}
	commit(map[string]string{"plugins/review/kaji-plugin.yaml": textPlugin("1.1.0")})
	if p := update(t, mgr, protocol.PluginUpdatePreviewRequest{PluginID: "review"}); p.Version != "1.1.0" {
		t.Fatalf("updated to %s", p.Version)
	}
}

// A plugin that runs something may use the rest of its repository, so it gets all of it, and any change there is an update.
func TestPluginThatRunsGetsItsWholeRepository(t *testing.T) {
	mgr, _ := newTestManager(t)
	commit := folderRepo(t, "https://github.com/ann/tools.git")
	manifest := textPlugin("1.0.0") + "build:\n  - [\"sh\", \"-c\", \"cp ../../shared/lib.txt lib.txt\"]\n"
	commit(map[string]string{"plugins/review/kaji-plugin.yaml": manifest, "shared/lib.txt": "shared"})
	p, err := mgr.InstallSource(t.Context(), protocol.PluginSourceInstallRequest{Source: "git:ann/tools:plugins/review"})
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(p.Path, "lib.txt")); err != nil || string(b) != "shared" {
		t.Fatalf("%q, %v", b, err)
	}
	commit(map[string]string{"shared/lib.txt": "newer"})
	if pv := previewOf(t, mgr); pv.Outcome != "available" {
		t.Fatalf("%+v", pv)
	}
}

func TestAFolderTakesThePlaceOfACheckout(t *testing.T) {
	mgr, _ := newTestManager(t)
	commit := folderRepo(t, "https://github.com/ann/tools.git")
	commit(map[string]string{"plugins/review/kaji-plugin.yaml": textPlugin("1.0.0")})
	p, err := mgr.InstallSource(t.Context(), protocol.PluginSourceInstallRequest{Source: "git:ann/tools:plugins/review"})
	if err != nil {
		t.Fatal(err)
	}
	checkout := p.Installation.Root
	// The checkout itself, installed as a folder, stays.
	if _, err := mgr.InstallFromDirectory(p.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.Path); err != nil {
		t.Fatalf("the installed folder is gone: %v", err)
	}
	if _, err := mgr.InstallSource(t.Context(), protocol.PluginSourceInstallRequest{Source: "git:ann/tools:plugins/review"}); err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "kaji-plugin.yaml"), []byte(textPlugin("2.0.0")), 0o644); err != nil {
		t.Fatal(err)
	}
	if p, err = mgr.InstallFromDirectory(folder); err != nil || p.Version != "2.0.0" {
		t.Fatalf("installed %s, %v", p.Version, err)
	}
	if _, err := os.Stat(checkout); !os.IsNotExist(err) {
		t.Errorf("the checkout that the folder replaced is still there: %v", err)
	}
}
