//go:build !js

package cloud

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ownersAgain is how long the accounts that have the GitHub App are remembered.
const ownersAgain = 5 * time.Minute

// refusedAgain is how long a repository that a node may not have is not looked at again.
const refusedAgain = 5 * time.Minute

// repoMention finds owner/repo in a text, alone or in an address of GitHub. What stands before it keeps out paths, packages such as @owner/name, and the addresses of other sites.
var repoMention = regexp.MustCompile(`(?i)(?:^|[^\w./@~-])(?:(?:https?://(?:[^\s/@]+@)?)?(?:www\.)?github\.com/|(?:ssh://)?git@github\.com[:/])?([a-z0-9][a-z0-9-]*)/([\w.-]+)`)

// hasKnownOwnerBeforeSlash reports whether text contains any known owner immediately followed by '/'.
func hasKnownOwnerBeforeSlash(text string, owners []string) bool {
	for pos := 0; pos < len(text); {
		off := strings.IndexByte(text[pos:], '/')
		if off < 0 {
			return false
		}
		slash := pos + off
		for _, o := range owners {
			if n := len(o); n > 0 && slash >= n && strings.EqualFold(text[slash-n:slash], o) {
				return true
			}
		}
		pos = slash + 1
	}
	return false
}

// NamedRepos lists the GitHub repositories that a text names, as owner/repo, when one of owners has them. Most of what has a slash in it is no repository, so an owner has to be known.
func NamedRepos(text string, owners []string) (out []string) {
	if len(owners) == 0 || !hasKnownOwnerBeforeSlash(text, owners) {
		return nil
	}
	for _, m := range repoMention.FindAllStringSubmatch(text, -1) {
		if !slices.ContainsFunc(owners, func(o string) bool { return strings.EqualFold(o, m[1]) }) {
			continue
		}
		if repo := gitHubRepo(m[1] + "/" + strings.TrimSuffix(strings.TrimRight(m[2], "."), ".git")); repo != "" && !slices.Contains(out, repo) {
			out = append(out, repo)
		}
	}
	return out
}

// AppOwners lists the accounts that the user's GitHub App is installed on. Installing it there says that nodes may work for them.
func (m *Manager) AppOwners(ctx context.Context) []string {
	pool := m.o.Pool()
	if pool.GitHub == protocol.CloudGitHubOff || pool.GitHubApp.ID == 0 || m.o.GitHubTokens == nil {
		return nil
	}
	m.ownersMu.Lock()
	defer m.ownersMu.Unlock()
	if m.ownersOf == pool.GitHubApp && time.Since(m.ownersAt) < ownersAgain {
		return m.owners
	}
	ctx, cancel := context.WithTimeout(ctx, accessTimeout)
	defer cancel()
	owners, err := m.o.GitHubTokens.Owners(ctx, pool.GitHubApp)
	if err != nil {
		m.o.Logger.Warn("the installations of the GitHub App could not be listed", "error", err)
		if m.ownersOf == pool.GitHubApp {
			return m.owners // those of the last answer
		}
		return nil
	}
	m.owners, m.ownersOf, m.ownersAt = owners, pool.GitHubApp, time.Now()
	return owners
}

// OpenRepos gives a ready node access to repositories that work for it names, as owner/repo. It says nothing about those that the GitHub App, or without one the account of this computer, has no say in: a text may name anything. The node's token is for the owner of the first one that it opens.
func (m *Manager) OpenRepos(ctx context.Context, host string, repos []string) error {
	n := m.byHost(host)
	if n == nil {
		return nil
	}
	n.prepare.Lock()
	defer n.prepare.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(n.step, cancel)()
	for _, repo := range repos {
		if !m.lacksRepo(n, repo) || time.Now().Before(n.refused[repo]) {
			continue
		}
		ok, err := m.mayOpen(ctx, repo)
		if err != nil {
			return err
		}
		if !ok {
			if n.refused == nil {
				n.refused = map[string]time.Time{}
			}
			n.refused[repo] = time.Now().Add(refusedAgain)
			m.o.Logger.Info("a cloud node gets no access to a repository that neither the GitHub App nor this computer's GitHub account opens", "node", m.record(n).Node.ID, "repo", repo)
			continue
		}
		rec := m.record(n)
		target, err := nodeTarget(m.dir(rec.Node.ID), rec.Node.Address)
		if err != nil {
			return err
		}
		if err := m.giveRepo(ctx, n, target, repo); err != nil {
			return err
		}
	}
	for _, repo := range repos {
		if slices.Contains(openedRepos(m.record(n)), repo) {
			return m.tokenFor(ctx, n, repo)
		}
	}
	return nil
}

// mayOpen reports whether nodes may have access to repo: the user installed the GitHub App there, or without an app administers it.
func (m *Manager) mayOpen(ctx context.Context, repo string) (bool, error) {
	pool := m.o.Pool()
	if !m.usesApp(pool) {
		return m.o.DeployKeys.Administers(ctx, repo)
	}
	_, err := m.o.GitHubTokens.FindAccess(ctx, pool.GitHubApp, []string{repo})
	if IsAppRefusal(err) {
		return false, nil
	}
	return err == nil, err
}
