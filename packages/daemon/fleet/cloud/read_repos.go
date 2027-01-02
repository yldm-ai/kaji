//go:build !js

package cloud

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

func (g GitHubApp) ReadToken(ctx context.Context, app protocol.CloudGitHubApp, repos []string) (GitHubToken, error) {
	client, err := g.appClient(app)
	if err != nil {
		return GitHubToken{}, err
	}
	access := GitHubAccess{Repos: repos}
	for _, full := range repos {
		owner, name, _ := strings.Cut(full, "/")
		found, resp, err := client.Apps.GetRepositoryInstallation(ctx, owner, name)
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			return GitHubToken{}, appRefusal(fmt.Sprintf("the GitHub App %d is not installed on %s", app.ID, full))
		}
		if err != nil {
			return GitHubToken{}, err
		}
		if found.GetPermissions().GetContents() == "" {
			return GitHubToken{}, appRefusal("the GitHub App needs the permission Contents: read")
		}
		access.Installation = found.GetID()
		if id := redirectedTo(resp); id != 0 {
			if access.Renamed == nil {
				access.Renamed = map[string]int64{}
			}
			access.Renamed[full] = id
		}
	}
	names, err := g.tokenNames(ctx, client, access)
	if err != nil {
		return GitHubToken{}, err
	}
	token, _, err := client.Apps.CreateInstallationToken(ctx, access.Installation, github.CreateInstallationTokenRequest{
		Repositories: names, Permissions: &github.InstallationPermissions{Contents: new("read")},
	})
	if err != nil {
		return GitHubToken{}, err
	}
	return GitHubToken{GitHubAccess: GitHubAccess{Installation: access.Installation, Repos: repos}, Value: token.GetToken(), ExpiresAt: token.GetExpiresAt().Time}, nil
}

// readRepos returns the repositories of cloud_pool.read_repos by their owner in lower case. Those that the node opens for work are left out: it reads them with what lets it push there.
func readRepos(pool protocol.CloudPool, rec store.CloudNodeRecord) map[string][]string {
	if pool.GitHub == protocol.CloudGitHubOff || pool.GitHubApp.ID == 0 {
		return nil
	}
	out := map[string][]string{}
	for _, repo := range pool.ReadRepos {
		owner, _, _ := strings.Cut(strings.ToLower(repo), "/")
		same := func(have string) bool { return strings.EqualFold(have, repo) }
		if !slices.Contains(openedRepos(rec), strings.ToLower(repo)) && !slices.ContainsFunc(out[owner], same) {
			out[owner] = append(out[owner], repo)
		}
	}
	return out
}

// unread lists the repositories that no token opens any more at now.
func (n *node) unread(now time.Time) []string {
	var out []string
	for _, repo := range strings.Fields(n.readFor) {
		owner, _, _ := strings.Cut(strings.ToLower(repo), "/")
		if t := n.reads[owner]; !now.Before(t.ExpiresAt) || !slices.Contains(t.Repos, repo) {
			out = append(out, repo)
		}
	}
	return out
}

// renewReads gives a node the tokens for cloud_pool.read_repos before the last ones end, and when the list changed. An owner whose token cannot be had does not keep the others from theirs. The caller holds n.prepare.
func (m *Manager) renewReads(ctx context.Context, n *node, target sshtunnel.Target) error {
	if m.o.GitHubTokens == nil {
		return nil
	}
	pool, rec := m.o.Pool(), m.record(n)
	byOwner := readRepos(pool, rec)
	var owners, all []string
	for owner, repos := range byOwner {
		owners, all = append(owners, owner), append(all, repos...)
	}
	slices.Sort(owners)
	slices.Sort(all)
	n.readFor = strings.Join(all, " ")
	setUp := n.readFor != n.readSet
	var problems []error
	fresh := map[string]GitHubToken{}
	for _, owner := range owners {
		have, repos := n.reads[owner], byOwner[owner]
		if slices.Equal(have.Repos, repos) && time.Until(have.ExpiresAt) > tokenRenew {
			continue
		}
		token, err := m.o.GitHubTokens.ReadToken(ctx, pool.GitHubApp, repos)
		if err == nil && !isGitHubName(token.Value) {
			err = errors.New("GitHub answered with a token that cannot be used")
		}
		if err != nil {
			problems = append(problems, err)
			continue
		}
		fresh[owner] = token
	}
	if !setUp && len(fresh) == 0 {
		return errors.Join(problems...)
	}
	script := tokenFiles("read", fresh)
	if setUp {
		// It takes the section of a repository that was opened since out of Git's settings, where the token to push may stand by now.
		n.pushSet = ""
		script = helperScript("read", byOwner) + script
	}
	if err := m.deliver(ctx, n, target, fresh, script); err != nil {
		return errors.Join(append(problems, err)...)
	}
	n.readSet = n.readFor
	reads := map[string]GitHubToken{}
	for _, owner := range owners {
		if t, ok := fresh[owner]; ok {
			reads[owner] = t
		} else if t, ok := n.reads[owner]; ok {
			reads[owner] = t
		}
	}
	n.reads = reads
	return errors.Join(problems...)
}

// deliver records tokens by their owner and runs the script that hands them to the node. Those that it may not have got end at once.
func (m *Manager) deliver(ctx context.Context, n *node, target sshtunnel.Target, tokens map[string]GitHubToken, script string) error {
	err := m.recordTokens(n, tokens)
	if err == nil {
		_, err = m.o.Run(ctx, target, script)
	}
	if err == nil {
		return nil
	}
	text := err.Error()
	for _, t := range tokens {
		// Nobody has it, or it cannot be told.
		revokeCtx, cancelRevoke := context.WithTimeout(context.WithoutCancel(ctx), revokeTimeout)
		_ = m.o.GitHubTokens.RevokeToken(revokeCtx, t.Value)
		cancelRevoke()
		text = strings.ReplaceAll(text, t.Value, "[token]")
	}
	return errors.New(text)
}

// recordTokens notes the credentials before the node gets them, as renewGitHub does.
func (m *Manager) recordTokens(n *node, fresh map[string]GitHubToken) error {
	rec := m.record(n)
	before := rec.TokenRepos
	for _, t := range fresh {
		for _, repo := range t.Repos {
			repo = strings.ToLower(repo)
			if hasRepo(rec.TokenRepos, repo) {
				continue
			}
			c := protocol.NodeCredential{Kind: protocol.NodeCredentialGitHubToken, Scope: repo}
			if err := m.issued(rec, c); err != nil {
				return err
			}
			m.credential(true, rec.Node, c)
			rec.TokenRepos = strings.TrimSpace(rec.TokenRepos + " " + repo)
		}
	}
	if rec.TokenRepos == before {
		return nil
	}
	return m.change(n, func(r *store.CloudNodeRecord) { r.TokenRepos = rec.TokenRepos })
}

// gitOwnerCredential answers Git with the token that it is called with, such as read/acme. Git asks it each time, so a build that is under way gets the next token too.
const gitOwnerCredential = `#!/bin/sh
[ "$2" = get ] || exit 0
token=$(cat "$HOME/.config/kaji-node/$1") && [ -n "$token" ] && printf 'username=x-access-token\npassword=%s\n' "$token"
`

// helperScript has Git, and with it the go command, open the repositories of each owner over https with the token of that owner. kind is read or push. What an earlier run set up goes first. An empty helper drops the ones for all of github.com, whose token does not open these repositories.
func helperScript(kind string, byOwner map[string][]string) string {
	var b strings.Builder
	b.WriteString(`set -e
dir=$HOME/.config/kaji-node
list=$dir/` + kind + `-repos
mkdir -p "$dir"
mv "$f" "$dir/git-token"
chmod 700 "$dir/git-token"
touch "$list"
while read -r address; do git config --global --remove-section "credential.$address" 2>/dev/null || :; done <"$list"
: >"$list"
`)
	for _, owner := range slices.Sorted(maps.Keys(byOwner)) {
		for _, repo := range byOwner[owner] {
			for _, end := range []string{"", ".git"} {
				address := "https://github.com/" + repo + end
				b.WriteString("echo '" + address + `' >>"$list"
git config --global --add credential.'` + address + `'.helper ''
git config --global --add credential.'` + address + `'.helper "!'$dir/git-token' ` + kind + "/" + owner + "\"\n")
			}
		}
	}
	return fileScript(gitOwnerCredential, "{\n"+b.String()+"}")
}

// tokenFiles puts the token of each owner where git-token looks for it, whole at once, because a build may ask at any time.
func tokenFiles(kind string, tokens map[string]GitHubToken) string {
	var b strings.Builder
	for _, owner := range slices.Sorted(maps.Keys(tokens)) {
		b.WriteString(`(umask 077 && mkdir -p "$HOME/.config/kaji-node/` + kind + `" && cd "$HOME/.config/kaji-node/` + kind + `" && printf %s ` + tokens[owner].Value + " >'." + owner + ".new' && mv '." + owner + ".new' '" + owner + "') || exit 1\n")
	}
	return b.String()
}
