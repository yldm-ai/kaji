//go:build !js

package cloud

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// pushToken is what Git on a node reads and pushes with in the repositories of one owner.
type pushToken struct {
	GitHubToken
	// asked lists the repositories it was asked for, and checked is when the access of the app was last looked at.
	asked   []string
	checked time.Time
}

// renewPushes gives Git on a node a token for each owner of the repositories that the node opens, before the last one ends and when the app may do something else. They are not the token of gh, which follows the work from one owner to another: a push for the owner before has to go on. Deploy keys from before the app stay unused until the node is destroyed. The caller holds n.prepare.
//
// Note: why tokens replace deploy keys is in .agents/notes/implemented/architecture/2027-01-02-the-github-app-replaces-deploy-keys.md.
func (m *Manager) renewPushes(ctx context.Context, n *node, target sshtunnel.Target) error {
	pool, rec := m.o.Pool(), m.record(n)
	if !m.usesApp(pool) {
		return nil
	}
	byOwner := map[string][]string{}
	for _, repo := range openedRepos(rec) {
		owner, _, _ := strings.Cut(repo, "/")
		byOwner[owner] = append(byOwner[owner], repo)
	}
	next := maps.Clone(n.pushes)
	if next == nil {
		next = map[string]pushToken{}
	}
	fresh := map[string]GitHubToken{}
	var problems []error
	for _, owner := range slices.Sorted(maps.Keys(byOwner)) {
		have, repos := next[owner], byOwner[owner]
		due := !slices.Equal(have.asked, repos) || time.Until(have.ExpiresAt) <= tokenRenew
		if !due && time.Since(have.checked) < accessCheck {
			continue
		}
		token, err := m.pushToken(ctx, pool.GitHubApp, repos, have, due)
		switch {
		case err == nil:
			if token.Value != have.Value {
				fresh[owner] = token
			}
			next[owner] = pushToken{GitHubToken: token, asked: repos, checked: time.Now()}
			continue
		case IsAppRefusal(err):
			// GitHub ended the last token too.
			have.ExpiresAt = time.Time{}
		case !due:
			m.o.Logger.Warn("the access of the GitHub App could not be looked at", "node", rec.Node.ID, "error", err)
			have.checked = time.Now()
			next[owner] = have
			continue
		}
		next[owner] = have
		problems = append(problems, err)
		m.notePushes(n, repos, func(repo string) error {
			if have.Pushes(repo) && time.Now().Before(have.ExpiresAt) {
				return nil
			}
			return err
		})
	}
	names, all := map[string][]string{}, []string(nil)
	for owner, t := range next {
		if t.Value != "" {
			names[owner] = t.spellings()
			all = append(all, names[owner]...)
		}
	}
	slices.Sort(all)
	set := strings.Join(all, " ")
	if set != n.pushSet || len(fresh) > 0 {
		script := tokenFiles("push", fresh)
		if set != n.pushSet {
			script = gitHubOverHTTPS + helperScript("push", names) + script
		}
		if err := m.deliver(ctx, n, target, fresh, script); err != nil {
			for owner := range fresh {
				m.notePushes(n, byOwner[owner], func(repo string) error {
					if have := n.pushes[owner]; have.Pushes(repo) && time.Now().Before(have.ExpiresAt) {
						return nil
					}
					return err
				})
			}
			return errors.Join(append(problems, err)...)
		}
	}
	n.pushes, n.pushSet = next, set
	for owner, t := range next {
		if !time.Now().Before(t.ExpiresAt) {
			continue
		}
		m.notePushes(n, byOwner[owner], func(repo string) error {
			switch {
			case !slices.Contains(t.Repos, repo):
				return fmt.Errorf("the GitHub App %d is not installed there", pool.GitHubApp.ID)
			case !t.Pushes(repo):
				return errors.New("the GitHub App may not write there, it needs the permission Contents: write")
			}
			return nil
		})
	}
	return errors.Join(problems...)
}

// pushToken returns the token for repos, which belong to one owner: have while it is not due and the app may do the same as before, or else a new one.
func (m *Manager) pushToken(ctx context.Context, app protocol.CloudGitHubApp, repos []string, have pushToken, due bool) (GitHubToken, error) {
	access, err := m.o.GitHubTokens.FindAccess(ctx, app, repos)
	if err != nil {
		return GitHubToken{}, err
	}
	// Git needs no more than this.
	access.Permissions = &github.InstallationPermissions{Contents: access.Permissions.Contents, Workflows: access.Permissions.Workflows}
	if !due && reflect.DeepEqual(access, have.GitHubAccess) {
		return have.GitHubToken, nil
	}
	token, err := m.o.GitHubTokens.IssueToken(ctx, app, access)
	if err == nil && !isGitHubName(token.Value) {
		err = errors.New("GitHub answered with a token that cannot be used")
	}
	return token, err
}

// spellings lists the repositories of a token in lower case and in the letters that GitHub shows. Git compares addresses letter by letter.
func (t GitHubToken) spellings() []string {
	names := slices.Clone(t.Repos)
	for _, spelled := range t.Spelled {
		// It goes into a script.
		if repo := gitHubRepo(spelled); slices.Contains(t.Repos, repo) && strings.EqualFold(spelled, repo) && !slices.Contains(names, spelled) {
			names = append(names, spelled)
		}
	}
	return names
}

// notePushes has the record of a node say why it cannot push to some of repos, and no longer say it of the others.
func (m *Manager) notePushes(n *node, repos []string, why func(repo string) error) {
	rec, notes := m.record(n), map[string]string{}
	for _, repo := range repos {
		note := ""
		if err := why(repo); err != nil {
			note = noAccess(repo, err)
		}
		if note != accessNote(rec, repo) {
			notes[repo] = note
		}
	}
	if len(notes) == 0 || n.step.Err() != nil {
		return
	}
	if err := m.change(n, func(rec *store.CloudNodeRecord) {
		for _, repo := range repos {
			if note, ok := notes[repo]; ok {
				noteAccess(rec, repo, note)
			}
		}
	}); err != nil && !errors.Is(err, errDestroying) {
		m.o.Logger.Warn("save cloud node", "node", rec.Node.ID, "error", err)
	}
}

// gitHubOverHTTPS has Git open GitHub with tokens, whichever way an address is written, and undoes what openRepo set up for deploy keys. A helper that somebody set up for github.com stays.
var gitHubOverHTTPS = fileScript(gitCredential, `{
set -e
dir=$HOME/.config/kaji-node
mkdir -p "$dir"
mv "$f" "$dir/git-credential"
chmod 700 "$dir/git-credential"
git config --global --get-all credential.https://github.com.helper | grep -q . || git config --global --add credential.https://github.com.helper "$dir/git-credential"
git config --global --name-only --get-regexp '^url\.git@github\.com:.*\.insteadof$' | sort -u | while read -r key; do git config --global --remove-section "${key%.*}"; done
[ "$(git config --global core.sshCommand)" != "$dir/git-ssh" ] || git config --global --unset-all core.sshCommand
for from in git@github.com: ssh://git@github.com/; do
  git config --global --get-all url.https://github.com/.insteadOf | grep -qxF "$from" || git config --global --add url.https://github.com/.insteadOf "$from"
done
}`)
