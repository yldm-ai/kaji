//go:build !js

package nodecreds

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A token of a GitHub App works for one owner. The sign-in of gh holds that of the first owner a host works for, and stays with it. Each further owner has a token of its own beside it, which Git and gh take for the repositories of that owner.
// Note: see .agents/notes/implemented/bug-fix/2027-01-02-a-host-keeps-write-access-to-every-owner.md.

// keepStronger is how long a token has to last yet to stay in place of one that may do less.
const keepStronger = 2 * ghRetryInterval

func repoOwner(repo string) string {
	owner, _, ok := strings.Cut(strings.ToLower(repo), "/")
	if !ok {
		return ""
	}
	return owner
}

// grants lists what permissions let a token change, by the name GitHub has for it.
func grants(p *github.InstallationPermissions) []string {
	if p == nil {
		return nil
	}
	var out []string
	for name, level := range map[string]string{
		"contents": p.GetContents(), "pull_requests": p.GetPullRequests(), "workflows": p.GetWorkflows(), "issues": p.GetIssues(),
		"checks": p.GetChecks(), "actions": p.GetActions(), "statuses": p.GetStatuses(),
	} {
		if level == "write" {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// reduced lists the repositories, of those that are still wanted, in which a token with next could change less than one with have.
func reduced(have, next cloud.GitHubAccess, wanted []string) []string {
	can := grants(next.Permissions)
	var out []string
	for _, repo := range have.Repos {
		less := slices.ContainsFunc(grants(have.Permissions), func(name string) bool { return !hasRepo(next.Repos, repo) || !slices.Contains(can, name) })
		if less && hasRepo(wanted, repo) {
			out = append(out, repo)
		}
	}
	return out
}

// rememberOwners has a node keep the repositories whose tokens have not ended since this daemon forgot them with its last restart. The record does not tell a read-only token from another, but the node knows its further owners.
func (n *nodeState) rememberOwners(list []protocol.NodeCredential, readRepos, further []string) {
	if n.remembered {
		return
	}
	n.remembered = true
	for _, c := range list {
		if c.Kind == protocol.NodeCredentialGitHubToken && validRepo(c.Scope) && (!hasRepo(readRepos, c.Scope) || slices.Contains(further, repoOwner(c.Scope))) && time.Now().Before(c.ExpiresAt) {
			n.extraRepos = addRepo(n.extraRepos, c.Scope)
		}
	}
}

// keepOwner puts the repositories of the owner that gh is signed in for first, as the first one decides the token. After a restart of this daemon it is one that the node has no further token for.
func (n *nodeState) keepOwner(repos, further []string) []string {
	signedIn := func(owner string) bool { return !slices.Contains(further, owner) }
	if len(n.gitHub.Repos) > 0 {
		signedIn = func(owner string) bool { return owner == repoOwner(n.gitHub.Repos[0]) }
	}
	var first, rest []string
	for _, repo := range repos {
		if signedIn(repoOwner(repo)) {
			first = append(first, repo)
		} else {
			rest = append(rest, repo)
		}
	}
	return append(first, rest...)
}

// ownerRepos returns the repositories that work on the node named, by owner, apart from those of the owner that gh is signed in for.
func (n *nodeState) ownerRepos(signedIn cloud.GitHubToken) map[string][]string {
	out := map[string][]string{}
	for _, repo := range n.extraRepos {
		owner := repoOwner(repo)
		if owner == "" || slices.ContainsFunc(signedIn.Repos, func(r string) bool { return repoOwner(r) == owner }) {
			continue
		}
		out[owner] = addRepo(out[owner], strings.ToLower(repo))
	}
	return out
}

// opens reports whether the node has a token for repo that needs no renewal yet.
func (n *nodeState) opens(repo string) bool {
	has := func(t cloud.GitHubToken) bool {
		return t.Value != "" && hasRepo(t.Repos, repo) && time.Until(t.ExpiresAt) > ghTokenRenew
	}
	return has(n.gitHub) || has(n.owners[repoOwner(repo)])
}

// ownerToken returns the next token of one more owner. Its value is "" when the node keeps what it has.
func (m *Manager) ownerToken(ctx context.Context, n *nodeState, app protocol.CloudGitHubApp, owner string, repos []string, has bool) (cloud.GitHubToken, error) {
	var none cloud.GitHubToken
	have := n.owners[owner]
	lasts := has && have.Value != "" && time.Until(have.ExpiresAt) > ghTokenRenew
	wanted := strings.Join(repos, " ")
	if lasts && n.ownersFor[owner] == wanted && time.Since(n.ownersChecked[owner]) < ghAccessCheck {
		return none, nil
	}
	ctx, cancel := context.WithTimeout(ctx, issueTimeout)
	defer cancel()
	access, err := m.o.GitHubTokens.FindAccess(ctx, app, repos)
	if cloud.IsAppRefusal(err) {
		// The app is not installed there, or no more, and GitHub ended the token with it.
		delete(n.owners, owner)
		if have.Value == "" {
			n.extraRepos = slices.DeleteFunc(n.extraRepos, func(r string) bool { return repoOwner(r) == owner })
			m.o.Logger.Info("a node gets no GitHub App token for an owner", "owner", owner, "error", err)
			return none, nil
		}
	}
	if err != nil {
		return none, err
	}
	if n.ownersChecked == nil {
		n.ownersChecked, n.ownersFor = map[string]time.Time{}, map[string]string{}
	}
	n.ownersChecked[owner], n.ownersFor[owner] = time.Now(), wanted
	if lasts && sameGitHubAccess(access, have.GitHubAccess) {
		return none, nil
	}
	if weaker := reduced(have.GitHubAccess, access, repos); has && len(weaker) > 0 && time.Until(have.ExpiresAt) > keepStronger {
		m.o.Logger.Warn("a node keeps its GitHub App token, as the next one could write less", "repos", weaker, "until", have.ExpiresAt)
		return none, nil
	}
	token, err := m.o.GitHubTokens.IssueToken(ctx, app, access)
	if err != nil {
		return none, err
	}
	if !cloud.ValidGitHubToken(token.Value) {
		_ = m.o.GitHubTokens.RevokeToken(ctx, token.Value)
		return none, errors.New("GitHub answered with a token that cannot be used")
	}
	return token, nil
}

// watchAccess returns in which repositories the node could change something and no longer can, although it still works there. It reports each once, and again after it came back.
func (m *Manager) watchAccess(n *nodeState, c protocol.NodeCredential, wanted []string) []string {
	can := map[string][]string{}
	for _, t := range append(slices.Collect(maps.Values(n.owners)), n.gitHub) {
		if t.Value == "" || !time.Now().Before(t.ExpiresAt) {
			continue
		}
		for _, repo := range t.Repos {
			can[strings.ToLower(repo)] = grants(t.Permissions)
		}
	}
	if n.could == nil {
		n.could, n.told = map[string][]string{}, map[string]string{}
	}
	var out []string
	for _, repo := range slices.Sorted(maps.Keys(n.could)) {
		lost := slices.DeleteFunc(slices.Clone(n.could[repo]), func(name string) bool { return slices.Contains(can[repo], name) })
		if !hasRepo(wanted, repo) {
			delete(n.could, repo)
			lost = nil
		}
		what := strings.Join(lost, ", ")
		if what == "" {
			delete(n.told, repo)
			continue
		}
		out = append(out, "GitHub: it can no longer write to "+repo+" ("+what+")")
		if n.told[repo] == what {
			continue
		}
		n.told[repo] = what
		m.o.Logger.Warn("a node lost write access to a repository", "host", c.NodeName, "repo", repo, "permissions", lost, "gh_has", n.gitHub.Repos)
		if m.o.OnReduced != nil {
			c.Kind, c.Scope = protocol.NodeCredentialGitHubToken, repo
			m.o.OnReduced(c, lost)
		}
	}
	for repo, names := range can {
		for _, name := range names {
			if hasRepo(wanted, repo) && !slices.Contains(n.could[repo], name) {
				n.could[repo] = append(n.could[repo], name)
			}
		}
	}
	return out
}

// ownerTokensWork reports whether this computer can choose between tokens: the gh that does is a script for a POSIX shell.
func ownerTokensWork() bool { return runtime.GOOS != "windows" }

func (n *Node) ownerTokenFile(owner string) string { return filepath.Join(n.o.Dir, "owner", owner) }
func (n *Node) ownerCredentialFile() string        { return filepath.Join(n.o.Dir, "git-owner") }

// GHBinDir is the folder below the folder of a Node with the gh that chooses the token by repository. The daemon has it first on its PATH.
func GHBinDir(dir string) string { return filepath.Join(dir, "bin") }

func (n *Node) ghWrapper() string { return filepath.Join(GHBinDir(n.o.Dir), "gh") }

// userGH is where Kaji installs gh, and realGH where that one is while the wrapper has its place. Shell profiles often put the folder before everything else, so the PATH of the daemon is not enough.
func (n *Node) userGH() string { return filepath.Join(n.o.Home, ".local", "bin", "gh") }
func (n *Node) realGH() string { return filepath.Join(n.o.Home, ".local", "bin", ".gh-kaji") }

// ghWrapperScript runs gh with the token of the owner that the command is about: the repository it names, or else that of the current folder. Without a token for that owner, and for whoever set one in the environment, gh uses its own sign-in.
const ghWrapperScript = `#!/bin/sh
# Written by Kaji: gh with the token of the owner that the command is about.
dir=%s
home_gh=%s
gh_dir=%s
real=
IFS=:
for p in $PATH; do
  if [ "$p/gh" -ef "$dir/bin/gh" ]; then
    # The program that stepped aside for this script keeps its place in the order.
    [ "$p/.gh-kaji" -ef "$home_gh" ] && real=$home_gh && break
  elif [ -x "$p/gh" ] && [ ! -d "$p/gh" ]; then
    real=$p/gh
    break
  fi
done
unset IFS
[ -n "$real" ] || real=$home_gh
[ -x "$real" ] || { echo "gh: command not found" >&2; exit 127; }
if [ -n "$GH_TOKEN$GITHUB_TOKEN" ] || [ "$1" = auth ] || [ "${GH_CONFIG_DIR:-$gh_dir}" != "$gh_dir" ]; then
  exec "$real" "$@"
fi
repo= about= prev=
for a; do
  case "$prev" in
  -R | --repo) repo=$a ;;
  -b | --body | -t | --title | -m | --message | -n | --notes | -q | --jq | --subject | -F | --body-file) ;;
  *)
    case "$a" in
    --repo=*) repo=${a#--repo=} ;;
    -R?*) repo=${a#-R} ;;
    repos/*/*) about=${about:-${a#repos/}} ;;
    /repos/*/*) about=${about:-${a#/repos/}} ;;
    https://api.github.com/repos/*) about=${about:-${a#https://api.github.com/repos/}} ;;
    https://github.com/*/* | git@github.com:*/*) about=${about:-$a} ;;
    esac
    ;;
  esac
  case "$prev $a" in "-f owner="* | "-F owner="* | "--field owner="* | "--raw-field owner="*) about=${about:-${a#owner=}/} ;; esac
  prev=$a
done
if [ "$1" = repo ]; then
  case "$3" in -* | /* | .*) ;; */*) about=${about:-$3} ;; esac
fi
repo=${repo:-${about:-$GH_REPO}}
for remote in upstream github origin; do
  [ -n "$repo" ] || repo=$(git config --get "remote.$remote.url" 2>/dev/null)
done
case "$repo" in *://*) repo=${repo#*://} ;; esac
case "$repo" in *@github.com[:/]*) repo=${repo#*@} ;; esac
case "$repo" in github.com[:/]*) repo=${repo#github.com?} ;; esac
owner=$(printf %%s "${repo%%%%/*}" | tr A-Z a-z)
case "$owner" in
'' | *[!a-z0-9-]*) ;;
*)
  token=$(cat "$dir/owner/$owner" 2>/dev/null)
  if [ -n "$token" ]; then
    GH_TOKEN=$token
    export GH_TOKEN
  fi
  ;;
esac
exec "$real" "$@"
`

// putGHWrapper puts the wrapper in place. The gh that Kaji installs for the user steps aside for it, and is back once removeGHWrapper ran. A link is from a package manager and stays.
func (n *Node) putGHWrapper() error {
	script := fmt.Sprintf(ghWrapperScript, shellQuote(n.o.Dir), shellQuote(n.realGH()), shellQuote(n.ghDir()))
	if err := os.MkdirAll(GHBinDir(n.o.Dir), 0o700); err != nil {
		return err
	}
	if old, err := os.ReadFile(n.ghWrapper()); err != nil || string(old) != script {
		if err := config.WriteFileAtomic(n.ghWrapper(), []byte(script), 0o700); err != nil {
			return err
		}
	}
	info, err := os.Lstat(n.userGH())
	if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
		return nil
	}
	if err != nil {
		return err
	}
	// First a second name for the program, then the link over its old one, so that there is a gh at every moment.
	if err := os.Remove(n.realGH()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Link(n.userGH(), n.realGH()); err != nil {
		return err
	}
	link := n.userGH() + ".kaji-new"
	_ = os.Remove(link)
	if err := os.Symlink(n.ghWrapper(), link); err != nil {
		return err
	}
	return os.Rename(link, n.userGH())
}

func (n *Node) removeGHWrapper() error {
	if to, err := os.Readlink(n.userGH()); err == nil && to == n.ghWrapper() {
		if err := os.Rename(n.realGH(), n.userGH()); err != nil {
			return err
		}
	}
	return os.RemoveAll(n.ghWrapper())
}

// ownerTokenOver reports whether the token of an owner no longer works. It was issued just before it was written.
func (n *Node) ownerTokenOver(owner string) bool {
	info, err := os.Stat(n.ownerTokenFile(owner))
	return errors.Is(err, fs.ErrNotExist) || err == nil && time.Since(info.ModTime()) >= readTokenLife
}

// endOwnerTokens deletes the tokens of the owners that over reports, after which Git and gh use the sign-in of gh again.
func (n *Node) endOwnerTokens(ctx context.Context, h *held, over func(owner string) bool) error {
	left := maps.Clone(h.OwnerRepos)
	maps.DeleteFunc(left, func(owner string, _ []string) bool { return over(owner) })
	if len(left) == len(h.OwnerRepos) {
		return nil
	}
	now := *h
	now.OwnerRepos = left
	err := n.syncGitConfig(ctx, now)
	for owner := range h.OwnerRepos {
		if _, ok := left[owner]; !ok {
			err = errors.Join(err, os.RemoveAll(n.ownerTokenFile(owner)))
		}
	}
	if err != nil {
		return err
	}
	*h = now
	return n.save(now)
}

// takeOwnerTokens writes the tokens of further owners. Git hears about them from syncGitConfig.
func (n *Node) takeOwnerTokens(h *held, tokens []protocol.NodeGitHubReadToken) error {
	for _, t := range tokens {
		owner := strings.ToLower(t.Owner)
		if !validOwner(owner) {
			return fmt.Errorf("%q is not a GitHub owner", t.Owner)
		}
		if !cloud.ValidGitHubToken(t.Token) {
			return errors.New("GitHub answered with a token that cannot be used")
		}
		for _, repo := range t.Repos {
			if !validRepo(repo) || repoOwner(repo) != owner {
				return fmt.Errorf("%q is not a GitHub repository of %s", repo, owner)
			}
		}
		if n.o.Mask != nil {
			n.o.Mask("GITHUB_OWNER_TOKEN_"+owner, t.Token)
		}
		if err := os.MkdirAll(filepath.Dir(n.ownerTokenFile(owner)), 0o700); err != nil {
			return err
		}
		if err := config.WriteFileAtomic(n.ownerTokenFile(owner), []byte(t.Token), 0o600); err != nil {
			return err
		}
		if h.OwnerRepos == nil {
			h.OwnerRepos = map[string][]string{}
		}
		h.OwnerRepos[owner] = slices.Clone(t.Repos)
	}
	return n.putGHWrapper()
}

func (n *Node) maskOwnerTokens(h held) {
	if n.o.Mask == nil {
		return
	}
	for owner := range h.OwnerRepos {
		if b, err := os.ReadFile(n.ownerTokenFile(owner)); err == nil && len(b) > 0 {
			n.o.Mask("GITHUB_OWNER_TOKEN_"+owner, strings.TrimSpace(string(b)))
		}
	}
}
