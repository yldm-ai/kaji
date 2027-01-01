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
		if !hasRepo(rec.DeployRepos, strings.ToLower(repo)) && !slices.ContainsFunc(out[owner], same) {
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
	err := m.recordReads(n, fresh)
	if err == nil {
		script := tokenFiles(fresh)
		if setUp {
			script = readScript(byOwner) + script
		}
		_, err = m.o.Run(ctx, target, script)
	}
	if err != nil {
		text := err.Error()
		for _, t := range fresh {
			// Nobody has it, or it cannot be told.
			revokeCtx, cancelRevoke := context.WithTimeout(context.WithoutCancel(ctx), revokeTimeout)
			_ = m.o.GitHubTokens.RevokeToken(revokeCtx, t.Value)
			cancelRevoke()
			text = strings.ReplaceAll(text, t.Value, "[token]")
		}
		return errors.Join(append(problems, errors.New(text))...)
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

// recordReads notes the credentials before the node gets them, as renewGitHub does.
func (m *Manager) recordReads(n *node, fresh map[string]GitHubToken) error {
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

// gitReadCredential answers Git with the token of the owner that it is called with. Git asks it each time, so a build that is under way gets the next token too.
const gitReadCredential = `#!/bin/sh
[ "$2" = get ] || exit 0
token=$(cat "$HOME/.config/kaji-node/read/$1") && [ -n "$token" ] && printf 'username=x-access-token\npassword=%s\n' "$token"
`

// readScript has Git, and with it the go command, read the repositories of each owner over https with the token of that owner. What an earlier run set up goes first. An empty helper drops the ones for all of github.com, whose token does not open these repositories.
func readScript(byOwner map[string][]string) string {
	var b strings.Builder
	b.WriteString(`set -e
dir=$HOME/.config/kaji-node
mkdir -p "$dir/read"
mv "$f" "$dir/git-read"
chmod 700 "$dir/git-read"
touch "$dir/read-repos"
while read -r address; do git config --global --remove-section "credential.$address" 2>/dev/null || :; done <"$dir/read-repos"
: >"$dir/read-repos"
`)
	for _, owner := range slices.Sorted(maps.Keys(byOwner)) {
		for _, repo := range byOwner[owner] {
			for _, end := range []string{"", ".git"} {
				address := "https://github.com/" + repo + end
				b.WriteString("echo '" + address + `' >>"$dir/read-repos"
git config --global --add credential.'` + address + `'.helper ''
git config --global --add credential.'` + address + `'.helper "!'$dir/git-read' ` + owner + "\"\n")
			}
		}
	}
	return fileScript(gitReadCredential, "{\n"+b.String()+"}")
}

// tokenFiles puts the token of each owner where git-read looks for it, whole at once, because a build may ask at any time.
func tokenFiles(tokens map[string]GitHubToken) string {
	var b strings.Builder
	for _, owner := range slices.Sorted(maps.Keys(tokens)) {
		b.WriteString(`(umask 077 && mkdir -p "$HOME/.config/kaji-node/read" && cd "$HOME/.config/kaji-node/read" && printf %s ` + tokens[owner].Value + " >'." + owner + ".new' && mv '." + owner + ".new' '" + owner + "') || exit 1\n")
	}
	return b.String()
}
