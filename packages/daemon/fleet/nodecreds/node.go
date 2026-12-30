//go:build !js

// Package nodecreds gives every node of the fleet credentials of its own. One daemon issues, renews and revokes them (Manager); the daemon of each node keeps what it was given (Node).
package nodecreds

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/internal/gitbin"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/crypto/ssh"
)

const (
	installTimeout = 5 * time.Minute
	gitTimeout     = 30 * time.Second
	// moreInstallTimeout is for each of moreAgents, which nothing waits for, and moreInstallAgain spaces the tries of one that failed, since each can download hundreds of megabytes.
	moreInstallTimeout = 15 * time.Minute
	moreInstallAgain   = time.Hour
)

const gitHubKnownHost = "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl\n"

// gitSSH is Git's SSH command on a node. GitHub ties a deploy key to one repository, so it takes the key of the one Git asks for. A repository whose name only begins like one with a key was sent here by the same rewrite; any key logs in to read it if it is public. Everything else goes to ssh as the user set it up.
const gitSSH = `#!/bin/sh
dir=%s
github=
for arg; do
  [ "$arg" = git@github.com ] && github=1
  last=$arg
done
if [ -n "$github" ]; then
  repo=$(printf %%s "$last" | cut -d ' ' -f 2 | tr -d "'" | sed 's|^/||; s|\.git$||; s|/|+|' | tr A-Z a-z)
  key=$dir/keys/$repo
  if [ ! -f "$key" ]; then
    for k in "$dir"/keys/*; do
      case "$repo" in "${k##*/}"*) key=$k ;; esac
    done
  fi
  [ -f "$key" ] && exec ssh -i "$key" -o IdentitiesOnly=yes -o "UserKnownHostsFile=\"$dir/known_hosts\"" "$@"
fi
exec ssh "$@"
`

type agentInstall struct{ program, command string }

// agentInstalls are the programs that sessions through EveryAPI need at least, with their publishers' installers for one user. A host has them before it gets its credentials.
var agentInstalls = []agentInstall{
	{"everyapi", "curl -fsSL https://dl.everyapi.ai/install.sh | bash"},
	{"claude", "curl -fsSL https://claude.ai/install.sh | bash"},
}

// moreAgents are the other programs that EveryAPI starts for the providers of Kaji. They come in the background, as together they are too large to hold up the credentials. All go to folders that toolpath.Augment has on the PATH, and none edits a shell profile where that can be avoided.
// Note: see .agents/notes/implemented/bug-fix/2026-12-30-a-connected-host-gets-every-agent.md.
var moreAgents = []agentInstall{
	piInstall, // the smallest, and a restart of the daemon ends what is not done
	{"codex", "curl -fsSL https://chatgpt.com/codex/install.sh | CODEX_NON_INTERACTIVE=1 sh"},
	{"agy", "curl -fsSL https://antigravity.google/cli/install.sh | bash"},
	{"opencode", "curl -fsSL https://opencode.ai/install | bash -s -- --no-modify-path"},
}

var piInstall = agentInstall{"pi", installPi}

// installPi takes the build of Pi with its own runtime, as cloud images do: its publisher's installer needs Node.js and npm. Pi reads its themes from the folder of the program.
const installPi = `set -e
case "$(uname -s)" in Linux) os=linux ;; Darwin) os=darwin ;; *) echo "there is no build of Pi for $(uname -s)"; exit 1 ;; esac
case "$(uname -m)" in x86_64 | amd64) arch=x64 ;; aarch64 | arm64) arch=arm64 ;; *) echo "there is no build of Pi for $(uname -m)"; exit 1 ;; esac
file=pi-$os-$arch.tar.gz
from=https://github.com/earendil-works/pi/releases/latest/download
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cd "$dir"
curl -fsSL -o "$file" "$from/$file"
curl -fsSL -o sums "$from/SHA256SUMS"
awk -v file="$file" '$2 == file' sums >sum
[ -s sum ] || { echo "$file has no published checksum"; exit 1; }
if command -v sha256sum >/dev/null; then sha256sum -c sum; else shasum -a 256 -c sum; fi
mkdir -p "$HOME/.local/lib" "$HOME/.local/bin"
tar -xzf "$file" -C "$HOME/.local/lib" pi
ln -sf ../lib/pi/pi "$HOME/.local/bin/pi"
`

// NodeOptions connect a Node to its computer.
type NodeOptions struct {
	// Dir holds the keys, Home is the user's home folder.
	Dir, Home string
	// EveryAPIFile is where the everyapi CLI keeps its sign-in.
	EveryAPIFile string
	// SignedInToGitHub reports whether the user gave this computer access to GitHub.
	SignedInToGitHub func(ctx context.Context) bool
	// Projects lists the addresses of the repositories here.
	Projects func(ctx context.Context) []string
	// Mask hides a value in the output of sessions.
	Mask func(name, value string)
	// Control returns the serverId of the control computer of the fleet, whose credentials replace those of another issuer; it may be nil.
	Control func() string
	// Changed is called when agents may work now that did not before.
	Changed func()
	// QuotaUsed hears how much this computer's token could spend when that is used up, and 0 when it is not; it may be nil.
	QuotaUsed func(limitUSD float64)
	// Verify looks at the agent that sessions through EveryAPI need at least and returns why it is not ready; it may be nil.
	Verify func(ctx context.Context) error
	// Install runs the installer of a program unless it is there.
	Install func(ctx context.Context, program, command string) error
	// Has reports whether a program is on the PATH.
	Has func(program string) bool
}

// Node keeps the credentials that this computer was given. It never replaces what its user set up.
type Node struct {
	o  NodeOptions
	mu sync.Mutex

	// The installation of moreAgents, which goes on without mu and ends with the node.
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	moreMu sync.Mutex
	more   moreInstalls
}

type moreInstalls struct {
	running, closed bool
	// last is when each program was tried, and failed why it is still missing.
	last   map[string]time.Time
	failed map[string]string
}

// held is what Kaji put on this computer. Hashes tell it from what the user put in its place.
type held struct {
	Issuer   string            `json:"issuer,omitempty"`
	EveryAPI string            `json:"everyapi,omitempty"`
	Repos    []string          `json:"repos,omitempty"`
	Files    map[string]string `json:"files,omitempty"`
	// QuotaUsedUSD is what the token could spend, once that is used up.
	QuotaUsedUSD float64 `json:"quotaUsedUsd,omitempty"`
	// Writing has the hash of a file, or of the key at everyAPIEntry, that is about to be written. After a stop it tells that the file is Kaji's.
	Writing map[string]string `json:"writing,omitempty"`
}

// everyAPIEntry stands for the sign-in of the everyapi CLI in held.Writing. It is no path that ValidNodeFile accepts.
const everyAPIEntry = ""

func NewNode(o NodeOptions) *Node {
	if o.Install == nil {
		o.Install = installProgram
	}
	if o.Has == nil {
		o.Has = func(program string) bool { _, err := exec.LookPath(program); return err == nil }
	}
	n := &Node{o: o, more: moreInstalls{last: map[string]time.Time{}, failed: map[string]string{}}}
	n.ctx, n.cancel = context.WithCancel(context.Background())
	if h, err := n.load(); err == nil {
		if h.EveryAPI != "" {
			n.maskKey(h)
		}
		n.quotaChanged(h)
	}
	return n
}

func hash(b string) string {
	sum := sha256.Sum256([]byte(b))
	return hex.EncodeToString(sum[:])
}

func (n *Node) stateFile() string { return filepath.Join(n.o.Dir, "state.json") }
func (n *Node) gitConfig() string { return filepath.Join(n.o.Dir, "gitconfig") }
func (n *Node) sshFile() string   { return filepath.Join(n.o.Dir, "git-ssh") }

func (n *Node) keyFile(repo string) string {
	return filepath.Join(n.o.Dir, "keys", strings.ToLower(strings.ReplaceAll(repo, "/", "+")))
}

var (
	nodecredsJSONMarshalOpts   = jsonv1.DefaultOptionsV1()
	nodecredsJSONUnmarshalOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsonv1.ReportErrorsWithLegacySemantics(false),
	)
)

func (n *Node) load() (held, error) {
	var h held
	b, err := os.ReadFile(n.stateFile())
	if errors.Is(err, fs.ErrNotExist) {
		return h, nil
	}
	if err != nil {
		return h, err
	}
	if err := jsonv2.Unmarshal(b, &h, nodecredsJSONUnmarshalOpts); err != nil {
		return h, err
	}
	n.settle(&h)
	return h, nil
}

// settle takes over what was written before a stop. What was not written yet is as it was before.
func (n *Node) settle(h *held) {
	for entry, sum := range h.Writing {
		if entry == everyAPIEntry {
			now := *h
			now.EveryAPI = sum
			if key, own, err := n.everyAPI(now); err == nil && key != "" && !own {
				h.EveryAPI = sum
			}
		} else if b, err := os.ReadFile(n.path(entry)); err == nil && hash(string(b)) == sum {
			h.wrote(entry, sum)
		}
	}
	h.Writing = nil
}

func (h *held) wrote(entry, sum string) {
	if entry == everyAPIEntry {
		h.EveryAPI = sum
		return
	}
	if h.Files == nil {
		h.Files = map[string]string{}
	}
	h.Files[entry] = sum
}

// write writes a file of Kaji's and records it. The record is announced first, because a file that no state knows would count as the user's.
func (n *Node) write(h *held, entry, sum, path string, content []byte) error {
	h.Writing = map[string]string{entry: sum}
	if err := n.save(*h); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := config.WriteFileAtomic(path, content, 0o600); err != nil {
		return err
	}
	h.wrote(entry, sum)
	h.Writing = nil
	return n.save(*h)
}

func (n *Node) save(h held) error {
	b, err := jsonv2.Marshal(&h, nodecredsJSONMarshalOpts)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(n.o.Dir, 0o700); err != nil {
		return err
	}
	return config.WriteFileAtomic(n.stateFile(), b, 0o600)
}

// everyAPI reads the sign-in of the everyapi CLI: the relay key, and whether it is the user's own.
func (n *Node) everyAPI(h held) (key string, own bool, err error) {
	b, err := os.ReadFile(n.o.EveryAPIFile)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", true, err
	}
	var file struct {
		AccessToken string `json:"access_token"`
		RelayKey    string `json:"relay_key"`
	}
	if jsonv2.Unmarshal(b, &file, nodecredsJSONUnmarshalOpts) != nil {
		return "", true, nil
	}
	if file.AccessToken == "" && file.RelayKey == "" && h.EveryAPI != "" {
		// The CLI deleted Kaji's key, because the gateway refused it.
		return "", false, nil
	}
	return file.RelayKey, file.AccessToken != "" || h.EveryAPI == "" || hash(file.RelayKey) != h.EveryAPI, nil
}

func (n *Node) maskKey(h held) {
	if key, own, err := n.everyAPI(h); err == nil && !own && n.o.Mask != nil {
		n.o.Mask("EVERYAPI_NODE_KEY", key)
	}
}

func (n *Node) git(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"config", "--global"}, args...)...)
	cmd.Dir, cmd.Env = n.o.Home, append(os.Environ(), "HOME="+n.o.Home)
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// ownGitHub reports whether git reaches GitHub, or SSH at all, in a way that the user chose.
func (n *Node) ownGitHub(ctx context.Context) bool {
	if n.o.SignedInToGitHub(ctx) {
		return true
	}
	command, _ := n.git(ctx, "--includes", "--get", "core.sshCommand")
	return command != "" && command != n.sshCommand()
}

func (n *Node) sshCommand() string { return shellQuote(filepath.ToSlash(n.sshFile())) }

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (n *Node) refuse(h held, issuer string) error {
	switch {
	case issuer == "":
		return errors.New("credentials need the ID of the daemon that issued them")
	case h.Issuer != "" && h.Issuer != issuer:
		return fmt.Errorf("this computer has credentials from the daemon %s; turn them off there first", h.Issuer)
	}
	return nil
}

// follow lets the control computer take the place of another issuer. The keys for GitHub go, because it cannot add those of another issuer again; the rest stays until it is replaced.
func (n *Node) follow(ctx context.Context, h held, issuer string) (held, error) {
	if h.Issuer == "" || h.Issuer == issuer || issuer == "" || n.o.Control == nil || n.o.Control() != issuer {
		return h, n.refuse(h, issuer)
	}
	if err := n.dropGitHub(ctx); err != nil {
		return h, err
	}
	h.Issuer, h.Repos = issuer, nil
	return h, n.save(h)
}

// Prepare says what this computer has and makes what the issuer needs from it. The private keys never leave it.
func (n *Node) Prepare(ctx context.Context, req protocol.NodePrepareRequest) (protocol.NodePrepareResponse, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	var resp protocol.NodePrepareResponse
	h, err := n.load()
	if err == nil {
		h, err = n.follow(ctx, h, req.Issuer)
	}
	if err != nil {
		return resp, err
	}
	key, own, err := n.everyAPI(h)
	if err != nil {
		return resp, err
	}
	resp.OwnEveryAPI, resp.HasEveryAPI = own, !own && key != ""
	resp.OwnGitHub = n.ownGitHub(ctx)
	resp.Projects = n.o.Projects(ctx)
	for path, sum := range h.Files {
		if b, err := os.ReadFile(n.path(path)); err == nil && hash(string(b)) == sum {
			resp.HasFiles = append(resp.HasFiles, path)
		}
	}
	slices.Sort(resp.HasFiles)
	// Also where the user signed in to EveryAPI: that brings no agent, and without one the providers stay unavailable.
	if req.EveryAPI && req.Agents {
		came := false
		for _, a := range agentInstalls {
			had := n.o.Has(a.program)
			installCtx, cancel := context.WithTimeout(ctx, installTimeout)
			err := n.o.Install(installCtx, a.program, a.command)
			cancel()
			if err != nil {
				resp.Missing = append(resp.Missing, couldNotInstall(a.program, err))
			}
			came = came || err == nil && !had
		}
		// Where the user signed in, no Install follows that would say so.
		if came && resp.OwnEveryAPI && n.o.Changed != nil {
			n.o.Changed()
		}
		resp.Missing = append(resp.Missing, n.installMore(moreAgents)...)
	}
	if req.Verify && key != "" && n.o.Verify != nil {
		if err := n.o.Verify(ctx); err != nil {
			resp.Missing = append(resp.Missing, noSessions+err.Error())
		} else {
			resp.Ready = true
		}
	}
	if resp.OwnGitHub {
		// The user signed in after Kaji did. Its own access reaches more, so nothing of Kaji's stays in its way.
		if len(h.Repos) > 0 {
			h.Repos = nil
			err = errors.Join(n.dropGitHub(ctx), n.save(h))
		}
		return resp, err
	}
	resp.Keys = map[string]string{}
	for _, repo := range req.Repos {
		if !validRepo(repo) {
			return resp, fmt.Errorf("%q is not a GitHub repository", repo)
		}
		public, made, err := n.key(repo)
		if err != nil {
			return resp, err
		}
		resp.Keys[repo] = public
		if made && hasRepo(h.Repos, repo) {
			// Its key was deleted here, and GitHub knows only that one.
			h.Repos = slices.DeleteFunc(h.Repos, func(r string) bool { return strings.EqualFold(r, repo) })
			if err := n.save(h); err != nil {
				return resp, err
			}
		}
		if hasRepo(h.Repos, repo) {
			resp.HasRepos = append(resp.HasRepos, repo)
		}
	}
	return resp, nil
}

var repoName = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)

func validRepo(repo string) bool { return repoName.MatchString(repo) }

// key returns the public key of a repository and makes the pair if there is none.
func (n *Node) key(repo string) (public string, made bool, err error) {
	path := n.keyFile(repo)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		_, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return "", false, err
		}
		block, err := ssh.MarshalPrivateKey(private, "kaji node")
		if err != nil {
			return "", false, err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return "", false, err
		}
		b, made = pem.EncodeToMemory(block), true
		if err := config.WriteFileAtomic(path, b, 0o600); err != nil {
			return "", false, err
		}
	} else if err != nil {
		return "", false, err
	}
	signer, err := ssh.ParsePrivateKey(b)
	if err != nil {
		return "", false, fmt.Errorf("the key for %s cannot be read", repo)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))), made, nil
}

func (n *Node) path(file string) string { return filepath.Join(n.o.Home, filepath.FromSlash(file)) }

// Install takes over credentials.
func (n *Node) Install(ctx context.Context, req protocol.NodeInstallRequest) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	h, err := n.load()
	if err == nil {
		err = n.refuse(h, req.Issuer)
	}
	if err != nil {
		return err
	}
	h.Issuer = req.Issuer
	if k := req.EveryAPI; k != nil {
		if _, own, err := n.everyAPI(h); err != nil || own {
			return errors.Join(errors.New("the user of this computer signed in to EveryAPI"), err)
		}
		// Only the key: with it the CLI uses models, and cannot manage the account.
		creds := struct {
			APIBase  string `json:"api_base"`
			RelayKey string `json:"relay_key"`
		}{APIBase: k.Gateway, RelayKey: k.Key}
		b, err := jsonv2.Marshal(&creds, nodecredsJSONMarshalOpts)
		if err != nil {
			return err
		}
		if n.o.Mask != nil {
			n.o.Mask("EVERYAPI_NODE_KEY", k.Key)
		}
		h.QuotaUsedUSD = 0
		if err := n.write(&h, everyAPIEntry, hash(k.Key), n.o.EveryAPIFile, b); err != nil {
			return err
		}
		n.quotaChanged(h)
	}
	for _, f := range req.Files {
		if !protocol.ValidNodeFile(f.Path) {
			return fmt.Errorf("%q is no file below the home folder", f.Path)
		}
		path := n.path(f.Path)
		old, err := os.ReadFile(path)
		if err == nil && hash(string(old)) != h.Files[f.Path] || err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%s on this computer is not from Kaji, so it stays as it is", f.Path)
		}
		if err := n.write(&h, f.Path, hash(f.Content), path, []byte(f.Content)); err != nil {
			return err
		}
	}
	if len(req.Repos) > 0 {
		for _, repo := range req.Repos {
			if !validRepo(repo) {
				return fmt.Errorf("%q is not a GitHub repository", repo)
			}
			h.Repos = addRepo(h.Repos, repo)
		}
		if err := n.openGitHub(ctx, h.Repos); err != nil {
			return err
		}
	}
	if err := n.save(h); err != nil {
		return err
	}
	if n.o.Changed != nil {
		n.o.Changed()
	}
	return nil
}

// openGitHub makes git use the keys. All settings are in a file of Kaji's, which the user's configuration only includes.
func (n *Node) openGitHub(ctx context.Context, repos []string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "# Written by Kaji for the deploy keys of this computer.\n[core]\n\tsshCommand = %q\n", n.sshCommand())
	for _, repo := range repos {
		fmt.Fprintf(&b, "[url \"git@github.com:%s\"]\n\tinsteadOf = https://github.com/%s\n", repo, repo)
		// Git compares letter by letter, and people write a name in lower case too.
		if low := strings.ToLower(repo); low != repo {
			fmt.Fprintf(&b, "\tinsteadOf = https://github.com/%s\n", low)
		}
	}
	for path, content := range map[string]string{filepath.Join(n.o.Dir, "known_hosts"): gitHubKnownHost, n.gitConfig(): b.String()} {
		if err := config.WriteFileAtomic(path, []byte(content), 0o600); err != nil {
			return err
		}
	}
	if err := config.WriteFileAtomic(n.sshFile(), fmt.Appendf(nil, gitSSH, shellQuote(filepath.ToSlash(n.o.Dir))), 0o700); err != nil {
		return err
	}
	included, _ := n.git(ctx, "--get-all", "include.path")
	if slices.Contains(strings.Split(included, "\n"), filepath.ToSlash(n.gitConfig())) {
		return nil
	}
	if _, err := n.git(ctx, "--add", "include.path", filepath.ToSlash(n.gitConfig())); err != nil {
		return fmt.Errorf("git could not be set up: %w", err)
	}
	return nil
}

func (n *Node) dropGitHub(ctx context.Context) error {
	included, _ := n.git(ctx, "--get-all", "include.path")
	var err error
	if slices.Contains(strings.Split(included, "\n"), filepath.ToSlash(n.gitConfig())) {
		_, err = n.git(ctx, "--unset-all", "include.path", "^"+regexp.QuoteMeta(filepath.ToSlash(n.gitConfig()))+"$")
	}
	for _, path := range []string{filepath.Join(n.o.Dir, "keys"), n.gitConfig(), n.sshFile()} {
		err = errors.Join(err, os.RemoveAll(path))
	}
	return err
}

// Clear deletes what an issuer gave, and what any issuer gave when it is "". What the user changed since stays.
func (n *Node) Clear(ctx context.Context, issuer string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	h, err := n.load()
	if err != nil || h.Issuer == "" {
		return err
	}
	if issuer != "" {
		if err := n.refuse(h, issuer); err != nil {
			return err
		}
	}
	if key, own, e := n.everyAPI(h); e == nil && !own && key != "" {
		err = errors.Join(err, os.Remove(n.o.EveryAPIFile))
	}
	for _, path := range slices.Sorted(maps.Keys(h.Files)) {
		if b, e := os.ReadFile(n.path(path)); e == nil && hash(string(b)) == h.Files[path] {
			err = errors.Join(err, os.Remove(n.path(path)))
		}
	}
	err = errors.Join(err, n.dropGitHub(ctx))
	if err == nil {
		err = os.RemoveAll(n.o.Dir)
	}
	if n.o.Changed != nil {
		n.o.Changed()
	}
	return err
}

func couldNotInstall(program string, err error) string {
	return program + " could not be installed: " + err.Error()
}

// installMore has the agents of wanted installed that are missing, unless that is going on, and returns what failed the last time.
func (n *Node) installMore(wanted []agentInstall) (failed []string) {
	n.moreMu.Lock()
	defer n.moreMu.Unlock()
	var due []agentInstall
	for _, a := range wanted {
		if n.o.Has(a.program) {
			continue
		}
		if text := n.more.failed[a.program]; text != "" {
			failed = append(failed, text)
		}
		if last, tried := n.more.last[a.program]; !tried || time.Since(last) >= moreInstallAgain {
			due = append(due, a)
		}
	}
	if len(due) == 0 || n.more.running || n.more.closed {
		return failed
	}
	n.more.running = true
	n.wg.Go(func() {
		installed := false
		for _, a := range due {
			if n.ctx.Err() != nil {
				break
			}
			ctx, cancel := context.WithTimeout(n.ctx, moreInstallTimeout)
			err := n.o.Install(ctx, a.program, a.command)
			cancel()
			n.moreMu.Lock()
			n.more.last[a.program] = time.Now()
			delete(n.more.failed, a.program)
			if err != nil {
				n.more.failed[a.program] = couldNotInstall(a.program, err)
			}
			installed = installed || err == nil
			n.moreMu.Unlock()
		}
		n.moreMu.Lock()
		n.more.running = false
		n.moreMu.Unlock()
		if installed && n.ctx.Err() == nil && n.o.Changed != nil {
			n.o.Changed()
		}
	})
	return failed
}

// Close stops an installation in the background and waits for its end.
func (n *Node) Close() {
	n.moreMu.Lock()
	n.more.closed = true
	n.moreMu.Unlock()
	n.cancel()
	n.wg.Wait()
}

func installProgram(ctx context.Context, program, command string) error {
	if _, err := exec.LookPath(program); err == nil {
		return nil
	}
	cmd := exec.CommandContext(ctx, "bash", "-o", "pipefail", "-c", command)
	procgroup.KillOnCancel(cmd)
	cmd.WaitDelay = time.Second
	out := &gitbin.Messages{}
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	// A process that the installer left in the background may hold its output, which is not the installer's failure.
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		text := strings.TrimSpace(out.String())
		return fmt.Errorf("%w: %s", err, text[max(len(text)-300, 0):])
	}
	if _, err := exec.LookPath(program); err != nil {
		return errors.New("its installer put it nowhere on the daemon's PATH")
	}
	return nil
}
