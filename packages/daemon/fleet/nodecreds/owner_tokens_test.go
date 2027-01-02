//go:build !js

package nodecreds

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// oldNode is a host whose daemon does not know tokens of further owners.
type oldNode struct{ *world }

func (o oldNode) Call(ctx context.Context, id, msgType string, req, out any) error {
	err := o.world.Call(ctx, id, msgType, req, out)
	if resp, ok := out.(*protocol.NodePrepareResponse); ok {
		resp.SupportsOwnerTokens = false
	}
	return err
}

type reducedAccess struct {
	repo string
	lost []string
}

// newOwnersWorld is a host that works for acme, with an app that is installed for acme and for other.
func newOwnersWorld(t *testing.T) (*world, *fakeGitHubApp, *[]reducedAccess) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the scripts need a POSIX shell")
	}
	w := newWorld(t)
	w.node.o.GHDir = filepath.Join(w.home, ".config", "gh")
	w.node.o.CheckGH = func(context.Context, string) bool { return false }
	app := &fakeGitHubApp{write: true, byInst: map[int64][]string{1: {"acme/app"}, 2: {"other/tool", "other/more"}}, owners: []string{"acme", "other"}}
	w.m.o.GitHubTokens = app
	w.settings, _ = protocol.NodeCredentialsConfig{GitHubApp: protocol.CloudGitHubApp{ID: 42, KeyFile: "/key.pem"}}.Resolve()
	w.mine = []string{"https://github.com/Acme/App.git"}
	var told []reducedAccess
	w.m.o.OnReduced = func(c protocol.NodeCredential, lost []string) { told = append(told, reducedAccess{c.Scope, lost}) }
	return w, app, &told
}

func (w *world) state() *nodeState {
	w.m.mu.Lock()
	defer w.m.mu.Unlock()
	return w.m.nodes["kaji-n1"]
}

func (w *world) openRepos(repos ...string) {
	w.t.Helper()
	if err := w.m.OpenRepos(w.t.Context(), "host-1", repos); err != nil {
		w.t.Fatal(err)
	}
}

// gitHas checks which token Git takes for a repository.
func (w *world) gitHas(repo, token string) {
	w.t.Helper()
	if out := gitCredentialFill(w.t, w.home, repo); !strings.Contains(out, "password="+token+"\n") {
		w.t.Errorf("git takes for %s: %q, want %s", repo, out, token)
	}
}

// Work that names a repository of another owner used to take the one write token of the host away from all other sessions there.
func TestAHostKeepsWriteAccessToEveryOwner(t *testing.T) {
	w, app, told := newOwnersWorld(t)
	w.round()
	w.openRepos("Other/Tool")
	w.gitHas("Acme/App.git", "ghs_token_1")
	w.gitHas("other/tool.git", "ghs_token_2")
	w.gitHas("Other/Tool", "ghs_token_2")
	if b, _ := os.ReadFile(w.node.ghHostsFile()); !strings.Contains(string(b), "oauth_token: ghs_token_1\n") {
		t.Errorf("gh is signed in with %s", b)
	}
	cmd := exec.Command("git", "ls-remote", "--get-url", "git@github.com:other/tool.git")
	cmd.Dir, cmd.Env = w.home, append(os.Environ(), "HOME="+w.home)
	if out, err := cmd.Output(); err != nil || strings.TrimSpace(string(out)) != "https://github.com/other/tool.git" {
		t.Errorf("git goes to %q, %v", out, err)
	}

	// Naming either of them again asks for no other token.
	w.openRepos("Acme/App")
	w.openRepos("Other/Tool")
	if len(app.issued) != 2 {
		t.Errorf("%d tokens were issued", len(app.issued))
	}
	// One more repository of that owner comes with its next token.
	w.openRepos("other/more")
	w.gitHas("other/tool", "ghs_token_3")
	w.gitHas("other/more", "ghs_token_3")

	// Both are renewed.
	n := w.state()
	n.gitHub.ExpiresAt = time.Now().Add(20 * time.Minute)
	other := n.owners["other"]
	other.ExpiresAt = time.Now().Add(20 * time.Minute)
	n.owners["other"] = other
	w.round()
	w.gitHas("acme/app", "ghs_token_4")
	w.gitHas("other/tool", "ghs_token_5")

	// A restart of the control computer forgets its tokens, and not who has to have one, also where every host may read the repository.
	w.settings.ReadRepos = []string{"other/more"}
	w.m.mu.Lock()
	w.m.nodes = map[string]*nodeState{}
	w.m.mu.Unlock()
	w.round()
	w.gitHas("acme/app", "ghs_token_6")
	w.gitHas("other/more", "ghs_token_7")
	if len(*told) > 0 {
		t.Errorf("access was reported as lost: %v", *told)
	}

	w.settings.GitHubOff = true
	w.round()
	if !slices.Contains(app.revoked, "ghs_token_6") || !slices.Contains(app.revoked, "ghs_token_7") {
		t.Errorf("revoked %v", app.revoked)
	}
	w.round()
	if _, err := os.Stat(w.node.ownerTokenFile("other")); !os.IsNotExist(err) {
		t.Errorf("the token of the other owner is still there: %v", err)
	}
}

func TestGHTakesTheTokenOfTheOwnerItIsUsedFor(t *testing.T) {
	w, _, _ := newOwnersWorld(t)
	w.node.o.Has = func(string) bool { return true }
	// As on a computer where Kaji installed gh, and where the profile of the shell puts that folder first.
	bin := filepath.Join(w.home, ".local", "bin")
	program := "#!/bin/sh\necho \"token=$GH_TOKEN args=$*\"\n"
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(program), 0o755); err != nil {
		t.Fatal(err)
	}
	w.round()
	w.openRepos("other/tool")

	checkout := func(url string) string {
		dir := t.TempDir()
		for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", url}} {
			if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("%s: %v", out, err)
			}
		}
		return dir
	}
	acme, other := checkout("git@github.com:acme/app.git"), checkout("https://github.com/Other/Tool.git")
	const theirs = "ghs_token_2"
	// Another gh comes later on the PATH, and has to stay second. None of them is the one of this computer.
	second := t.TempDir()
	if err := os.WriteFile(filepath.Join(second, "gh"), []byte("#!/bin/sh\necho second\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	paths := []string{bin + ":" + second + ":/usr/bin:/bin"}
	for _, tc := range []struct {
		dir   string
		env   string
		args  []string
		token string
	}{
		{acme, "", []string{"pr", "comment", "1", "--body", "https://github.com/other/tool"}, ""},
		{acme, "", []string{"pr", "view", "-R", "other/tool"}, theirs},
		{acme, "", []string{"pr", "view", "-RGitHub.com/other/tool"}, ""},
		{acme, "", []string{"pr", "view", "--repo=github.com/Other/Tool"}, theirs},
		{acme, "", []string{"pr", "view", "https://github.com/other/tool/pull/3"}, theirs},
		{acme, "", []string{"api", "repos/other/tool/issues"}, theirs},
		{acme, "", []string{"api", "/repos/other/tool"}, theirs},
		{acme, "", []string{"api", "graphql", "-f", "owner=other"}, theirs},
		{acme, "", []string{"repo", "view", "other/tool"}, theirs},
		{acme, "GH_REPO=other/tool", []string{"pr", "list"}, theirs},
		{acme, "GH_TOKEN=mine", []string{"pr", "view", "-R", "other/tool"}, "mine"},
		{acme, "GH_CONFIG_DIR=/elsewhere", []string{"pr", "view", "-R", "other/tool"}, ""},
		{acme, "", []string{"auth", "token"}, ""},
		{other, "", []string{"pr", "create"}, theirs},
		{other, "", []string{"pr", "view", "-R", "acme/app"}, ""},
		{w.home, "", []string{"api", "user"}, ""},
	} {
		for _, path := range paths {
			cmd := exec.Command("sh", append([]string{"-c", `exec gh "$@"`, "sh"}, tc.args...)...)
			cmd.Dir, cmd.Env = tc.dir, []string{"HOME=" + w.home, "PATH=" + path, tc.env}
			out, err := cmd.CombinedOutput()
			if want := "token=" + tc.token + " args=" + strings.Join(tc.args, " ") + "\n"; err != nil || string(out) != want {
				t.Errorf("%s gh %q says %q, %v, want %q", tc.env, tc.args, out, err, want)
			}
		}
	}

	cmd := exec.Command(filepath.Join(GHBinDir(w.node.o.Dir), "gh"), "pr", "view", "-R", "other/tool")
	cmd.Dir, cmd.Env = acme, []string{"HOME=" + w.home, "PATH=" + GHBinDir(w.node.o.Dir) + ":" + second + ":" + bin + ":/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "second\n" {
		t.Errorf("with another gh first on the PATH: %q, %v", out, err)
	}

	if err := w.node.Clear(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(filepath.Join(bin, "gh"))
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("gh did not come back: %v, %v", info, err)
	}
	if b, _ := os.ReadFile(filepath.Join(bin, "gh")); string(b) != program {
		t.Errorf("gh is another program now: %q", b)
	}
}

func TestATokenThatMayDoLessComesLastAndIsReported(t *testing.T) {
	w, app, told := newOwnersWorld(t)
	w.round()
	w.openRepos("other/tool")
	n := w.state()
	again := func(left time.Duration) {
		n.gitHubChecked, n.ownersChecked = time.Time{}, nil
		n.gitHub.ExpiresAt = time.Now().Add(left)
		other := n.owners["other"]
		other.ExpiresAt = n.gitHub.ExpiresAt
		n.owners["other"] = other
		w.round()
	}
	app.write = false
	again(20 * time.Minute)
	if len(app.issued) != 2 || len(*told) != 0 {
		t.Fatalf("issued %d tokens, reported %v, while the old ones still worked", len(app.issued), *told)
	}
	again(5 * time.Minute)
	again(50 * time.Minute)
	slices.SortFunc(*told, func(a, b reducedAccess) int { return strings.Compare(a.repo, b.repo) })
	if len(*told) != 2 || (*told)[0].repo != "acme/app" || (*told)[1].repo != "other/tool" || !slices.Equal((*told)[0].lost, []string{"contents"}) {
		t.Fatalf("reported %v, want each repository once", *told)
	}
	if list, err := w.m.List(); err != nil || !slices.Contains(list.Nodes[0].Missing, "GitHub: it can no longer write to acme/app (contents)") {
		t.Errorf("the list says %+v, %v", list.Nodes, err)
	}
	app.write = true
	again(50 * time.Minute)
	if list, err := w.m.List(); err != nil || len(list.Nodes[0].Missing) != 0 {
		t.Errorf("the list still says %+v, %v", list.Nodes, err)
	}
	w.gitHas("other/tool", n.owners["other"].Value)
}

// A host with an older Kaji has one token, which still follows the work. Whoever loses access by that is not left to find out from a 403.
func TestAnOldHostThatLosesAnOwnerIsReported(t *testing.T) {
	w, _, told := newOwnersWorld(t)
	w.m.o.Hosts = oldNode{w}
	w.round()
	w.openRepos("other/tool")
	w.gitHas("other/tool", "ghs_token_2")
	if len(*told) != 1 || (*told)[0].repo != "acme/app" {
		t.Errorf("reported %v", *told)
	}
}
