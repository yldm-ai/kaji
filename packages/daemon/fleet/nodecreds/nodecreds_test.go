//go:build !js

package nodecreds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// world is an issuing daemon with its accounts and one node, whose Node is the real one.
type world struct {
	t *testing.T
	m *Manager

	mu       sync.Mutex
	rows     []protocol.NodeCredential
	tokens   map[string]float64
	keys     map[string]string // "repo title" to the public key
	hosts    []protocol.ConnectedHost
	settings protocol.NodeCredentials
	clouds   []string
	mine     []string
	down     error // of every account
	refuse   error // of the node, for Install

	node     *Node
	home     string
	signedIn bool
	theirs   []string
	masked   string
}

func (w *world) SaveNodeCredential(c protocol.NodeCredential) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if i := slices.IndexFunc(w.rows, func(o protocol.NodeCredential) bool { return o.ID == c.ID }); i >= 0 {
		w.rows[i] = c
	} else {
		w.rows = append([]protocol.NodeCredential{c}, w.rows...)
	}
	return nil
}

func (w *world) DeleteNodeCredential(id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rows = slices.DeleteFunc(w.rows, func(o protocol.NodeCredential) bool { return o.ID == id })
	return nil
}

func (w *world) ListNodeCredentials() ([]protocol.NodeCredential, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.rows), nil
}

func (w *world) IssueFor(_ context.Context, name, address string, quota float64, ttl time.Duration) (cloud.Token, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.down != nil {
		return cloud.Token{}, w.down
	}
	if address != "" || ttl != protocol.NodeCredentialTTL {
		w.t.Errorf("token for %q and %s", address, ttl)
	}
	w.tokens[name] = quota
	return cloud.Token{Key: "sk-everyapi-" + name, Gateway: "https://gateway.example"}, nil
}

func (w *world) Revoke(_ context.Context, name string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.down == nil {
		delete(w.tokens, name)
	}
	return w.down
}

func (w *world) Administers(context.Context, string) (bool, error) { return true, nil }

func (w *world) AddKey(_ context.Context, repo, title, public string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.down == nil {
		w.keys[repo+" "+title] = public
	}
	return w.down
}

func (w *world) RemoveKey(_ context.Context, repo, title string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.down == nil {
		delete(w.keys, repo+" "+title)
	}
	return w.down
}

func (w *world) List() ([]protocol.ConnectedHost, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.hosts), nil
}
func (w *world) Supports(string) bool { return true }

func (w *world) Call(ctx context.Context, _, msgType string, req, out any) error {
	b, _ := json.Marshal(req)
	switch msgType {
	case protocol.MsgNodeCredentialsPrepareReq:
		var in protocol.NodePrepareRequest
		_ = json.Unmarshal(b, &in)
		resp, err := w.node.Prepare(ctx, in)
		*out.(*protocol.NodePrepareResponse) = resp
		return err
	case protocol.MsgNodeCredentialsInstallReq:
		if w.refuse != nil {
			return w.refuse
		}
		var in protocol.NodeInstallRequest
		_ = json.Unmarshal(b, &in)
		return w.node.Install(ctx, in)
	case protocol.MsgNodeCredentialsQuotaReq:
		var in protocol.NodeQuotaRequest
		_ = json.Unmarshal(b, &in)
		return w.node.Quota(in)
	}
	var in protocol.NodeClearRequest
	_ = json.Unmarshal(b, &in)
	return w.node.Clear(ctx, in.Issuer)
}

func newWorld(t *testing.T) *world {
	w := &world{
		t: t, tokens: map[string]float64{}, keys: map[string]string{}, home: t.TempDir(),
		hosts:    []protocol.ConnectedHost{{ID: "host-1", ServerID: "kaji-n1", Name: "attic", URL: "ssh://me@attic", Status: "online"}},
		settings: protocol.NodeCredentials{Enabled: true, QuotaUSD: 50, DeployKeys: true, InstallAgents: true, Repos: []string{"Acme/App"}},
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("XDG_CONFIG_HOME", "")
	os.Unsetenv("XDG_CONFIG_HOME")
	w.node = NewNode(NodeOptions{
		Dir: filepath.Join(w.home, ".kaji", "node-credentials"), Home: w.home, EveryAPIFile: filepath.Join(w.home, ".config", "everyapi", "credentials.json"),
		SignedInToGitHub: func(context.Context) bool { return w.signedIn }, Projects: func(context.Context) []string { return w.theirs },
		Mask: func(_, v string) { w.masked = v }, Install: func(context.Context, string, string) error { return nil }, Has: func(string) bool { return false },
	})
	w.m = NewManager(Options{
		Store: w, Tokens: w, DeployKeys: w, Hosts: w, Self: "kaji-main", Node: NewNode(NodeOptions{Dir: t.TempDir(), Has: func(string) bool { return true }}), Left: func() bool { return false },
		Settings:   func() protocol.NodeCredentials { w.mu.Lock(); defer w.mu.Unlock(); return w.settings },
		Projects:   func(context.Context) []string { return w.mine },
		CloudNodes: func() ([]string, error) { return w.clouds, nil },
		RunTool: func(_ context.Context, command string, env []string) (string, error) {
			name := strings.TrimPrefix(env[0], "KAJI_CREDENTIAL_NAME=")
			w.mu.Lock()
			defer w.mu.Unlock()
			if command == "issue" {
				w.tokens[name] = 0
				return "token=" + name + "\n", nil
			}
			delete(w.tokens, name)
			return "", nil
		},
		Logger: slog.New(slog.DiscardHandler),
	})
	t.Cleanup(w.node.Close)
	return w
}

// round does what one minute later would happen.
func (w *world) round() {
	w.m.mu.Lock()
	for _, n := range w.m.nodes {
		n.next = time.Time{}
	}
	w.m.nextQuota = time.Time{}
	w.m.mu.Unlock()
	w.m.round()
	w.m.wg.Wait()
}

func (w *world) key() string {
	b, _ := os.ReadFile(w.node.o.EveryAPIFile)
	var file map[string]string
	_ = json.Unmarshal(b, &file)
	if file["access_token"] != "" {
		w.t.Error("the node can manage the account")
	}
	return file["relay_key"]
}

func (w *world) live() []protocol.NodeCredential { list, _ := w.m.live(""); return list }

// age makes everything issued so far older.
func (w *world) age(d time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := range w.rows {
		w.rows[i].IssuedAt, w.rows[i].ExpiresAt = w.rows[i].IssuedAt.Add(-d), w.rows[i].ExpiresAt.Add(-d)
	}
}

func TestANodeGetsItsOwnCredentialsAndLosesThemWhenRemoved(t *testing.T) {
	w := newWorld(t)
	var reported []string
	w.m.o.OnCredential = func(issued bool, c protocol.NodeCredential) {
		reported = append(reported, fmt.Sprintln(issued, c.NodeName, c.Kind, c.Scope))
	}
	w.mine = []string{"https://github.com/acme/lib.git", "https://github.com/acme/secret"}
	w.theirs = []string{"git@github.com:acme/lib.git", "https://github.com/acme/not-mine"}
	w.round()
	key := w.key()
	if len(w.tokens) != 1 || w.tokens[strings.TrimPrefix(key, "sk-everyapi-")] != 50 || w.masked != key {
		t.Fatalf("tokens = %v, the node has %q", w.tokens, key)
	}
	// The configured one and the one both have, not what either has alone.
	if len(w.keys) != 2 || w.keys["acme/app kaji-node-n1"] == "" || w.keys["acme/lib kaji-node-n1"] == "" {
		t.Fatalf("keys = %v", w.keys)
	}
	for _, c := range w.live() {
		if c.Node != "kaji-n1" || c.NodeName != "attic" || c.InstalledAt == nil || c.ExpiresAt.IsZero() {
			t.Errorf("recorded %+v", c)
		}
	}
	list, _ := w.m.List()
	b, _ := json.Marshal(list)
	if strings.Contains(string(b), key) || len(list.Nodes) != 1 || len(list.Nodes[0].Missing) > 0 {
		t.Errorf("list = %s", b)
	}
	w.round()
	if len(w.rows) != 3 || w.key() != key {
		t.Fatalf("a second look issued more: %+v", w.rows)
	}
	given := []string{"true attic everyapi \n", "true attic github acme/app\n", "true attic github acme/lib\n"}
	if slices.Sort(reported); !slices.Equal(reported, given) {
		t.Errorf("reported %q", reported)
	}
	reported = nil

	// While GitHub and EveryAPI cannot be reached the record keeps what still works.
	w.hosts, w.down = nil, errors.New("no network")
	w.round()
	if len(w.live()) != 3 || w.live()[0].Error == "" {
		t.Fatalf("after a failed revocation: %+v", w.live())
	}
	if len(reported) != 0 {
		t.Errorf("reported a revocation that failed: %q", reported)
	}
	w.down = nil
	w.round()
	if len(w.live())+len(w.tokens)+len(w.keys) != 0 || len(w.rows) != 3 || w.rows[0].Reason != "the node was removed" {
		t.Fatalf("after the removal: %+v %v %v", w.rows, w.tokens, w.keys)
	}
	for i := range given {
		given[i] = strings.Replace(given[i], "true", "false", 1)
	}
	if slices.Sort(reported); !slices.Equal(reported, given) {
		t.Errorf("reported %q", reported)
	}
}

func TestTheUsersOwnSignInsStay(t *testing.T) {
	w := newWorld(t)
	w.signedIn = true
	own := `{"access_token":"theirs","relay_key":"sk-theirs"}`
	if err := os.MkdirAll(filepath.Dir(w.node.o.EveryAPIFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.node.o.EveryAPIFile, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	w.round()
	b, _ := os.ReadFile(w.node.o.EveryAPIFile)
	if len(w.rows) != 0 || string(b) != own {
		t.Fatalf("issued %+v, the file is %s", w.rows, b)
	}
	list, _ := w.m.List()
	if !slices.Equal(list.Nodes[0].Own, []string{"everyapi", "github"}) {
		t.Errorf("node = %+v", list.Nodes[0])
	}
	if _, err := os.Stat(filepath.Join(w.home, ".gitconfig")); err == nil {
		t.Error("git was set up for a user who has access")
	}
}

func TestTokensAreRenewedAndEndByThemselves(t *testing.T) {
	w := newWorld(t)
	w.round()
	first := w.key()
	w.age(31 * 24 * time.Hour)
	w.round()
	if w.key() == first || len(w.tokens) != 2 {
		t.Fatalf("after 31 days: %v", w.tokens)
	}
	w.age(7 * 24 * time.Hour)
	w.round()
	if len(w.tokens) != 1 || w.tokens[strings.TrimPrefix(w.key(), "sk-everyapi-")] != 50 || len(w.keys) != 1 {
		t.Fatalf("after 38 days: %v %v", w.tokens, w.keys)
	}
	// A computer that is away for long loses its access, also to GitHub, whose keys have no end.
	w.hosts[0].Status = "offline"
	w.age(38 * 24 * time.Hour)
	w.round()
	if len(w.tokens)+len(w.keys) != 0 {
		t.Fatalf("away for 38 days: %v %v", w.tokens, w.keys)
	}
	w.hosts[0].Status = "online"
	w.round()
	if len(w.tokens) != 1 || len(w.keys) != 1 {
		t.Fatalf("back again: %v %v", w.tokens, w.keys)
	}
}

func TestLosingTokensDoesNotGetAroundTheLimit(t *testing.T) {
	w := newWorld(t)
	for range 6 {
		w.round()
		_ = os.Remove(w.node.o.EveryAPIFile)
	}
	n := 0
	for _, c := range w.rows {
		if c.Kind == protocol.NodeCredentialEveryAPI {
			n++
		}
	}
	list, _ := w.m.List()
	if n != maxIssues || len(w.tokens) != 1 || len(list.Nodes[0].Missing) != 1 {
		t.Fatalf("issued %d, live %v, missing %v", n, w.tokens, list.Nodes[0].Missing)
	}
}

func TestWhatANodeDoesNotTakeIsRevoked(t *testing.T) {
	w := newWorld(t)
	w.refuse = errors.New("disk full")
	w.round()
	if len(w.tokens)+len(w.keys)+len(w.live()) != 0 {
		t.Fatalf("still there: %v %v %+v", w.tokens, w.keys, w.live())
	}
	w.refuse = nil
	w.down = errors.New("signed out")
	w.round()
	w.down = nil
	w.round()
	if len(w.tokens) != 1 || len(w.keys) != 1 || len(w.live()) != 2 {
		t.Fatalf("after the errors: %v %v %+v", w.tokens, w.keys, w.live())
	}
}

// A link that drops while a node is given its credentials says nothing about the node, which gets them in the round a minute later. One that refused them is asked again when it is looked at the next time.
func TestANodeThatCouldNotBeReachedIsTriedInTheNextRound(t *testing.T) {
	for _, c := range []struct {
		name  string
		err   error
		after time.Duration
	}{
		{"link dropped", fmt.Errorf("%w: connection closed", ErrUnreachable), roundInterval},
		{"refused", errors.New("disk full"), checkInterval},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			w.refuse = c.err
			w.round()
			w.refuse = nil
			// later does what a round finds when d has passed.
			later := func(d time.Duration) {
				w.m.mu.Lock()
				for _, n := range w.m.nodes {
					n.next = n.next.Add(-d)
				}
				w.m.mu.Unlock()
				w.m.round()
				w.m.wg.Wait()
			}
			later(settle)
			if len(w.live()) != 0 {
				t.Errorf("it was asked again at once: %+v", w.live())
			}
			if later(c.after - roundInterval); c.after > roundInterval && len(w.live()) != 0 {
				t.Errorf("it was asked again before %s: %+v", c.after, w.live())
			}
			if later(roundInterval); len(w.live()) != 2 {
				t.Errorf("after %s the node has %+v", c.after, w.live())
			}
		})
	}
}

func TestTurningItOffClearsTheNode(t *testing.T) {
	w := newWorld(t)
	w.settings.Tools = []protocol.NodeToolCredential{{Name: "npm", Issue: "issue", Revoke: "revoke", File: ".npmrc"}}
	w.round()
	b, _ := os.ReadFile(filepath.Join(w.home, ".npmrc"))
	if !strings.HasPrefix(string(b), "token=kaji-node-n1-") || len(w.tokens) != 2 {
		t.Fatalf(".npmrc = %q, tokens = %v", b, w.tokens)
	}
	w.settings.Enabled = false
	w.round()
	if len(w.live())+len(w.tokens)+len(w.keys) != 0 {
		t.Fatalf("still there: %v %v", w.tokens, w.keys)
	}
	config, _ := os.ReadFile(filepath.Join(w.home, ".gitconfig"))
	for _, path := range []string{w.node.o.EveryAPIFile, w.node.o.Dir, filepath.Join(w.home, ".npmrc")} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s is still there", path)
		}
	}
	if strings.Contains(string(config), "gitconfig") {
		t.Errorf(".gitconfig = %s", config)
	}
}

// A tool's credential whose file is gone from the node ends when the next one comes, also while the node still has its EveryAPI key.
func TestALostToolCredentialIsRevoked(t *testing.T) {
	w := newWorld(t)
	w.settings.Tools = []protocol.NodeToolCredential{{Name: "npm", Issue: "issue", Revoke: "revoke", File: ".npmrc"}}
	w.round()
	path := filepath.Join(w.home, ".npmrc")
	old, _ := os.ReadFile(path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	w.round()
	if b, _ := os.ReadFile(path); len(b) == 0 || string(b) == string(old) {
		t.Fatalf(".npmrc = %q after %q", b, old)
	}
	if len(w.tokens) != 2 || len(w.live()) != 3 {
		t.Fatalf("the lost one is still there: %v %+v", w.tokens, w.live())
	}
}

func TestTheControlComputerReplacesAnotherIssuer(t *testing.T) {
	w := newWorld(t)
	control := "kaji-main"
	w.node.o.Control = func() string { return control }
	w.round()
	first := w.key()
	ctx := t.Context()
	ask := func(issuer string) (protocol.NodePrepareResponse, error) {
		return w.node.Prepare(ctx, protocol.NodePrepareRequest{Issuer: issuer, EveryAPI: true, Repos: []string{"Acme/App"}})
	}
	if _, err := ask("kaji-next"); err == nil {
		t.Error("a node takes credentials from two issuers")
	}
	control = "kaji-next"
	w.m.o.Paused = func() bool { return true }
	before := len(w.live())
	if resp, err := ask("kaji-next"); err != nil || !resp.HasEveryAPI {
		t.Fatalf("the new issuer was told %+v, %v", resp, err)
	}
	if w.key() != first {
		t.Error("the node lost its token before it has another one")
	}
	if err := w.node.Install(ctx, protocol.NodeInstallRequest{Issuer: "kaji-next", EveryAPI: &protocol.NodeEveryAPIKey{Key: "sk-everyapi-next", Gateway: "https://gateway.example"}}); err != nil {
		t.Fatal(err)
	}
	// The one before neither renews nor takes back at once, and has no say on the node any more.
	w.round()
	if w.key() != "sk-everyapi-next" || len(w.live()) != before {
		t.Errorf("key %q, %d credentials of the former issuer, want %d", w.key(), len(w.live()), before)
	}
	if err := w.node.Clear(ctx, "kaji-main"); err == nil {
		t.Error("the former issuer cleared the node")
	}
	// What it issued still ends.
	w.age(protocol.NodeCredentialTTL + time.Hour)
	w.round()
	if n := len(w.live()); n != 0 {
		t.Errorf("%d credentials of the former issuer never end", n)
	}
}

func TestAFileOfTheUserIsNotReplaced(t *testing.T) {
	w := newWorld(t)
	w.settings.Tools = []protocol.NodeToolCredential{{Name: "npm", Issue: "issue", Revoke: "revoke", File: ".npmrc"}}
	path := filepath.Join(w.home, ".npmrc")
	if err := os.WriteFile(path, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.round()
	if b, _ := os.ReadFile(path); string(b) != "mine" {
		t.Fatalf(".npmrc = %q", b)
	}
}

func TestCredentialsNeedALinkNobodyCanRead(t *testing.T) {
	for address, want := range map[string]bool{
		"ssh://me@attic": true, "wss://kaji.example/ws": true, "ws://127.0.0.1:6767/ws": true, "ws://100.80.1.2:6767/ws": true,
		"ws://192.168.1.20:6767/ws": false, "ws://attic:6767/ws": false, "ws://100.example.com/ws": false,
	} {
		if Private(address) != want {
			t.Errorf("Private(%s) = %v", address, !want)
		}
	}
	w := newWorld(t)
	w.hosts[0].URL = "ws://192.168.1.20:6767/ws"
	w.round()
	if len(w.rows) != 0 {
		t.Fatalf("issued %+v", w.rows)
	}
}

func TestCredentialsOfAForgottenCloudNodeAreRevoked(t *testing.T) {
	w := newWorld(t)
	w.settings.Enabled, w.hosts, w.clouds = false, nil, []string{"cloud-a"}
	for range 2 { // a repeated step records nothing twice
		if err := w.m.CloudIssued(protocol.NodeCredential{Node: "cloud-a", Kind: protocol.NodeCredentialGitHub, Name: "kaji-node-a", Scope: "acme/app"}); err != nil {
			t.Fatal(err)
		}
	}
	w.keys["acme/app kaji-node-a"] = "key"
	w.round()
	if len(w.rows) != 1 || len(w.keys) != 1 {
		t.Fatalf("a node that exists: %+v %v", w.rows, w.keys)
	}
	w.clouds = nil
	w.round()
	if len(w.keys) != 0 || w.rows[0].RevokedAt == nil {
		t.Fatalf("a node that is gone: %+v %v", w.rows, w.keys)
	}
}

// TestGitUsesTheKeyOfTheRepository runs git itself, with an ssh that tells which key it got.
func TestGitUsesTheKeyOfTheRepository(t *testing.T) {
	// The go command may set it for its own downloads, and the tests inherit it. It goes before what a node has in its configuration.
	t.Setenv("GIT_SSH_COMMAND", "")
	_ = os.Unsetenv("GIT_SSH_COMMAND")
	w := newWorld(t)
	w.settings.Repos = []string{"Acme/App", "acme/lib"}
	w.round()
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	if err := os.WriteFile(filepath.Join(bin, "ssh"), fmt.Appendf(nil, "#!/bin/sh\necho \"$*\" >>'%s'\nexit 1\n", log), 0o755); err != nil {
		t.Fatal(err)
	}
	for address, want := range map[string]string{
		"https://github.com/Acme/App.git":  "keys/acme+app",
		"https://github.com/acme/app":      "keys/acme+app",
		"git@github.com:acme/lib.git":      "keys/acme+lib",
		"ssh://git@github.com/acme/lib":    "keys/acme+lib",
		"https://github.com/acme/lib-docs": "keys/acme+lib", // public: any key reads it
		"git@gitlab.com:acme/app.git":      "",
		"git@github.com:other/repo.git":    "",
	} {
		_ = os.Remove(log)
		cmd := exec.Command("git", "ls-remote", address)
		cmd.Dir = w.home
		cmd.Env = append(os.Environ(), "HOME="+w.home, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "GIT_TERMINAL_PROMPT=0")
		_ = cmd.Run()
		b, _ := os.ReadFile(log)
		if len(b) == 0 || want == "" && strings.Contains(string(b), "-i ") || want != "" && !strings.Contains(string(b), want+" ") {
			t.Errorf("%s: ssh got %q, want the key %q", address, b, want)
		}
	}
}

// TestInstallerThatLeavesAProcessBehindSucceeds installs a program with a command that starts a server in the background, which keeps the command's output open.
func TestInstallerThatLeavesAProcessBehindSucceeds(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := installProgram(t.Context(), "kaji-test-program", "sleep 6 & printf '#!/bin/sh\\n' > '"+bin+"/kaji-test-program'; chmod +x '"+bin+"/kaji-test-program'", func(program string) bool { _, err := exec.LookPath(program); return err == nil }); err != nil {
		t.Fatal(err)
	}
}

// The computer may stop between a file and the record that it is Kaji's.
func TestAnInterruptedInstallGoesOn(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder that cannot be written to")
	}
	w := newWorld(t)
	const tool = ".tool/token"
	install := func(token string) error {
		return w.node.Install(t.Context(), protocol.NodeInstallRequest{
			Issuer: "kaji-main", EveryAPI: &protocol.NodeEveryAPIKey{Gateway: "https://example.com", Key: token},
			Files: []protocol.NodeFile{{Path: tool, Content: token}},
		})
	}
	if err := install("one"); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		w.node.o.EveryAPIFile: `{"api_base":"https://example.com","relay_key":"two"}`,
		w.node.path(tool):     "two",
	} {
		// The install gets as far as this file, which is then written as if the computer had stopped right after it.
		if err := os.Chmod(filepath.Dir(path), 0o500); err != nil {
			t.Fatal(err)
		}
		err := install("two")
		if e := os.Chmod(filepath.Dir(path), 0o700); e != nil {
			t.Fatal(e)
		}
		if err == nil {
			t.Fatalf("wrote %s in a folder that is read-only", path)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if resp, err := w.node.Prepare(t.Context(), protocol.NodePrepareRequest{Issuer: "kaji-main"}); err != nil || resp.OwnEveryAPI || !resp.HasEveryAPI || !slices.Contains(resp.HasFiles, tool) {
			t.Errorf("after a stop at %s the node says %+v, %v", filepath.Base(path), resp, err)
		}
		if err := install("one"); err != nil {
			t.Errorf("after a stop at %s: %v", filepath.Base(path), err)
		}
	}
	// What the user writes is still the user's.
	if err := os.WriteFile(w.node.path(tool), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := install("two"); err == nil {
		t.Error("a file of the user was replaced")
	}
	if b, _ := os.ReadFile(w.node.path(tool)); string(b) != "mine" {
		t.Errorf("the file of the user = %q", b)
	}
}

// A host whose user signed in to EveryAPI needs the agents as well, and the large ones hold nothing up.
func TestEveryAgentComesToAHost(t *testing.T) {
	w := newWorld(t)
	var mu sync.Mutex
	var asked []string
	gate, changed := make(chan struct{}), make(chan struct{}, 8)
	w.node.o.Changed = func() { changed <- struct{}{} }
	w.node.o.Has = func(program string) bool {
		return slices.ContainsFunc(agentInstalls, func(a agentInstall) bool { return a.program == program })
	}
	w.node.o.Install = func(ctx context.Context, program, _ string) error {
		if !slices.ContainsFunc(agentInstalls, func(a agentInstall) bool { return a.program == program }) {
			select {
			case <-gate:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, program)
		if program == "pi" {
			return errors.New("no build")
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(w.node.o.EveryAPIFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.node.o.EveryAPIFile, []byte(`{"access_token":"theirs","relay_key":"sk-theirs"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	prepare := func() []string {
		t.Helper()
		resp, err := w.node.Prepare(t.Context(), protocol.NodePrepareRequest{Issuer: "kaji-main", EveryAPI: true, Agents: true})
		if err != nil || !resp.OwnEveryAPI {
			t.Fatalf("answer = %+v, %v", resp, err)
		}
		return resp.Missing
	}
	// The second question comes while the installers still run and starts none of its own.
	if a, b := prepare(), prepare(); len(a)+len(b) != 0 {
		t.Fatalf("missing %v and %v", a, b)
	}
	close(gate)
	<-changed
	if missing := prepare(); len(missing) != 1 || !strings.HasPrefix(missing[0], "pi could not be installed: no build") {
		t.Errorf("missing %v", missing)
	}
	// Nothing is left to do or to complain about on a host that has them all.
	w.node.o.Has = func(string) bool { return true }
	w.node.more.last = map[string]time.Time{}
	if missing := prepare(); len(missing) != 0 {
		t.Errorf("missing %v", missing)
	}
	w.node.Close()
	if len(changed) != 0 {
		t.Error("the providers were looked at again although nothing came")
	}
	slices.Sort(asked)
	if want := []string{"agy", "claude", "claude", "claude", "claude", "codex", "everyapi", "everyapi", "everyapi", "everyapi", "opencode", "pi"}; !slices.Equal(asked, want) {
		t.Errorf("asked for %v, want %v", asked, want)
	}
}

// TestAProgramThatKajiCannotRunIsInstalled: one of that name on the PATH does not keep the right one away.
func TestAProgramThatKajiCannotRunIsInstalled(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	n := NewNode(NodeOptions{Dir: t.TempDir(), Has: func(program string) bool {
		_, err := os.Stat(filepath.Join(bin, program+"-2"))
		return err == nil
	}})
	defer n.Close()
	if err := os.WriteFile(filepath.Join(bin, "kaji-test-tool"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := n.o.Install(t.Context(), "kaji-test-tool", "true"); err == nil || !strings.Contains(err.Error(), "no version that Kaji can run") {
		t.Fatalf("an installer that brought nothing: %v", err)
	}
	if err := n.o.Install(t.Context(), "kaji-test-tool", "touch '"+filepath.ToSlash(bin)+"/kaji-test-tool-2'"); err != nil {
		t.Fatal(err)
	}
	if err := n.o.Install(t.Context(), "kaji-test-tool", "exit 1"); err != nil {
		t.Fatalf("installed again: %v", err)
	}
}

func TestClosingANodeEndsItsInstallers(t *testing.T) {
	w := newWorld(t)
	started := make(chan struct{}, len(moreAgents))
	w.node.o.Install = func(ctx context.Context, program, _ string) error {
		if program != moreAgents[0].program {
			return nil
		}
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	req := protocol.NodePrepareRequest{Issuer: "kaji-main", EveryAPI: true, Agents: true}
	if _, err := w.node.Prepare(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	<-started
	w.node.Close()
	if _, err := w.node.Prepare(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	w.node.Close()
	if len(started) != 0 {
		t.Error("a closed node installs again")
	}
}

func TestNoAgentsAreInstalledWhenThatIsOff(t *testing.T) {
	w := newWorld(t)
	w.settings.InstallAgents = false
	w.node.o.Install = func(_ context.Context, program, _ string) error {
		t.Errorf("%s was installed", program)
		return nil
	}
	w.round()
	w.node.Close()
	if w.key() == "" {
		t.Error("the node got no token")
	}
}

// The computer that issues the credentials is in no list of hosts, and Pi is missing there as well.
func TestTheIssuerGetsPi(t *testing.T) {
	for name, c := range map[string]struct {
		has, off bool
		want     []string
	}{
		"missing": {want: []string{"pi"}},
		"there":   {has: true},
		"is off":  {off: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.settings.InstallAgents = !c.off
			var asked []string
			w.m.o.Node.o.Has = func(string) bool { return c.has }
			w.m.o.Node.o.Install = func(_ context.Context, program, _ string) error {
				asked = append(asked, program)
				return nil
			}
			w.round()
			w.m.o.Node.wg.Wait()
			w.round() // it was tried within the hour
			w.m.o.Node.Close()
			if !slices.Equal(asked, c.want) {
				t.Errorf("installed %v, want %v", asked, c.want)
			}
		})
	}
}

// A computer that joins a fleet where nobody chose anything gets what EveryAPI needs, says that it works, and gets nothing that opens a repository.
func TestAHostThatJoinsGetsEveryAPIByItself(t *testing.T) {
	w := newWorld(t)
	w.settings, _ = protocol.NodeCredentialsConfig{Repos: []string{"acme/app"}, Tools: []protocol.NodeToolCredential{{Name: "npm", Issue: "issue", Revoke: "revoke", File: ".npmrc"}}}.Resolve()
	var asked []string
	w.node.o.Install = func(_ context.Context, program, _ string) error {
		asked = append(asked, program)
		return nil
	}
	w.node.o.Verify = func(context.Context) error {
		if w.key() == "" {
			return errors.New("no key")
		}
		return nil
	}
	account := errors.New("not signed in")
	w.m.o.Account = func(context.Context) error { return account }
	w.round()
	list, err := w.m.List()
	if err != nil || len(asked)+len(w.tokens) != 0 || !list.Automatic || len(list.Nodes) != 1 || list.Nodes[0].Ready || !strings.Contains(strings.Join(list.Nodes[0].Missing, ""), "not signed in") {
		t.Fatalf("without an account: installed %v, tokens %v, list %+v, %v", asked, w.tokens, list, err)
	}

	account = nil
	w.round()
	w.node.wg.Wait()
	list, _ = w.m.List()
	if len(w.tokens) != 1 || w.key() == "" || len(w.keys) != 0 || !list.Nodes[0].Ready || len(list.Nodes[0].Missing) != 0 {
		t.Fatalf("tokens %v, keys %v, list %+v", w.tokens, w.keys, list)
	}
	if !slices.Contains(asked, "everyapi") || !slices.Contains(asked, "claude") || !slices.Contains(asked, "codex") {
		t.Errorf("installed %v", asked)
	}

	// An account that does not answer for a while takes nothing away.
	account = errors.New("no network")
	w.round()
	if len(w.tokens) != 1 || w.key() == "" {
		t.Fatalf("the token is gone while the account is silent: %v", w.tokens)
	}
	account = nil

	// The node says when its agent does not work with the token.
	w.node.o.Verify = func(context.Context) error { return errors.New("the gateway refused the key") }
	w.round()
	if list, _ = w.m.List(); list.Nodes[0].Ready || !strings.Contains(strings.Join(list.Nodes[0].Missing, ""), "refused the key") {
		t.Errorf("node = %+v", list.Nodes[0])
	}

	// The next token works, and nothing is left of the complaint about the one before.
	refused := w.key()
	w.node.o.Verify = func(context.Context) error {
		if w.key() == refused {
			return errors.New("the gateway refused the key")
		}
		return nil
	}
	w.age(31 * 24 * time.Hour)
	w.round()
	if list, _ = w.m.List(); !list.Nodes[0].Ready || len(list.Nodes[0].Missing) != 0 {
		t.Errorf("with another token the node = %+v", list.Nodes[0])
	}

	w.hosts = nil
	w.round()
	if len(w.tokens) != 0 {
		t.Errorf("the token of a removed host works on: %v", w.tokens)
	}
}

// Before there was a default, turning it off left no value behind.
func TestWhoTurnedItOffKeepsItOff(t *testing.T) {
	w := newWorld(t)
	w.round()
	w.settings.Enabled = false
	w.round()
	w.settings, _ = protocol.NodeCredentialsConfig{}.Resolve()
	w.round()
	if list, _ := w.m.List(); list.Enabled || list.Automatic || len(w.tokens) != 0 {
		t.Errorf("turned on again: %v %+v", w.tokens, list)
	}
}

func TestAnAgentThatCameToAUsersOwnSignInIsNoticed(t *testing.T) {
	w := newWorld(t)
	changed := 0
	w.node.o.Changed = func() { changed++ }
	w.node.more.closed = true // only the first programs
	if err := os.MkdirAll(filepath.Dir(w.node.o.EveryAPIFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.node.o.EveryAPIFile, []byte(`{"access_token":"theirs"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.node.Prepare(t.Context(), protocol.NodePrepareRequest{Issuer: "kaji-main", EveryAPI: true, Agents: true}); err != nil || changed != 1 {
		t.Errorf("looked again %d times, %v", changed, err)
	}
}

type fakeGitHubApp struct {
	mu      sync.Mutex
	seq     int
	login   string
	write   bool
	byInst  map[int64][]string // installation ID -> lower-case repos
	owners  []string
	err     error
	readErr error
	issued  []cloud.GitHubToken
	reads   []cloud.GitHubToken
	revoked []string
}

func (f *fakeGitHubApp) FindAccess(_ context.Context, _ protocol.CloudGitHubApp, repos []string) (cloud.GitHubAccess, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return cloud.GitHubAccess{}, f.err
	}
	contents := "read"
	if f.write {
		contents = "write"
	}
	perms := &github.InstallationPermissions{PullRequests: github.Ptr("write"), Contents: github.Ptr(contents)}
	login := f.login
	if login == "" {
		login = "kaji-ade[bot]"
	}
	if len(repos) == 0 {
		for id, instRepos := range f.byInst {
			if len(instRepos) > 0 {
				return cloud.GitHubAccess{Installation: id, Login: login, Permissions: perms}, nil
			}
		}
		return cloud.GitHubAccess{Installation: 1, Login: login, Permissions: perms}, nil
	}
	var chosen int64
	var matched []string
	for _, r := range repos {
		low := strings.ToLower(r)
		for id, instRepos := range f.byInst {
			if slices.Contains(instRepos, low) {
				if chosen == 0 {
					chosen = id
				}
				if id == chosen && !slices.Contains(matched, low) {
					matched = append(matched, low)
				}
			}
		}
	}
	if chosen == 0 {
		return cloud.GitHubAccess{}, fmt.Errorf("the GitHub App is not installed on %s", repos[0])
	}
	return cloud.GitHubAccess{Installation: chosen, Login: login, Repos: matched, Permissions: perms}, nil
}

func (f *fakeGitHubApp) IssueToken(_ context.Context, _ protocol.CloudGitHubApp, access cloud.GitHubAccess) (cloud.GitHubToken, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return cloud.GitHubToken{}, f.err
	}
	f.seq++
	repos := slices.Clone(access.Repos)
	if len(repos) == 0 {
		repos = slices.Clone(f.byInst[access.Installation])
	}
	tok := cloud.GitHubToken{
		GitHubAccess: access,
		Value:        fmt.Sprintf("ghs_token_%d", f.seq),
		ExpiresAt:    time.Now().Add(time.Hour),
	}
	tok.Repos = repos
	f.issued = append(f.issued, tok)
	return tok, nil
}

func (f *fakeGitHubApp) ReadToken(_ context.Context, _ protocol.CloudGitHubApp, repos []string) (cloud.GitHubToken, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.readErr != nil {
		return cloud.GitHubToken{}, f.readErr
	}
	f.seq++
	tok := cloud.GitHubToken{
		GitHubAccess: cloud.GitHubAccess{Installation: 99, Login: "kaji-ade[bot]", Repos: slices.Clone(repos), Permissions: &github.InstallationPermissions{Contents: github.Ptr("read")}},
		Value:        fmt.Sprintf("ghs_read_%d", f.seq),
		ExpiresAt:    time.Now().Add(time.Hour),
	}
	f.reads = append(f.reads, tok)
	return tok, nil
}

func (f *fakeGitHubApp) Owners(context.Context, protocol.CloudGitHubApp) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.owners), f.err
}

func (f *fakeGitHubApp) RevokeToken(_ context.Context, token string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = append(f.revoked, token)
	return nil
}

func gitCredentialFill(t *testing.T, home, path string) string {
	t.Helper()
	cmd := exec.Command("git", "credential", "fill")
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "HOME="+home, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
	input := "protocol=https\nhost=github.com\n"
	if path != "" {
		input += "path=" + path + "\n"
	}
	cmd.Stdin = strings.NewReader(input + "\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git credential fill failed: %v\n%s", err, out)
	}
	return string(out)
}

func TestAHostThatJoinsGetsGitHubAppByItself(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("credential helper script uses POSIX sh")
	}
	w := newWorld(t)
	ghDir := filepath.Join(w.home, ".config", "gh")
	w.node.o.GHDir = ghDir
	w.node.o.CheckGH = func(context.Context, string) bool { return false }
	var installed []string
	var masked []string
	w.node.o.Mask = func(_, v string) { masked = append(masked, v) }
	w.node.o.Install = func(_ context.Context, program, _ string) error {
		installed = append(installed, program)
		return nil
	}
	app := &fakeGitHubApp{
		write:  true,
		byInst: map[int64][]string{1: {"acme/app", "acme/lib"}},
		owners: []string{"acme"},
	}
	w.m.o.GitHubTokens = app
	w.m.o.GitIdentity = func(context.Context) (string, string) { return "Kaji Bot", "kaji@example.com" }
	// Automatic mode, and EveryAPI is NOT signed in: GitHub App must still provision.
	w.m.o.Account = func(context.Context) error { return errors.New("not signed in") }
	w.settings, _ = protocol.NodeCredentialsConfig{
		GitHubApp: protocol.CloudGitHubApp{ID: 42, KeyFile: "/key.pem"},
	}.Resolve()
	w.mine = []string{"https://github.com/Acme/App.git"}

	w.round()
	list, err := w.m.List()
	if err != nil || len(list.Nodes) != 1 || !list.Nodes[0].GitHubReady {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if !slices.Contains(installed, "gh") {
		t.Errorf("gh was not installed: %v", installed)
	}
	hostsPath := filepath.Join(ghDir, "hosts.yml")
	hostsBytes, err := os.ReadFile(hostsPath)
	if err != nil || !strings.Contains(string(hostsBytes), "oauth_token: ghs_token_1") || !strings.Contains(string(hostsBytes), "git_protocol: https") {
		t.Fatalf("hosts.yml = %q, %v", hostsBytes, err)
	}
	if info, err := os.Stat(hostsPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("hosts.yml mode = %v, %v", info, err)
	}
	if !slices.Contains(masked, "ghs_token_1") {
		t.Errorf("token was not masked: %v", masked)
	}
	if len(w.live()) != 1 || w.live()[0].Kind != protocol.NodeCredentialGitHubToken || w.live()[0].Scope != "acme/app" {
		t.Fatalf("ledger = %+v", w.live())
	}
	// Real git reads the token and rewrites SSH URLs to HTTPS for push repos.
	if out := gitCredentialFill(t, w.home, "Acme/App.git"); !strings.Contains(out, "password=ghs_token_1\n") {
		t.Fatalf("git credential fill = %q", out)
	}
	for _, addr := range []string{"git@github.com:Acme/App.git", "git@github.com:acme/app.git", "ssh://git@github.com/acme/app.git"} {
		cmd := exec.Command("git", "ls-remote", "--get-url", addr)
		cmd.Dir = w.home
		cmd.Env = append(os.Environ(), "HOME="+w.home, "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.Output()
		if err != nil || !strings.HasPrefix(strings.ToLower(strings.TrimSpace(string(out))), "https://github.com/acme/app.git") {
			t.Errorf("%s -> %q, %v", addr, out, err)
		}
	}
	// Git identity was set.
	if name, _ := w.node.git(t.Context(), "--includes", "--get", "user.name"); name != "Kaji Bot" {
		t.Errorf("user.name = %q", name)
	}
	// Real gh binary (when available) reads the provisioned hosts.yml directly.
	if ghPath, err := exec.LookPath("gh"); err == nil {
		cmd := exec.Command(ghPath, "auth", "token", "--hostname", "github.com")
		cmd.Env = []string{"HOME=" + w.home, "GH_CONFIG_DIR=" + ghDir, "PATH=" + os.Getenv("PATH")}
		out, err := cmd.CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != "ghs_token_1" {
			t.Errorf("gh auth token = %q, %v", out, err)
		}
	}

	// Token renews once less than 30m remains, without duplicating the ledger row.
	w.m.mu.Lock()
	ns := w.m.nodes["kaji-n1"]
	w.m.mu.Unlock()
	ns.gitHub.ExpiresAt = time.Now().Add(20 * time.Minute)
	w.round()
	if len(app.issued) != 2 || len(w.live()) != 1 {
		t.Fatalf("after renewal: issued %d, ledger %+v", len(app.issued), w.live())
	}
	if out := gitCredentialFill(t, w.home, "Acme/App.git"); !strings.Contains(out, "password=ghs_token_2\n") {
		t.Fatalf("git did not pick up renewed token: %q", out)
	}

	// Turning node_credentials off revokes the in-memory token and removes Kaji's hosts.yml and gitconfig.
	w.settings.Enabled = false
	w.round()
	if !slices.Contains(app.revoked, "ghs_token_2") || len(w.live()) != 0 {
		t.Fatalf("after disable: revoked %v, live %+v", app.revoked, w.live())
	}
	if _, err := os.Stat(hostsPath); !os.IsNotExist(err) {
		t.Errorf("hosts.yml still exists after Clear: %v", err)
	}
}

// A host whose token covers other repositories than before keeps a record of the old ones until they expire, which says nothing about the token it has now.
func TestExpiredRecordOfAGitHubTokenKeepsTheCurrentOne(t *testing.T) {
	w := newWorld(t)
	w.node.o.GHDir = filepath.Join(w.home, ".config", "gh")
	w.node.o.CheckGH = func(context.Context, string) bool { return false }
	app := &fakeGitHubApp{write: true, byInst: map[int64][]string{1: {"acme/app", "acme/lib"}}, owners: []string{"acme"}}
	w.m.o.GitHubTokens = app
	w.settings, _ = protocol.NodeCredentialsConfig{GitHubApp: protocol.CloudGitHubApp{ID: 42, KeyFile: "/key.pem"}}.Resolve()
	w.mine = []string{"https://github.com/acme/app.git"}
	w.round()
	node := func() *nodeState {
		w.m.mu.Lock()
		defer w.m.mu.Unlock()
		return w.m.nodes["kaji-n1"]
	}
	current := node().gitHub.Value
	if current == "" {
		t.Fatal("the host has no token")
	}
	for _, tc := range []struct {
		what, scope string
		repos       []string
	}{
		{"a token of the whole installation", "acme/old", nil},
		{"a token of other repositories", node().gitHub.Login, []string{"acme/app"}},
	} {
		node().gitHub.Repos = tc.repos
		past := time.Now().Add(-time.Minute)
		if err := w.m.o.Store.SaveNodeCredential(protocol.NodeCredential{ID: "old-" + tc.scope, Kind: protocol.NodeCredentialGitHubToken, Node: "kaji-n1", Name: "old", Scope: tc.scope, IssuedAt: past.Add(-time.Hour), InstalledAt: &past, ExpiresAt: past}); err != nil {
			t.Fatal(err)
		}
		hosts, err := w.m.o.Hosts.List()
		if err != nil {
			t.Fatal(err)
		}
		w.m.sweep(hosts, w.settings)
		if slices.Contains(app.revoked, current) || node().gitHub.Value != current {
			t.Fatalf("%s: the expired record of %s ended it", tc.what, tc.scope)
		}
	}
	if slices.ContainsFunc(w.live(), func(c protocol.NodeCredential) bool { return strings.HasPrefix(c.ID, "old-") }) {
		t.Errorf("an expired record is still live: %+v", w.live())
	}
}

func TestHostGitHubAppPreservesWorkingUserSignInAndReplacesExpired(t *testing.T) {
	w := newWorld(t)
	ghDir := filepath.Join(w.home, ".config", "gh")
	w.node.o.GHDir = ghDir
	if err := os.MkdirAll(ghDir, 0o700); err != nil {
		t.Fatal(err)
	}
	userHosts := "github.com:\n    user: alice\n    oauth_token: gho_user_token\n"
	hostsPath := filepath.Join(ghDir, "hosts.yml")
	if err := os.WriteFile(hostsPath, []byte(userHosts), 0o600); err != nil {
		t.Fatal(err)
	}
	app := &fakeGitHubApp{write: true, byInst: map[int64][]string{1: {"acme/app"}}}
	w.m.o.GitHubTokens = app
	w.settings, _ = protocol.NodeCredentialsConfig{
		GitHubApp: protocol.CloudGitHubApp{ID: 42, KeyFile: "/key.pem"},
	}.Resolve()
	w.mine = []string{"https://github.com/acme/app.git"}

	// Working user sign-in stays untouched.
	w.node.o.CheckGH = func(context.Context, string) bool { return false }
	w.round()
	if b, _ := os.ReadFile(hostsPath); string(b) != userHosts || len(app.issued) != 0 {
		t.Fatalf("working user sign-in was touched: %q, issued %d", b, len(app.issued))
	}
	if list, _ := w.m.List(); !slices.Contains(list.Nodes[0].Own, "github") {
		t.Errorf("own = %v", list.Nodes[0].Own)
	}

	// Expired user sign-in (even if `gh auth token` still prints the expired token) is backed up and replaced.
	w.signedIn = true
	w.node.o.CheckGH = func(context.Context, string) bool { return true }
	w.round()
	if b, _ := os.ReadFile(hostsPath); !strings.Contains(string(b), "oauth_token: ghs_token_1") {
		t.Fatalf("expired hosts.yml was not replaced: %q", b)
	}
	if bak, err := os.ReadFile(filepath.Join(w.node.o.Dir, "gh-ended")); err != nil || string(bak) != userHosts {
		t.Fatalf("gh-ended backup = %q, %v", bak, err)
	}
	if list, _ := w.m.List(); !list.Nodes[0].GitHubReady {
		t.Errorf("expected GitHubReady after replacing expired hosts.yml: %+v", list.Nodes[0])
	}
}

func TestHostGitHubAppDeployKeyReadReposAndOpenRepos(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("credential helper script uses POSIX sh")
	}
	w := newWorld(t)
	ghDir := filepath.Join(w.home, ".config", "gh")
	w.node.o.GHDir = ghDir
	w.node.o.CheckGH = func(context.Context, string) bool { return false }
	app := &fakeGitHubApp{
		write:  true,
		byInst: map[int64][]string{1: {"acme/app", "acme/lib"}, 2: {"other/tool"}},
		owners: []string{"acme", "other"},
	}
	w.m.o.GitHubTokens = app
	w.settings = protocol.NodeCredentials{
		Enabled:       true,
		QuotaUSD:      50,
		DeployKeys:    true,
		InstallAgents: false,
		Repos:         []string{"acme/app"},
		ReadRepos:     []string{"priv/mod"},
	}
	w.mine = []string{"https://github.com/acme/lib.git"}
	w.theirs = []string{"https://github.com/acme/lib.git"}

	w.round()
	if len(w.keys) != 2 {
		t.Fatalf("keys without an app: %v", w.keys)
	}
	// The host keeps its deploy keys for acme/app and acme/lib, and gets a GitHub App token and a read token for priv/mod.
	w.settings.GitHubApp = protocol.CloudGitHubApp{ID: 42, KeyFile: "/key.pem"}
	w.round()
	if len(app.issued) != 1 || len(app.reads) != 1 {
		t.Fatalf("issued %d, reads %d", len(app.issued), len(app.reads))
	}
	// hosts.yml uses ssh git_protocol when deploy keys are present.
	if b, _ := os.ReadFile(filepath.Join(ghDir, "hosts.yml")); !strings.Contains(string(b), "git_protocol: ssh") {
		t.Fatalf("expected ssh git_protocol with deploy keys: %s", b)
	}
	// Read-only credential helper serves the read token for priv/mod.
	if out := gitCredentialFill(t, w.home, "priv/mod.git"); !strings.Contains(out, "password=ghs_read_2\n") {
		t.Fatalf("priv/mod credential fill = %q", out)
	}
	// Prepare for a repository already covered by the token is a fast-path (no extra token issued).
	if err := w.m.Prepare(t.Context(), "host-1", "https://github.com/acme/app.git"); err != nil {
		t.Fatal(err)
	}
	if len(app.issued) != 1 {
		t.Fatalf("fast-path issued another token: %d", len(app.issued))
	}
	// OpenRepos for a repository in a second installation issues a token for that installation.
	if err := w.m.OpenRepos(t.Context(), "host-1", []string{"other/tool"}); err != nil {
		t.Fatal(err)
	}
	if len(app.issued) != 2 || !slices.Equal(app.issued[1].Repos, []string{"other/tool"}) {
		t.Fatalf("OpenRepos issued %+v", app.issued)
	}
	// Neither that nor a project that comes later adds a key, which GitHub would mail about.
	w.mine = append(w.mine, "https://github.com/acme/web.git")
	w.theirs = w.mine
	w.round()
	if len(w.keys) != 2 || w.keys["acme/app kaji-node-n1"] == "" || w.keys["acme/lib kaji-node-n1"] == "" {
		t.Fatalf("keys with an app: %v", w.keys)
	}
	// Setting github: off revokes both the GitHub App token and the read token.
	w.settings.GitHubOff = true
	w.settings.DeployKeys = false
	w.round()
	if !slices.Contains(app.revoked, app.issued[len(app.issued)-1].Value) || !slices.Contains(app.revoked, "ghs_read_2") {
		t.Fatalf("github: off did not revoke tokens: %v", app.revoked)
	}
}

// TestReadTokensLeaveTheHost takes a host with read-only tokens through the ways in which one ends. The token must go from its disk, and Git must stop using it: its helper replaces every other one, so what the user signed in with would not be tried.
func TestReadTokensLeaveTheHost(t *testing.T) {
	start := func(t *testing.T) (*world, *fakeGitHubApp) {
		w := newWorld(t)
		w.node.o.GHDir = filepath.Join(w.home, ".config", "gh")
		w.node.o.CheckGH = func(context.Context, string) bool { return false }
		app := &fakeGitHubApp{write: true, byInst: map[int64][]string{1: {"acme/app"}}}
		w.m.o.GitHubTokens = app
		w.settings = protocol.NodeCredentials{Enabled: true, QuotaUSD: 50, GitHubApp: protocol.CloudGitHubApp{ID: 42, KeyFile: "/key.pem"}, ReadRepos: []string{"priv/mod", "corp/lib"}}
		w.mine = []string{"https://github.com/acme/app.git"}
		w.round()
		return w, app
	}
	check := func(t *testing.T, w *world, want ...string) {
		t.Helper()
		helpers, _ := w.node.git(t.Context(), "--includes", "--get-regexp", `^credential\..*\.helper$`)
		for owner, repo := range map[string]string{"priv": "priv/mod", "corp": "corp/lib"} {
			_, err := os.Stat(w.node.readTokenFile(owner))
			onDisk, used := err == nil, strings.Contains(helpers, "https://github.com/"+repo+".helper")
			if has := slices.Contains(want, owner); onDisk != has || used != has {
				t.Errorf("the token for %s is on the disk: %v, used by Git: %v, want %v", repo, onDisk, used, has)
			}
		}
	}
	age := func(t *testing.T, w *world, owner string, by time.Duration) {
		t.Helper()
		then := time.Now().Add(-by)
		if err := os.Chtimes(w.node.readTokenFile(owner), then, then); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("it expired and its issuer is gone", func(t *testing.T) {
		w, _ := start(t)
		check(t, w, "priv", "corp")
		// From here on these are the rounds of the host's own daemon, which nobody reaches.
		w.m.o.Node, w.hosts = w.node, nil
		w.m.o.Paused = func() bool { return true }
		age(t, w, "priv", 61*time.Minute)
		age(t, w, "corp", 50*time.Minute)
		w.round()
		check(t, w, "corp")
		age(t, w, "corp", 61*time.Minute)
		w.round()
		check(t, w)
		if _, err := os.Stat(w.node.readCredentialFile()); !os.IsNotExist(err) {
			t.Errorf("the helper without a token is still there: %v", err)
		}
	})
	t.Run("the user signed in", func(t *testing.T) {
		w, _ := start(t)
		if err := os.WriteFile(w.node.ghHostsFile(), []byte("github.com:\n    user: alice\n    oauth_token: gho_user\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		w.round()
		check(t, w)
	})
	t.Run("the list has the repository no more", func(t *testing.T) {
		w, app := start(t)
		token, err := os.ReadFile(w.node.readTokenFile("priv"))
		if err != nil {
			t.Fatal(err)
		}
		w.settings.ReadRepos = []string{"corp/lib"}
		w.round()
		check(t, w, "corp")
		if !slices.Equal(app.revoked, []string{string(token)}) {
			t.Errorf("revoked %v, want %s", app.revoked, token)
		}
		var live []string
		for _, c := range w.live() {
			if c.Kind == protocol.NodeCredentialGitHubToken {
				live = append(live, c.Scope)
			}
		}
		slices.Sort(live)
		if want := []string{"acme/app", "corp/lib"}; !slices.Equal(live, want) {
			t.Errorf("the record has %v as active, want %v", live, want)
		}
	})
	t.Run("the token of gh covers the repository", func(t *testing.T) {
		w, app := start(t)
		app.byInst[1] = []string{"acme/app", "priv/mod"}
		w.mine = append(w.mine, "https://github.com/priv/mod.git")
		w.round()
		check(t, w, "corp")
		if !slices.ContainsFunc(w.live(), func(c protocol.NodeCredential) bool { return c.Scope == "priv/mod" }) {
			t.Error("the record lost priv/mod, which the token of gh opens")
		}
	})
	t.Run("GitHub is off", func(t *testing.T) {
		w, _ := start(t)
		w.settings.GitHubOff = true
		w.round()
		check(t, w)
	})
	t.Run("GitHub is off and there is no EveryAPI account", func(t *testing.T) {
		w, _ := start(t)
		w.settings.Automatic = true
		w.m.o.Account = func(context.Context) error { return errors.New("not signed in") }
		w.settings.GitHubOff = true
		w.round()
		check(t, w)
	})
	t.Run("an older daemon keeps it", func(t *testing.T) {
		w, _ := start(t)
		w.m.o.Hosts = keepsReadTokens{w}
		installs := 0
		w.node.o.Changed = func() { installs++ }
		w.settings.ReadRepos = nil
		w.round()
		if installs != 0 {
			t.Errorf("it was asked %d times for what it cannot do", installs)
		}
	})
}

func TestHostGitHubAppOlderDaemonAndControlHandover(t *testing.T) {
	t.Run("older daemon without GitHub token support", func(t *testing.T) {
		w := newWorld(t)
		app := &fakeGitHubApp{write: true, byInst: map[int64][]string{1: {"acme/app"}}}
		w.m.o.GitHubTokens = app
		w.settings, _ = protocol.NodeCredentialsConfig{
			GitHubApp: protocol.CloudGitHubApp{ID: 42, KeyFile: "/key.pem"},
		}.Resolve()
		w.m.o.Account = func(context.Context) error { return errors.New("not signed in") }
		// Wrap Hosts to simulate an older node that returns SupportsGitHubToken: false.
		w.m.o.Hosts = oldHostWrapper{w}
		w.round()
		list, _ := w.m.List()
		if len(app.issued) != 0 || len(w.live()) != 0 || list.Nodes[0].GitHubReady || !strings.Contains(strings.Join(list.Nodes[0].Missing, " "), "too old") {
			t.Fatalf("older daemon: issued %d, live %+v, node %+v", len(app.issued), w.live(), list.Nodes[0])
		}
	})

	t.Run("control handover keeps GHHosts for replacement", func(t *testing.T) {
		w := newWorld(t)
		ghDir := filepath.Join(w.home, ".config", "gh")
		w.node.o.GHDir = ghDir
		w.node.o.CheckGH = func(context.Context, string) bool { return false }
		control := "kaji-main"
		w.node.o.Control = func() string { return control }
		if err := w.node.Install(t.Context(), protocol.NodeInstallRequest{
			Issuer:      "kaji-main",
			GitHubToken: &protocol.NodeGitHubToken{Login: "kaji-ade[bot]", Token: "ghs_old"},
		}); err != nil {
			t.Fatal(err)
		}
		control = "kaji-next"
		resp, err := w.node.Prepare(t.Context(), protocol.NodePrepareRequest{Issuer: "kaji-next", GitHubApp: true})
		if err != nil || resp.OwnGH || !resp.HasGitHubToken {
			t.Fatalf("handover Prepare = %+v, %v", resp, err)
		}
		if err := w.node.Install(t.Context(), protocol.NodeInstallRequest{
			Issuer:      "kaji-next",
			GitHubToken: &protocol.NodeGitHubToken{Login: "kaji-ade[bot]", Token: "ghs_new"},
		}); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(filepath.Join(ghDir, "hosts.yml")); !strings.Contains(string(b), "oauth_token: ghs_new") {
			t.Fatalf("new issuer could not replace hosts.yml: %s", b)
		}
	})
}

type oldHostWrapper struct{ *world }

func (o oldHostWrapper) Call(ctx context.Context, id, msgType string, req, out any) error {
	err := o.world.Call(ctx, id, msgType, req, out)
	if msgType == protocol.MsgNodeCredentialsPrepareReq && err == nil {
		out.(*protocol.NodePrepareResponse).SupportsGitHubToken = false
	}
	return err
}

// keepsReadTokens is a node from before one could be told to end a read-only token.
type keepsReadTokens struct{ *world }

func (o keepsReadTokens) Call(ctx context.Context, id, msgType string, req, out any) error {
	err := o.world.Call(ctx, id, msgType, req, out)
	if msgType == protocol.MsgNodeCredentialsPrepareReq && err == nil {
		out.(*protocol.NodePrepareResponse).EndsReadTokens = false
	}
	return err
}
