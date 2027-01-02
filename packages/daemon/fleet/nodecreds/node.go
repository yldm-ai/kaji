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
	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/daemon/internal/gitbin"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/crypto/ssh"
)

const (
	installTimeout = 5 * time.Minute
	gitTimeout     = 30 * time.Second
	ghCheckTimeout = 20 * time.Second
	// moreInstallTimeout is for each of moreAgents, which nothing waits for, and moreInstallAgain spaces the tries of one that failed, since each can download hundreds of megabytes.
	moreInstallTimeout = 15 * time.Minute
	moreInstallAgain   = time.Hour
	// readTokenLife is how long GitHub lets an installation token work.
	readTokenLife = time.Hour
)

const gitHubKnownHost = "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl\n"

// gitCredentialScript answers Git with the sign-in of gh, which always has the current token. Where gh is not installed, it reads the token directly from hosts.yml.
const gitCredentialScript = `#!/bin/sh
[ "$1" = get ] || exit 0
if command -v gh >/dev/null; then
  GH_CONFIG_DIR=%s exec gh auth git-credential get
fi
token=$(sed -n 's/^    oauth_token: //p' %s | head -n 1)
[ -n "$token" ] && printf 'username=x-access-token\npassword=%%s\n' "$token"
`

// gitReadScript answers Git with the read-only token of the owner that it is called with.
const gitReadScript = `#!/bin/sh
[ "$2" = get ] || exit 0
token=$(cat %s"/$1") && [ -n "$token" ] && printf 'username=x-access-token\npassword=%%s\n' "$token"
`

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

var ghInstall = agentInstall{"gh", installGH}

// installGH installs the GitHub CLI into ~/.local/bin/gh with checksum verification.
const installGH = `set -e
case "$(uname -s)" in Linux) os=linux; ext=tar.gz ;; Darwin) os=macOS; ext=zip ;; *) echo "there is no build of gh for $(uname -s)"; exit 1 ;; esac
case "$(uname -m)" in x86_64 | amd64) arch=amd64 ;; aarch64 | arm64) arch=arm64 ;; *) echo "there is no build of gh for $(uname -m)"; exit 1 ;; esac
url=$(curl -fsSL -o /dev/null -w '%{url_effective}' https://github.com/cli/cli/releases/latest)
version=${url##*/v}
[ -n "$version" ] && [ "$version" != "$url" ] || { echo "could not find the latest version of gh"; exit 1; }
base=gh_${version}_${os}_${arch}
file=${base}.${ext}
from=https://github.com/cli/cli/releases/download/v${version}
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cd "$dir"
curl -fsSL -o "$file" "$from/$file"
curl -fsSL -o sums "$from/gh_${version}_checksums.txt"
awk -v file="$file" '$2 == file' sums >sum
[ -s sum ] || { echo "$file has no published checksum"; exit 1; }
if command -v sha256sum >/dev/null; then sha256sum -c sum; else shasum -a 256 -c sum; fi
if [ "$ext" = zip ]; then unzip -q "$file"; else tar -xzf "$file"; fi
mkdir -p "$HOME/.local/bin"
install -m 0755 "$base/bin/gh" "$HOME/.local/bin/gh"
`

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
	// GHDir is where gh keeps hosts.yml and config.yml; defaults to Home/.config/gh.
	GHDir string
	// EveryAPIFile is where the everyapi CLI keeps its sign-in.
	EveryAPIFile string
	// SignedInToGitHub reports whether the user gave this computer access to GitHub.
	SignedInToGitHub func(ctx context.Context) bool
	// CheckGH reports whether an existing non-Kaji hosts.yml has ended (HTTP 401 or no github.com sign-in). When nil, runs gh api --hostname github.com rate_limit.
	CheckGH func(ctx context.Context, ghDir string) (ended bool)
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
	// Has reports whether a program that Kaji can run is on the PATH; nil takes any of that name.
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
	Issuer    string              `json:"issuer,omitempty"`
	EveryAPI  string              `json:"everyapi,omitempty"`
	GHHosts   string              `json:"ghHosts,omitempty"`
	Repos     []string            `json:"repos,omitempty"`
	PushRepos []string            `json:"pushRepos,omitempty"`
	ReadRepos map[string][]string `json:"readRepos,omitempty"`
	// OwnerRepos are the repositories that the token of each further owner may write to.
	OwnerRepos map[string][]string `json:"ownerRepos,omitempty"`
	Files      map[string]string   `json:"files,omitempty"`
	// QuotaUsedUSD is what the token could spend, once that is used up.
	QuotaUsedUSD float64 `json:"quotaUsedUsd,omitempty"`
	// Writing has the hash of a file, or of the key at everyAPIEntry / ghHostsEntry, that is about to be written. After a stop it tells that the file is Kaji's.
	Writing map[string]string `json:"writing,omitempty"`
}

// everyAPIEntry and ghHostsEntry stand for the sign-in files of the everyapi and gh CLIs in held.Writing. Neither is a path that ValidNodeFile accepts.
const (
	everyAPIEntry = ""
	ghHostsEntry  = "\x00gh-hosts"
)

func NewNode(o NodeOptions) *Node {
	if o.Has == nil {
		o.Has = func(program string) bool { _, err := exec.LookPath(program); return err == nil }
	}
	if o.Install == nil {
		o.Install = func(ctx context.Context, program, command string) error {
			return installProgram(ctx, program, command, o.Has)
		}
	}
	if o.CheckGH == nil {
		o.CheckGH = checkGHSignInEnded
	}
	n := &Node{o: o, more: moreInstalls{last: map[string]time.Time{}, failed: map[string]string{}}}
	n.ctx, n.cancel = context.WithCancel(context.Background())
	if h, err := n.load(); err == nil {
		if h.EveryAPI != "" {
			n.maskKey(h)
		}
		if h.GHHosts != "" {
			n.maskGHToken(h)
		}
		if len(h.ReadRepos) > 0 {
			n.maskReadTokens(h)
		}
		n.maskOwnerTokens(h)
		if len(h.Files) > 0 {
			n.maskFiles(h)
		}
		n.quotaChanged(h)
	}
	return n
}

func hash(b string) string {
	sum := sha256.Sum256([]byte(b))
	return hex.EncodeToString(sum[:])
}

func (n *Node) stateFile() string          { return filepath.Join(n.o.Dir, "state.json") }
func (n *Node) gitConfig() string          { return filepath.Join(n.o.Dir, "gitconfig") }
func (n *Node) sshFile() string            { return filepath.Join(n.o.Dir, "git-ssh") }
func (n *Node) credentialFile() string     { return filepath.Join(n.o.Dir, "git-credential") }
func (n *Node) readCredentialFile() string { return filepath.Join(n.o.Dir, "git-read") }
func (n *Node) readTokenFile(owner string) string {
	return filepath.Join(n.o.Dir, "read", owner)
}
func (n *Node) ghDir() string {
	if n.o.GHDir != "" {
		return n.o.GHDir
	}
	return filepath.Join(n.o.Home, ".config", "gh")
}
func (n *Node) ghHostsFile() string  { return filepath.Join(n.ghDir(), "hosts.yml") }
func (n *Node) ghConfigFile() string { return filepath.Join(n.ghDir(), "config.yml") }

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
		switch entry {
		case everyAPIEntry:
			now := *h
			now.EveryAPI = sum
			if key, own, err := n.everyAPI(now); err == nil && key != "" && !own {
				h.EveryAPI = sum
			}
		case ghHostsEntry:
			if b, err := os.ReadFile(n.ghHostsFile()); err == nil && hash(string(b)) == sum {
				h.GHHosts = sum
			}
		default:
			if b, err := os.ReadFile(n.path(entry)); err == nil && hash(string(b)) == sum {
				h.wrote(entry, sum)
			}
		}
	}
	h.Writing = nil
}

func (h *held) wrote(entry, sum string) {
	switch entry {
	case everyAPIEntry:
		h.EveryAPI = sum
		return
	case ghHostsEntry:
		h.GHHosts = sum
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

func (n *Node) maskGHToken(h held) {
	if n.o.Mask == nil || h.GHHosts == "" {
		return
	}
	b, err := os.ReadFile(n.ghHostsFile())
	if err != nil || hash(string(b)) != h.GHHosts {
		return
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		if tok, ok := strings.CutPrefix(line, "    oauth_token: "); ok && strings.TrimSpace(tok) != "" {
			n.o.Mask("GITHUB_NODE_TOKEN", strings.TrimSpace(tok))
			return
		}
	}
}

func (n *Node) maskReadTokens(h held) {
	if n.o.Mask == nil {
		return
	}
	for owner := range h.ReadRepos {
		if b, err := os.ReadFile(n.readTokenFile(owner)); err == nil {
			if tok := strings.TrimSpace(string(b)); tok != "" {
				n.o.Mask("GITHUB_READ_TOKEN_"+owner, tok)
			}
		}
	}
}

// readTokenOver reports whether the read-only token of an owner no longer works. It was issued just before it was written.
func (n *Node) readTokenOver(owner string) bool {
	info, err := os.Stat(n.readTokenFile(owner))
	return errors.Is(err, fs.ErrNotExist) || err == nil && time.Since(info.ModTime()) >= readTokenLife
}

// endReadTokens deletes the read-only tokens of the owners that over reports. Git's settings go with them, as their helper takes the place of any other sign-in.
func (n *Node) endReadTokens(ctx context.Context, h *held, over func(owner string) bool) error {
	left := maps.Clone(h.ReadRepos)
	maps.DeleteFunc(left, func(owner string, _ []string) bool { return over(owner) })
	if len(left) == len(h.ReadRepos) {
		return nil
	}
	now := *h
	now.ReadRepos = left
	err := n.syncGitConfig(ctx, now)
	for owner := range h.ReadRepos {
		if _, ok := left[owner]; !ok {
			err = errors.Join(err, os.RemoveAll(n.readTokenFile(owner)))
		}
	}
	if len(left) == 0 {
		err = errors.Join(err, os.RemoveAll(n.readCredentialFile()))
	}
	if err != nil {
		return err
	}
	*h = now
	return n.save(now)
}

// EndReadTokens deletes the tokens beside the sign-in of gh that expired, which their issuer replaces before that while it can reach this computer.
func (n *Node) EndReadTokens(ctx context.Context) error {
	if !n.mu.TryLock() {
		return nil // the round after it is free
	}
	defer n.mu.Unlock()
	h, err := n.load()
	if err != nil {
		return err
	}
	return errors.Join(n.endReadTokens(ctx, &h, n.readTokenOver), n.endOwnerTokens(ctx, &h, n.ownerTokenOver))
}

func (n *Node) git(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"config", "--global"}, args...)...)
	cmd.Dir, cmd.Env = n.o.Home, append(childenv.Environ(), "HOME="+n.o.Home)
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// checkGHSignInEnded reports whether an existing gh hosts.yml has no working github.com sign-in (HTTP 401 or exit 4).
func checkGHSignInEnded(ctx context.Context, ghDir string) bool {
	ctx, cancel := context.WithTimeout(ctx, ghCheckTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "api", "--hostname", "github.com", "rate_limit")
	var env []string
	for _, kv := range childenv.Environ() {
		if strings.HasPrefix(kv, "GH_TOKEN=") || strings.HasPrefix(kv, "GITHUB_TOKEN=") || strings.HasPrefix(kv, "GH_CONFIG_DIR=") {
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = append(env, "GH_CONFIG_DIR="+ghDir)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return false
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 4 {
		return true
	}
	return strings.Contains(string(out), "(HTTP 401)")
}

// ghSignIn inspects gh/hosts.yml and returns whether Kaji's own token is in place, whether the user has their own sign-in, and whether an expired user hosts.yml was moved aside.
// An expired or github.com-less user hosts.yml is backed up to <dir>/gh-ended so it does not leave the node without access.
func (n *Node) ghSignIn(ctx context.Context, h held) (hasKajiGH, ownGH, ended bool) {
	b, err := os.ReadFile(n.ghHostsFile())
	if errors.Is(err, fs.ErrNotExist) || err == nil && len(strings.TrimSpace(string(b))) == 0 {
		return false, false, false
	}
	if err != nil {
		return false, true, false
	}
	if h.GHHosts != "" && hash(string(b)) == h.GHHosts {
		return true, false, false
	}
	if n.o.CheckGH != nil && n.o.CheckGH(ctx, n.ghDir()) {
		if mkErr := os.MkdirAll(n.o.Dir, 0o700); mkErr == nil {
			_ = config.WriteFileAtomic(filepath.Join(n.o.Dir, "gh-ended"), b, 0o600)
		}
		return false, false, true
	}
	return false, true, false
}

func (n *Node) ownSSH(ctx context.Context) bool {
	command, _ := n.git(ctx, "--includes", "--get", "core.sshCommand")
	return command != "" && command != n.sshCommand()
}

func (n *Node) hasGitIdentity(ctx context.Context) bool {
	name, _ := n.git(ctx, "--includes", "--get", "user.name")
	email, _ := n.git(ctx, "--includes", "--get", "user.email")
	return name != "" && email != ""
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

// follow lets the control computer take the place of another issuer. The keys for GitHub go, because it cannot add those of another issuer again; the rest (including gh hosts.yml) stays until replaced.
func (n *Node) follow(ctx context.Context, h held, issuer string) (held, error) {
	if h.Issuer == "" || h.Issuer == issuer || issuer == "" || n.o.Control == nil || n.o.Control() != issuer {
		return h, n.refuse(h, issuer)
	}
	if err := n.dropGitHub(ctx); err != nil {
		return h, err
	}
	h.Issuer, h.Repos, h.PushRepos, h.ReadRepos = issuer, nil, nil, nil
	return h, n.save(h)
}

// Prepare says what this computer has and makes what the issuer needs from it. The private keys never leave it.
func (n *Node) Prepare(ctx context.Context, req protocol.NodePrepareRequest) (protocol.NodePrepareResponse, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	var resp protocol.NodePrepareResponse
	resp.SupportsGitHubToken, resp.EndsReadTokens, resp.SupportsOwnerTokens = true, true, ownerTokensWork()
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
	hasKajiGH, ownGH, ghEnded := n.ghSignIn(ctx, h)
	if !hasKajiGH && !ownGH && !ghEnded && n.o.SignedInToGitHub != nil && n.o.SignedInToGitHub(ctx) {
		ownGH = true
	}
	ownSSH := n.ownSSH(ctx)
	resp.OwnGH = ownGH
	resp.OwnGitHub = ownGH || ownSSH
	resp.HasGitHubToken = hasKajiGH
	resp.HasGitIdentity = n.hasGitIdentity(ctx)
	if err := n.endReadTokens(ctx, &h, func(owner string) bool { return ownGH || n.readTokenOver(owner) }); err != nil {
		return resp, err
	}
	for owner := range h.ReadRepos {
		if b, readErr := os.ReadFile(n.readTokenFile(owner)); readErr == nil && len(strings.TrimSpace(string(b))) > 0 {
			resp.HasReadOwners = append(resp.HasReadOwners, owner)
		}
	}
	slices.Sort(resp.HasReadOwners)
	if err := n.endOwnerTokens(ctx, &h, func(owner string) bool { return ownGH || n.ownerTokenOver(owner) }); err != nil {
		return resp, err
	}
	resp.HasOwnerTokens = slices.Sorted(maps.Keys(h.OwnerRepos))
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
	if req.GitHubApp && req.Agents && !n.o.Has(ghInstall.program) {
		installCtx, cancel := context.WithTimeout(ctx, installTimeout)
		if installErr := n.o.Install(installCtx, ghInstall.program, ghInstall.command); installErr != nil {
			resp.Missing = append(resp.Missing, couldNotInstall(ghInstall.program, installErr))
		}
		cancel()
	}
	if req.Verify && key != "" && n.o.Verify != nil {
		if err := n.o.Verify(ctx); err != nil {
			resp.Missing = append(resp.Missing, noSessions+err.Error())
		} else {
			resp.Ready = true
		}
	}
	dirtyGit := false
	if ownGH && (h.GHHosts != "" || len(h.PushRepos) > 0) {
		h.GHHosts, h.PushRepos, dirtyGit = "", nil, true
	}
	if resp.OwnGitHub && len(h.Repos) > 0 {
		h.Repos, dirtyGit = nil, true
		err = errors.Join(err, os.RemoveAll(filepath.Join(n.o.Dir, "keys")), os.RemoveAll(n.sshFile()))
	}
	if dirtyGit {
		err = errors.Join(err, n.syncGitConfig(ctx, h), n.save(h))
	}
	if resp.OwnGitHub {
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
	return resp, err
}

var (
	repoName  = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
	ownerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)
)

func validRepo(repo string) bool   { return repoName.MatchString(repo) }
func validOwner(owner string) bool { return ownerName.MatchString(owner) }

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
		n.maskFile(f.Path, f.Content)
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
	}
	gitDirty := len(req.Repos) > 0
	if t := req.GitHubToken; t != nil {
		hasKajiGH, ownGH, ghEnded := n.ghSignIn(ctx, h)
		if !hasKajiGH && !ownGH && !ghEnded && n.o.SignedInToGitHub != nil && n.o.SignedInToGitHub(ctx) {
			ownGH = true
		}
		if ownGH {
			return errors.New("the user of this computer signed in to GitHub")
		}
		content, err := ghHostsContent(t.Login, t.Token, len(h.Repos) > 0)
		if err != nil {
			return err
		}
		if n.o.Mask != nil {
			n.o.Mask("GITHUB_NODE_TOKEN", t.Token)
		}
		if err := os.MkdirAll(n.ghDir(), 0o700); err != nil {
			return err
		}
		if _, err := os.Stat(n.ghConfigFile()); errors.Is(err, fs.ErrNotExist) {
			if err := config.WriteFileAtomic(n.ghConfigFile(), []byte("version: \"1\"\n"), 0o600); err != nil {
				return err
			}
		}
		if err := n.write(&h, ghHostsEntry, hash(content), n.ghHostsFile(), []byte(content)); err != nil {
			return err
		}
		var push []string
		for _, repo := range t.PushRepos {
			if !validRepo(repo) {
				return fmt.Errorf("%q is not a GitHub repository", repo)
			}
			if !hasRepo(h.Repos, repo) && !slices.Contains(push, repo) {
				push = append(push, repo)
			}
		}
		h.PushRepos = push
		gitDirty = true
	}
	if err := n.endReadTokens(ctx, &h, func(owner string) bool { return slices.Contains(req.EndReadOwners, owner) }); err != nil {
		return err
	}
	if err := n.endOwnerTokens(ctx, &h, func(owner string) bool { return slices.Contains(req.EndOwners, owner) }); err != nil {
		return err
	}
	if len(req.OwnerTokens) > 0 {
		if err := n.takeOwnerTokens(&h, req.OwnerTokens); err != nil {
			return err
		}
		gitDirty = true
	}
	if len(req.ReadTokens) > 0 {
		if h.ReadRepos == nil {
			h.ReadRepos = map[string][]string{}
		}
		for _, rt := range req.ReadTokens {
			owner := strings.ToLower(rt.Owner)
			if !validOwner(owner) {
				return fmt.Errorf("%q is not a GitHub owner", rt.Owner)
			}
			if !cloud.ValidGitHubToken(rt.Token) {
				return errors.New("GitHub answered with a read token that cannot be used")
			}
			for _, repo := range rt.Repos {
				if !validRepo(repo) {
					return fmt.Errorf("%q is not a GitHub repository", repo)
				}
			}
			if n.o.Mask != nil {
				n.o.Mask("GITHUB_READ_TOKEN_"+owner, rt.Token)
			}
			if err := os.MkdirAll(filepath.Dir(n.readTokenFile(owner)), 0o700); err != nil {
				return err
			}
			if err := config.WriteFileAtomic(n.readTokenFile(owner), []byte(rt.Token), 0o600); err != nil {
				return err
			}
			h.ReadRepos[owner] = slices.Clone(rt.Repos)
		}
		gitDirty = true
	}
	if id := req.GitIdentity; id != nil {
		if id.Name != "" {
			if cur, _ := n.git(ctx, "--includes", "--get", "user.name"); cur == "" {
				if _, err := n.git(ctx, "user.name", id.Name); err != nil {
					return fmt.Errorf("git user.name could not be set: %w", err)
				}
			}
		}
		if id.Email != "" {
			if cur, _ := n.git(ctx, "--includes", "--get", "user.email"); cur == "" {
				if _, err := n.git(ctx, "user.email", id.Email); err != nil {
					return fmt.Errorf("git user.email could not be set: %w", err)
				}
			}
		}
	}
	if gitDirty {
		if err := n.syncGitConfig(ctx, h); err != nil {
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

func ghHostsContent(login, token string, sshProtocol bool) (string, error) {
	if login == "" || !cloud.ValidGitHubToken(token) || strings.ContainsAny(login, "\"\\\r\n") {
		return "", errors.New("GitHub answered with a token that cannot be used")
	}
	proto := "https"
	if sshProtocol {
		proto = "ssh"
	}
	return "github.com:\n" +
		"    git_protocol: " + proto + "\n" +
		"    users:\n" +
		"        \"" + login + "\":\n" +
		"            oauth_token: " + token + "\n" +
		"    user: \"" + login + "\"\n" +
		"    oauth_token: " + token + "\n", nil
}

// syncGitConfig writes Kaji's included gitconfig for deploy keys, GitHub App HTTPS push, and read-only module tokens. All settings live in Kaji's own file, which ~/.gitconfig only includes.
func (n *Node) syncGitConfig(ctx context.Context, h held) error {
	var b strings.Builder
	if len(h.Repos) > 0 {
		fmt.Fprintf(&b, "# Written by Kaji for the deploy keys of this computer.\n[core]\n\tsshCommand = %q\n", n.sshCommand())
		for _, repo := range h.Repos {
			fmt.Fprintf(&b, "[url \"git@github.com:%s\"]\n\tinsteadOf = https://github.com/%s\n", repo, repo)
			// Git compares letter by letter, and people write a name in lower case too.
			if low := strings.ToLower(repo); low != repo {
				fmt.Fprintf(&b, "\tinsteadOf = https://github.com/%s\n", low)
			}
		}
		if err := config.WriteFileAtomic(filepath.Join(n.o.Dir, "known_hosts"), []byte(gitHubKnownHost), 0o600); err != nil {
			return err
		}
		if err := config.WriteFileAtomic(n.sshFile(), fmt.Appendf(nil, gitSSH, shellQuote(filepath.ToSlash(n.o.Dir))), 0o700); err != nil {
			return err
		}
	}
	if h.GHHosts != "" {
		cred := fmt.Sprintf(gitCredentialScript, shellQuote(filepath.ToSlash(n.ghDir())), shellQuote(filepath.ToSlash(n.ghHostsFile())))
		if err := config.WriteFileAtomic(n.credentialFile(), []byte(cred), 0o700); err != nil {
			return err
		}
		// Keep any credential helper the user configured outside Kaji's included file.
		if ownHelper, _ := n.git(ctx, "--get-all", "credential.https://github.com.helper"); ownHelper == "" {
			fmt.Fprintf(&b, "[credential \"https://github.com\"]\n\thelper = %q\n", "!"+shellQuote(filepath.ToSlash(n.credentialFile())))
		}
		seenPush := map[string]bool{}
		for _, repo := range h.PushRepos {
			if hasRepo(h.Repos, repo) {
				continue
			}
			for _, form := range []string{repo, strings.ToLower(repo)} {
				if seenPush[form] {
					continue
				}
				seenPush[form] = true
				fmt.Fprintf(&b, "[url \"https://github.com/%s\"]\n\tinsteadOf = git@github.com:%s\n\tinsteadOf = ssh://git@github.com/%s\n", form, form, form)
			}
		}
	}
	if len(h.OwnerRepos) > 0 {
		if err := config.WriteFileAtomic(n.ownerCredentialFile(), fmt.Appendf(nil, gitReadScript, shellQuote(filepath.ToSlash(filepath.Join(n.o.Dir, "owner")))), 0o700); err != nil {
			return err
		}
		helper := "!" + shellQuote(filepath.ToSlash(n.ownerCredentialFile()))
		for _, owner := range slices.Sorted(maps.Keys(h.OwnerRepos)) {
			for _, repo := range h.OwnerRepos[owner] {
				if hasRepo(h.Repos, repo) {
					continue
				}
				fmt.Fprintf(&b, "[url \"https://github.com/%s\"]\n\tinsteadOf = git@github.com:%s\n\tinsteadOf = ssh://git@github.com/%s\n", repo, repo, repo)
				for _, suffix := range []string{"", ".git"} {
					fmt.Fprintf(&b, "[credential \"https://github.com/%s%s\"]\n\thelper =\n\thelper = %q\n", repo, suffix, helper+" "+owner)
				}
			}
		}
	}
	if len(h.ReadRepos) > 0 {
		readDir := filepath.Join(n.o.Dir, "read")
		script := fmt.Sprintf(gitReadScript, shellQuote(filepath.ToSlash(readDir)))
		if err := config.WriteFileAtomic(n.readCredentialFile(), []byte(script), 0o700); err != nil {
			return err
		}
		helper := "!" + shellQuote(filepath.ToSlash(n.readCredentialFile()))
		for _, owner := range slices.Sorted(maps.Keys(h.ReadRepos)) {
			for _, repo := range h.ReadRepos[owner] {
				if hasRepo(h.Repos, repo) || hasRepo(h.PushRepos, repo) || hasRepo(h.OwnerRepos[owner], repo) {
					continue
				}
				for _, suffix := range []string{"", ".git"} {
					fmt.Fprintf(&b, "[credential \"https://github.com/%s%s\"]\n\thelper =\n\thelper = %q\n", repo, suffix, helper+" "+owner)
				}
			}
		}
	}
	if b.Len() == 0 {
		return n.removeGitInclude(ctx)
	}
	if err := config.WriteFileAtomic(n.gitConfig(), []byte(b.String()), 0o600); err != nil {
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

func (n *Node) removeGitInclude(ctx context.Context) error {
	included, _ := n.git(ctx, "--get-all", "include.path")
	var err error
	if slices.Contains(strings.Split(included, "\n"), filepath.ToSlash(n.gitConfig())) {
		_, err = n.git(ctx, "--unset-all", "include.path", "^"+regexp.QuoteMeta(filepath.ToSlash(n.gitConfig()))+"$")
	}
	return errors.Join(err, os.RemoveAll(n.gitConfig()))
}

func (n *Node) dropGitHub(ctx context.Context) error {
	err := errors.Join(n.removeGitInclude(ctx), n.removeGHWrapper())
	for _, path := range []string{filepath.Join(n.o.Dir, "keys"), filepath.Join(n.o.Dir, "read"), filepath.Join(n.o.Dir, "owner"), n.ownerCredentialFile(), n.sshFile(), n.credentialFile(), n.readCredentialFile()} {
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
	if h.GHHosts != "" {
		if b, e := os.ReadFile(n.ghHostsFile()); e == nil && hash(string(b)) == h.GHHosts {
			err = errors.Join(err, os.Remove(n.ghHostsFile()))
		}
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
	n.quotaChanged(held{})
	if n.o.Changed != nil {
		n.o.Changed()
	}
	return err
}

func (n *Node) maskFiles(h held) {
	if n.o.Mask == nil {
		return
	}
	for path, wantHash := range h.Files {
		if b, err := os.ReadFile(n.path(path)); err == nil && hash(string(b)) == wantHash {
			n.maskFile(path, string(b))
		}
	}
}

func (n *Node) maskFile(relPath, content string) {
	if n.o.Mask == nil {
		return
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return
	}
	n.o.Mask("NODE_TOOL_FILE_"+hash(relPath)[:8], trimmed)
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

func installProgram(ctx context.Context, program, command string, has func(string) bool) error {
	if has(program) {
		return nil
	}
	cmd := exec.CommandContext(ctx, "bash", "-o", "pipefail", "-c", command)
	cmd.Env = childenv.Environ()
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
	if !has(program) {
		return errors.New("its installer put no version that Kaji can run on the daemon's PATH")
	}
	return nil
}
