//go:build !js

package cloud

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"
)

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

// OpenRepos gives a ready node access to repositories that work for it names, as owner/repo. The token of the node is then for the owner of the first one that it can open. It says nothing about those that the account of this computer does not administer: a text may name anything.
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
	first := ""
	for _, repo := range repos {
		if first == "" && hasRepo(m.record(n).DeployRepos, repo) {
			first = repo
		}
		if !m.lacksRepo(n, repo) || time.Now().Before(n.refused[repo]) {
			continue
		}
		ok, err := m.o.DeployKeys.Administers(ctx, repo)
		if err != nil {
			return err
		}
		if !ok {
			if n.refused == nil {
				n.refused = map[string]time.Time{}
			}
			n.refused[repo] = time.Now().Add(refusedAgain)
			m.o.Logger.Info("a cloud node gets no access to a repository that this computer's GitHub account does not administer", "node", m.record(n).Node.ID, "repo", repo)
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
		if first == "" {
			first = repo
		}
	}
	return m.turnTokenTo(ctx, n, first)
}
