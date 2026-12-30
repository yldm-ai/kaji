//go:build !js

package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/repo/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIImportsAndSyncsAProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GH_CONFIG_DIR", filepath.Join(home, "gh"))
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	gh := githubtest.New(t)
	gh.AddGitRepo(t, "acme/shop", "The web store")
	gh.AddRepo("mona/notes", "")
	opts := server.Options{GitHub: &server.GitHubOptions{WebURL: gh.URL, APIURL: gh.APIURL()}}
	d, remote := startCLIDaemonWith(t, opts), startCLIDaemonWith(t, opts)
	linkHost(t, d, remote, "Build Server")
	addr := d.Addr()

	cliFails(t, addr, "not signed in", "project", "repos")
	cliFails(t, addr, "--client-id", "project", "github", "login")
	gh.Answer("access_denied")
	cliFails(t, addr, "refused on GitHub", "project", "github", "login", "--client-id", githubtest.ClientID)
	gh.Approve()
	// The client ID was kept.
	if st := cliJSON[protocol.GitHubStatus](t, addr, "project", "github", "login"); !st.Connected || st.Login != githubtest.Login {
		t.Fatalf("login: %+v", st)
	}
	if out := runCLICapture(t, addr, "project", "github", "status"); strings.Contains(out, githubtest.Token) || !strings.Contains(out, githubtest.Login) {
		t.Fatalf("status: %s", out)
	}
	if repos := cliJSON[[]protocol.ForgeRepoSummary](t, addr, "project", "repos", "web", "store"); len(repos) != 1 || repos[0].FullName != "acme/shop" {
		t.Fatalf("repos: %+v", repos)
	}

	imported := cliJSON[protocol.ProjectImportResponse](t, addr, "project", "import", gh.URL+"/acme/shop")
	if imported.Existing || imported.Project.Name != "shop" {
		t.Fatalf("import: %+v", imported)
	}
	if list := cliJSON[[]protocol.Project](t, addr, "project", "ls"); len(list) != 1 || list[0].ID != imported.Project.ID {
		t.Fatalf("ls: %+v", list)
	}

	// One of an organization that cannot be cloned does not keep the others from it.
	gh.AddGitRepo(t, "acme/ledger", "Accounts")
	gh.AddRepo("acme/empty", "")
	if repos := cliJSON[[]protocol.ForgeRepoSummary](t, addr, "project", "repos", "--org", "ACME", "--refresh"); len(repos) != 3 {
		t.Fatalf("repos of the organization: %+v", repos)
	}
	cliFails(t, addr, "1 of 3 repositories were not imported", "project", "import", "--org", "acme", "--all")
	if list := cliJSON[[]protocol.Project](t, addr, "project", "ls"); len(list) != 2 {
		t.Fatalf("ls after the organization: %+v", list)
	}
	cliFails(t, addr, "does not belong to acme", "project", "import", "--org", "acme", "mona/notes")
	cliFails(t, addr, "--all needs --org", "project", "import", "--all")

	cliFails(t, addr, "no access", "project", "sync", imported.Project.ID, "--to", "Build Server")
	runCLICapture(t, addr, "project", "github", "login", "--client-id", githubtest.ClientID, "--on", "Build Server")
	synced := cliJSON[protocol.ProjectSyncResponse](t, addr, "project", "sync", imported.Project.ID, "--to", "Build Server")
	if synced.Existing || synced.Host.Name != "Build Server" {
		t.Fatalf("sync: %+v", synced)
	}
	if list := cliJSON[[]protocol.Project](t, addr, "project", "ls", "--on", "Build Server"); len(list) != 1 || list[0].Path != synced.Project.Path {
		t.Fatalf("ls on the other host: %+v", list)
	}

	runCLICapture(t, addr, "project", "github", "logout")
	cliFails(t, addr, "not signed in", "project", "repos")

	dir := t.TempDir()
	if added := cliJSON[[]protocol.Project](t, addr, "project", "add", dir); len(added) != 1 || added[0].Path != dir {
		t.Fatalf("add: %+v", added)
	}
}
