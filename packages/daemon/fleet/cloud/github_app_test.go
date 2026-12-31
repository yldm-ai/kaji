//go:build !js

package cloud

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// tokensIssued lists the repositories of each token so far, also while a manager asks for another one.
func (w *world) tokensIssued() []string {
	defer w.lock()()
	return slices.Clone(w.issued)
}

// TestNodesOpenPullRequests: at every provider a node gets a token of its own for its repositories, the next one before it ends, and none once it is gone.
func TestNodesOpenPullRequests(t *testing.T) {
	for provider, credentials := range map[string]map[string]string{"aws": login("me").Credentials, "gcp": {"serviceAccount": "me"}} {
		t.Run(provider, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				w.set(func() { w.pool.GitHubApp = protocol.CloudGitHubApp{ID: 7, KeyFile: "/key.pem"} })
				if err := m.Login(t.Context(), protocol.CloudLoginRequest{Provider: provider, Credentials: credentials}); err != nil {
					t.Fatal(err)
				}
				q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: provider, Repo: testRepo, Image: "base", IdleMinutes: protocol.CloudIdleNever}})
				if err != nil {
					t.Fatal(err)
				}
				n, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: q.Price.Hourly, Currency: q.Price.Currency})
				if err != nil {
					t.Fatal(err)
				}
				pass(time.Minute)
				if ready := onlyNode(t, m, protocol.CloudNodeReady); ready.Missing != "" {
					t.Fatalf("missing %q", ready.Missing)
				}
				has := func(text string) int {
					defer w.lock()()
					return len(slices.DeleteFunc(slices.Clone(w.scripts), func(s string) bool { return !strings.Contains(s, text) }))
				}
				if issued := w.tokensIssued(); !slices.Equal(issued, []string{"acme/app"}) || has("oauth_token: ghs_0") != 1 || has("user.email 'ada@example.com'") != 1 {
					t.Fatalf("tokens for %q", issued)
				}
				// Work for a second repository has its access at once.
				if err := m.OpenProject(t.Context(), n.HostID, "acme/lib", func(string) {}); err != nil {
					t.Fatal(err)
				}
				if issued := w.tokensIssued(); len(issued) != 2 || issued[1] != "acme/app acme/lib" {
					t.Fatalf("tokens for %q", issued)
				}
				pass(28 * time.Minute)
				if issued := w.tokensIssued(); len(issued) != 2 {
					t.Fatalf("renewed too early: %q", issued)
				}
				pass(5 * time.Minute)
				if issued := w.tokensIssued(); len(issued) != 3 || has("oauth_token: ghs_2") != 1 || has("user.email") != 1 {
					t.Fatalf("not renewed: %q", issued)
				}
				if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}); err != nil {
					t.Fatal(err)
				}
				pass(time.Minute)
				nodes := nodesOf(t, m)
				defer w.lock()()
				if len(nodes) != 0 || !slices.Equal(w.ended, []string{"ghs_2"}) {
					t.Fatalf("nodes %v, ended %v", nodes, w.ended)
				}
			})
		})
	}
}

// TestNodeSaysWhyItCannotOpenPullRequests: the reason goes once it works, and comes only when the last token has ended.
func TestNodeSaysWhyItCannotOpenPullRequests(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool.GitHubApp = protocol.CloudGitHubApp{ID: 7, KeyFile: "/key.pem"}
			w.appErr, w.identity = errors.New("no such\n  app"), [2]string{}
			w.unready[protocol.EveryAPICodexProviderID] = "off"
		})
		order(t, m, protocol.CloudNodeSpec{Repo: testRepo, Image: "base", IdleMinutes: protocol.CloudIdleNever}, "")
		pass(time.Minute)
		missing := func() string { return onlyNode(t, m, protocol.CloudNodeReady).Missing }
		if s := missing(); !strings.Contains(s, "cannot open pull requests: no such app.") || !strings.Contains(s, "need an author") || !strings.Contains(s, "everyapi-codex") {
			t.Fatalf("missing %q", s)
		}
		w.set(func() { w.appErr, w.identity = nil, [2]string{"Ada", "ada@example.com"} })
		pass(7 * time.Minute)
		if s := missing(); strings.Contains(s, "pull requests") || strings.Contains(s, "author") || !strings.Contains(s, "everyapi-codex") {
			t.Fatalf("missing %q", s)
		}
		w.set(func() { w.appErr = errors.New("GitHub is down") })
		pass(45 * time.Minute)
		if s := missing(); strings.Contains(s, "GitHub is down") {
			t.Fatalf("the last token still works: %q", s)
		}
		pass(25 * time.Minute)
		if s := missing(); !strings.Contains(s, "GitHub is down") {
			t.Fatalf("missing %q", s)
		}
		w.set(func() { w.appErr, w.appLacks = nil, "acme/app" })
		pass(7 * time.Minute)
		if s := missing(); !strings.Contains(s, "cannot open pull requests in acme/app") || strings.Contains(s, "down") {
			t.Fatalf("missing %q", s)
		}
	})
}

// TestNodeWithoutAnAppGetsNoToken: deploy keys alone go on as before.
func TestNodeWithoutAnAppGetsNoToken(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{Repo: testRepo, Image: "base", IdleMinutes: protocol.CloudIdleNever}, "")
		pass(2 * time.Hour)
		n := onlyNode(t, m, protocol.CloudNodeReady)
		defer w.lock()()
		if n.Missing != "" || len(w.issued) != 0 || len(w.deployKeys) != 1 {
			t.Fatalf("node %+v, tokens %q, keys %v", n, w.issued, w.deployKeys)
		}
	})
}

// TestNodePushesWithTheToken: an organization may turn deploy keys off, and the app may come or change after the node.
func TestNodePushesWithTheToken(t *testing.T) {
	count := func(w *world) (n int) {
		defer w.lock()()
		for _, s := range w.scripts {
			if strings.Contains(s, "credential.https://github.com.helper") {
				n++
			}
		}
		return n
	}
	t.Run("new node", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			w.set(func() {
				w.pool.GitHubApp, w.appWrites, w.noKeys = protocol.CloudGitHubApp{ID: 7, KeyFile: "/key.pem"}, true, true
			})
			n := order(t, m, protocol.CloudNodeSpec{Repo: testRepo, Image: "base", IdleMinutes: protocol.CloudIdleNever}, "")
			pass(time.Minute)
			if s := onlyNode(t, m, protocol.CloudNodeReady).Missing; s != "" || count(w) != 1 {
				t.Fatalf("missing %q, %d set up", s, count(w))
			}
			// Work for the repository finds the access there.
			if err := m.OpenProject(t.Context(), n.HostID, testRepo, func(s string) { t.Errorf("said %q", s) }); err != nil {
				t.Fatal(err)
			}
			if err := m.OpenProject(t.Context(), n.HostID, "acme/lib", func(string) {}); err != nil {
				t.Fatal(err)
			}
			if s := onlyNode(t, m, protocol.CloudNodeReady).Missing; s != "" || count(w) != 2 {
				t.Fatalf("missing %q, %d set up", s, count(w))
			}
		})
	})
	t.Run("the app changes", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			w.set(func() { w.pool.GitHubApp, w.noKeys = protocol.CloudGitHubApp{ID: 7, KeyFile: "/key.pem"}, true })
			order(t, m, protocol.CloudNodeSpec{Repo: testRepo, Image: "base", IdleMinutes: protocol.CloudIdleNever}, "")
			pass(time.Minute)
			missing := func() string { return onlyNode(t, m, protocol.CloudNodeReady).Missing }
			if s := missing(); !strings.Contains(s, "cannot push to acme/app") || count(w) != 0 {
				t.Fatalf("missing %q", s)
			}
			w.set(func() { w.appWrites = true })
			pass(7 * time.Minute)
			if s := missing(); s != "" || count(w) != 1 || len(w.tokensIssued()) != 2 {
				t.Fatalf("missing %q, tokens %q", s, w.tokensIssued())
			}
			w.set(func() { w.appErr = errors.New("GitHub is down") })
			pass(7 * time.Minute)
			if s := missing(); s != "" {
				t.Fatalf("the token still works: %q", s)
			}
			w.set(func() { w.appErr = appRefusal("not installed") })
			pass(7 * time.Minute)
			if s := missing(); !strings.Contains(s, "cannot push to acme/app or open pull requests: not installed.") {
				t.Fatalf("missing %q", s)
			}
			w.set(func() { w.appErr, w.appWrites = nil, false })
			pass(7 * time.Minute)
			if s := missing(); !strings.Contains(s, "cannot push to acme/app: the GitHub App may no longer write there.") || strings.Contains(s, "not installed") {
				t.Fatalf("missing %q", s)
			}
			// A deploy key that works at last goes first again.
			w.set(func() { w.noKeys = false })
			if err := m.OpenProject(t.Context(), onlyNode(t, m, protocol.CloudNodeReady).HostID, testRepo, func(string) {}); err != nil {
				t.Fatal(err)
			}
			if s := missing(); s != "" {
				t.Fatalf("missing %q", s)
			}
		})
	})
}

// TestTokenIsForTheRepositoryOfTheNode: other repositories of the node may belong to another installation of the app.
func TestTokenIsForTheRepositoryOfTheNode(t *testing.T) {
	rec := store.CloudNodeRecord{DeployRepos: "other/tool acme/app acme/lib"}
	rec.Node.Spec.Repo = "git@github.com:Acme/App.git"
	if got := tokenRepos(rec); !slices.Equal(got, []string{"acme/app", "other/tool", "acme/lib"}) {
		t.Fatal(got)
	}
	rec.TokenRepository = "other/tool"
	if got := tokenRepos(rec); !slices.Equal(got, []string{"other/tool", "acme/app", "acme/lib"}) {
		t.Fatal(got)
	}
}

// TestGitPushesWithTheCurrentToken: Git reads the token each time, so sessions that are under way go on with the next one.
func TestGitPushesWithTheCurrentToken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nodes run Linux")
	}
	home, bin := t.TempDir(), t.TempDir()
	// Only what the scripts need, so that no installed gh answers.
	for _, name := range []string{"sh", "git", "grep", "sed", "head", "mkdir", "mv", "chmod", "mktemp", "base64", "rm", "cp", "cat", "cmp", "env"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{"HOME=" + home, "PATH=" + bin, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}
	for range 2 {
		shell(t, gitTokenScript([]string{"acme/app", "Acme/App"}), env...)
	}
	if out := shell(t, "git config --global --get-regexp '.*'\n", env...); strings.Count(out, "\n") != 5 {
		t.Fatalf("%s", out)
	}
	for _, address := range []string{"git@github.com:Acme/App.git", "ssh://git@github.com/acme/app.git", "https://github.com/acme/app.git"} {
		if out := shell(t, "git ls-remote --get-url "+address+"\n", env...); !strings.HasPrefix(strings.ToLower(out), "https://github.com/acme/app.git") {
			t.Errorf("%s goes to %s", address, out)
		}
	}
	for _, token := range []string{"ghs_1", "ghs_2"} {
		script, err := ghScript(GitHubToken{GitHubAccess: GitHubAccess{Login: "acme-nodes[bot]"}, Value: token})
		if err != nil {
			t.Fatal(err)
		}
		shell(t, script, env...)
		if out := shell(t, "printf 'protocol=https\\nhost=github.com\\n\\n' | git credential fill\n", env...); !strings.Contains(out, "username=x-access-token\npassword="+token+"\n") {
			t.Fatalf("%s", out)
		}
	}
}

func TestGitHubAppToken(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "app.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600); err != nil {
		t.Fatal(err)
	}
	permissions := `{"contents":"write","pull_requests":"write","workflows":"write","checks":"read","metadata":"read","administration":"write","secrets":"write"}`
	permissionsByRepo := map[string]string{}
	var asked struct {
		Repositories []string          `json:"repositories"`
		Permissions  map[string]string `json:"permissions"`
	}
	revoked := ""
	mux := http.NewServeMux()
	app := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var claims jwt.RegisteredClaims
			_, err := jwt.ParseWithClaims(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), &claims, func(*jwt.Token) (any, error) { return &key.PublicKey, nil }, jwt.WithValidMethods([]string{"RS256"}))
			if err != nil || claims.Issuer != "7" || claims.ExpiresAt.Sub(claims.IssuedAt.Time) > 10*time.Minute {
				t.Errorf("claims %+v: %v", claims, err)
			}
			h(w, r)
		}
	}
	for repo, id := range map[string]string{"acme/app": "1", "Acme/App": "1", "acme/lib": "1", "other/tool": "2", "acme/read": "3"} {
		mux.HandleFunc("GET /repos/"+repo+"/installation", app(func(w http.ResponseWriter, _ *http.Request) {
			p := permissions
			if custom := permissionsByRepo[repo]; custom != "" {
				p = custom
			}
			_, _ = w.Write([]byte(`{"id":` + id + `,"app_slug":"acme-nodes","permissions":` + p + `}`))
		}))
	}
	mux.HandleFunc("POST /app/installations/1/access_tokens", app(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&asked); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"token":"ghs_x","expires_at":"2030-01-01T00:00:00Z","repositories":[{"full_name":"Acme/App"}]}`))
	}))
	mux.HandleFunc("GET /app/installations", app(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"id":1,"app_slug":"acme-nodes","account":{"login":"Acme"},"permissions":` + permissions + `},{"id":2,"app_slug":"acme-nodes","account":{"login":"other"},"permissions":{"contents":"read","pull_requests":"write"}},{"id":4,"app_slug":"acme-nodes","account":{"login":"paused"},"suspended_at":"2026-01-01T00:00:00Z","permissions":` + permissions + `}]`))
	}))
	mux.HandleFunc("DELETE /installation/token", func(w http.ResponseWriter, r *http.Request) {
		revoked = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	})
	// acme/old is acme/fresh by now. GitHub passes on what asks for it by the old name, but gives no token for that name.
	mux.Handle("GET /repos/acme/old/installation", http.RedirectHandler("/repositories/42/installation", http.StatusMovedPermanently))
	mux.HandleFunc("GET /repositories/42/installation", app(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":5,"app_slug":"acme-nodes","permissions":` + permissions + `}`))
	}))
	mux.HandleFunc("GET /repos/acme/fresh/installation", app(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":5,"app_slug":"acme-nodes","permissions":` + permissions + `}`))
	}))
	mux.HandleFunc("POST /app/installations/5/access_tokens", app(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Repositories []string `json:"repositories"`
			IDs          []int64  `json:"repository_ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		value := "ghs_new"
		switch {
		case slices.Equal(req.IDs, []int64{42}) && req.Repositories == nil:
			value = "ghs_look"
		case len(req.Repositories) != 1 || !strings.EqualFold(req.Repositories[0], "fresh") || req.IDs != nil:
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"token":"` + value + `","expires_at":"2030-01-01T00:00:00Z","repositories":[{"id":42,"full_name":"Acme/Fresh"}]}`))
	}))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	g, c := GitHubApp{URL: srv.URL + "/"}, protocol.CloudGitHubApp{ID: 7, KeyFile: file}

	access, err := g.FindAccess(t.Context(), c, []string{"gone/repo", "acme/app", "other/tool", "acme/lib"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := g.IssueToken(t.Context(), c, access)
	if err != nil {
		t.Fatal(err)
	}
	if token.Value != "ghs_x" || token.Login != "acme-nodes[bot]" || token.ExpiresAt.Year() != 2030 || !slices.Equal(token.Repos, []string{"acme/app", "acme/lib"}) || !slices.Equal(token.Spelled, []string{"Acme/App"}) || !token.Pushes("acme/app") || token.Pushes("other/tool") {
		t.Fatalf("token = %+v", token)
	}
	// What the user granted the app, but a node never administers.
	if want := map[string]string{"contents": "write", "pull_requests": "write", "workflows": "write", "checks": "read"}; !slices.Equal(asked.Repositories, []string{"app", "lib"}) || !maps.Equal(asked.Permissions, want) {
		t.Fatalf("asked for %+v", asked)
	}
	// Without a repository list, FindAccess picks the best active installation and IssueToken returns its repositories.
	asked.Repositories = nil
	allAccess, err := g.FindAccess(t.Context(), c, nil)
	if err != nil || allAccess.Installation != 1 || len(allAccess.Repos) != 0 || !allAccess.CanWriteContents() {
		t.Fatalf("FindAccess(nil) = %+v, %v", allAccess, err)
	}
	allToken, err := g.IssueToken(t.Context(), c, allAccess)
	if err != nil || allToken.Value != "ghs_x" || len(asked.Repositories) != 0 || !slices.Equal(allToken.Repos, []string{"acme/app"}) || !allToken.Pushes("acme/app") {
		t.Fatalf("IssueToken(all) = %+v, %v, asked %+v", allToken, err, asked)
	}
	// A token for private modules reads, whatever the app may do besides.
	asked.Permissions = nil
	read, err := g.ReadToken(t.Context(), c, []string{"Acme/App", "acme/lib"})
	if err != nil || read.Value != "ghs_x" || !slices.Equal(read.Repos, []string{"Acme/App", "acme/lib"}) || !slices.Equal(asked.Repositories, []string{"App", "lib"}) || !maps.Equal(asked.Permissions, map[string]string{"contents": "read"}) {
		t.Fatalf("read token = %+v, %v, asked for %+v", read, err, asked)
	}
	if _, err := g.ReadToken(t.Context(), c, []string{"gone/repo"}); err == nil || !strings.Contains(err.Error(), "not installed on gone/repo") {
		t.Fatal(err)
	}
	permissionsByRepo["acme/read"] = `{"contents":"read","pull_requests":"write"}`
	access, err = g.FindAccess(t.Context(), c, []string{"acme/read", "acme/lib"})
	if err != nil || access.Installation != 1 || !slices.Equal(access.Repos, []string{"acme/lib"}) {
		t.Fatalf("writable installation was not preferred: %+v, %v", access, err)
	}
	// The first one counts, although the other owner has more repositories on the node.
	if access, err := g.FindAccess(t.Context(), c, []string{"other/tool", "acme/app", "acme/lib"}); err != nil || access.Installation != 2 || !slices.Equal(access.Repos, []string{"other/tool"}) {
		t.Fatalf("the requested owner was not preferred: %+v, %v", access, err)
	}
	for _, repos := range [][]string{{"acme/old"}, {"acme/old", "acme/fresh"}, {"acme/fresh"}} {
		revoked = ""
		access, err := g.FindAccess(t.Context(), c, repos)
		if err != nil {
			t.Fatal(err)
		}
		if token, err := g.IssueToken(t.Context(), c, access); err != nil || token.Value != "ghs_new" || !slices.Equal(token.Repos, repos) {
			t.Fatalf("token for %q = %+v, %v", repos, token, err)
		}
		if looked := repos[0] == "acme/old"; looked != (revoked == "Bearer ghs_look") {
			t.Fatalf("%q: revoked %q", repos, revoked)
		}
		// A module keeps the name that its repository had, and Git asks for it by that.
		if token, err := g.ReadToken(t.Context(), c, repos); err != nil || token.Value != "ghs_new" || !slices.Equal(token.Repos, repos) {
			t.Fatalf("read token for %q = %+v, %v", repos, token, err)
		}
	}
	if owners, err := g.Owners(t.Context(), c); err != nil || !slices.Equal(owners, []string{"Acme", "other"}) {
		t.Fatalf("owners %q, %v", owners, err)
	}
	if err := g.RevokeToken(t.Context(), "ghs_x"); err != nil || revoked != "Bearer ghs_x" {
		t.Fatalf("revoked %q, %v", revoked, err)
	}
	if _, err := g.FindAccess(t.Context(), c, []string{"gone/repo"}); err == nil || !strings.Contains(err.Error(), "not installed on gone/repo") {
		t.Fatal(err)
	}
	// An app that may only read contents goes on as before: its nodes cannot merge.
	permissions = `{"contents":"read","pull_requests":"write"}`
	if access, err := g.FindAccess(t.Context(), c, []string{"acme/app"}); err != nil || access.Pushes("acme/app") {
		t.Fatalf("%+v, %v", access, err)
	}
	permissions = `{"contents":"read","pull_requests":"read"}`
	if _, err := g.FindAccess(t.Context(), c, []string{"acme/app"}); err == nil || !strings.Contains(err.Error(), "Pull requests: write") {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := g.FindAccess(t.Context(), c, []string{"acme/app"}); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatal(err)
	}
}

func TestGitHubSignInScript(t *testing.T) {
	home := t.TempDir()
	hosts := filepath.Join(home, ".config", "gh", "hosts.yml")
	bin := t.TempDir()
	program := func(name, script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	program("timeout", "shift\nexec \"$@\"\n")
	program("gh", "exit 0\n")
	run := func(token string) string {
		t.Helper()
		script, err := ghScript(GitHubToken{GitHubAccess: GitHubAccess{Login: "acme-nodes[bot]"}, Value: token})
		if err != nil {
			t.Fatal(err)
		}
		return shell(t, script, "HOME="+home, "PATH="+bin+":"+os.Getenv("PATH"))
	}
	read := func() string {
		t.Helper()
		b, err := os.ReadFile(hosts)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, token := range []string{"ghs_1", "ghs_2", "ghs_3"} {
		if out := run(token); out != "" || strings.Count(read(), "oauth_token: "+token+"\n") != 2 {
			t.Fatalf("%s: %q, %s", token, out, read())
		}
	}
	if info, err := os.Stat(hosts); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v, %v", info, err)
	}
	// The user adds an account beside Kaji's.
	own := read() + "    more: mine\n"
	if err := os.WriteFile(hosts, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := run("ghs_4"); !strings.Contains(out, ownSignIn) || read() != own {
		t.Fatalf("%q, %s", out, read())
	}
	// Nobody can tell while GitHub does not answer.
	program("gh", "echo 'error connecting to api.github.com' >&2\nexit 1\n")
	if out := run("ghs_4"); !strings.Contains(out, ownSignIn) || read() != own {
		t.Fatalf("%q, %s", out, read())
	}
	// A sign-in that ended does not keep the node without access.
	for i, answer := range []string{"echo 'gh: Bad credentials (HTTP 401)' >&2\nexit 1\n", "echo 'please run:  gh auth login' >&2\nexit 4\n"} {
		if err := os.WriteFile(hosts, []byte(own), 0o600); err != nil {
			t.Fatal(err)
		}
		program("gh", answer)
		token := fmt.Sprintf("ghs_%d", 5+i)
		if out := run(token); out != "" || strings.Count(read(), "oauth_token: "+token+"\n") != 2 {
			t.Fatalf("%q, %s", out, read())
		}
		if b, err := os.ReadFile(filepath.Join(home, ".config", "kaji-node", "gh-ended")); err != nil || string(b) != own {
			t.Fatalf("the user's file is gone: %s, %v", b, err)
		}
	}
	if _, err := ghScript(GitHubToken{Value: "x\nKAJI_GITHUB\nrm -rf ~"}); err == nil {
		t.Fatal("a token with a line break was taken")
	}
}

func TestGitIdentityScript(t *testing.T) {
	home := t.TempDir()
	env := []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1"}
	get := "git config --global user.name\ngit config --global user.email\n"
	if out := shell(t, identityScript("Ada O'Neil $(id)", "ada@example.com")+get, env...); out != "Ada O'Neil $(id)\nada@example.com\n" {
		t.Fatalf("%q", out)
	}
	if out := shell(t, identityScript("Bob", "bob@example.com")+get, env...); !strings.HasPrefix(out, "Ada") {
		t.Fatalf("the setup script's choice was replaced: %q", out)
	}
}
