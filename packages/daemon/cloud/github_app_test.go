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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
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
				if err := m.Prepare(t.Context(), n.HostID, "acme/lib", func(string) {}); err != nil {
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

func TestGitHubAppToken(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "app.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600); err != nil {
		t.Fatal(err)
	}
	permissions := `{"contents":"write","pull_requests":"write","checks":"write","metadata":"read","administration":"write"}`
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
	for repo, id := range map[string]string{"acme/app": "1", "acme/lib": "1", "other/tool": "2"} {
		mux.HandleFunc("GET /repos/"+repo+"/installation", app(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"id":` + id + `,"app_slug":"acme-nodes","permissions":` + permissions + `}`))
		}))
	}
	mux.HandleFunc("POST /app/installations/1/access_tokens", app(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&asked); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"token":"ghs_x","expires_at":"2030-01-01T00:00:00Z"}`))
	}))
	mux.HandleFunc("DELETE /installation/token", func(w http.ResponseWriter, r *http.Request) {
		revoked = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	g, c := GitHubApp{URL: srv.URL + "/"}, protocol.CloudGitHubApp{ID: 7, KeyFile: file}

	token, err := g.IssueToken(t.Context(), c, []string{"gone/repo", "acme/app", "other/tool", "acme/lib"})
	if err != nil {
		t.Fatal(err)
	}
	if token.Value != "ghs_x" || token.Login != "acme-nodes[bot]" || token.ExpiresAt.Year() != 2030 || !slices.Equal(token.Repos, []string{"acme/app", "acme/lib"}) {
		t.Fatalf("token = %+v", token)
	}
	// Whatever the app may do, a node can neither merge nor administer.
	if want := map[string]string{"contents": "read", "pull_requests": "write", "checks": "read"}; !slices.Equal(asked.Repositories, []string{"app", "lib"}) || len(asked.Permissions) != len(want) || asked.Permissions["contents"] != "read" || asked.Permissions["pull_requests"] != "write" || asked.Permissions["checks"] != "read" {
		t.Fatalf("asked for %+v", asked)
	}
	if err := g.RevokeToken(t.Context(), "ghs_x"); err != nil || revoked != "Bearer ghs_x" {
		t.Fatalf("revoked %q, %v", revoked, err)
	}
	if _, err := g.IssueToken(t.Context(), c, []string{"gone/repo"}); err == nil || !strings.Contains(err.Error(), "not installed on gone/repo") {
		t.Fatal(err)
	}
	permissions = `{"contents":"read","pull_requests":"read"}`
	if _, err := g.IssueToken(t.Context(), c, []string{"acme/app"}); err == nil || !strings.Contains(err.Error(), "Pull requests: write") {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := g.IssueToken(t.Context(), c, []string{"acme/app"}); err == nil || !strings.Contains(err.Error(), "chmod 600") {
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
		script, err := ghScript(GitHubToken{Value: token, Login: "acme-nodes[bot]"})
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
