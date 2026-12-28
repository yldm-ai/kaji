//go:build !js

package cloud

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

const (
	// tokenRenew is how long before its end a GitHub token is replaced. GitHub ends it after an hour, so a daemon that is away for less than this leaves no gap.
	tokenRenew = 30 * time.Minute
	// accessRetry is how long after a failure a node is given its access again.
	accessRetry   = 5 * time.Minute
	accessTimeout = time.Minute
)

// GitHubToken lets a node use GitHub's API for some repositories, for an hour.
type GitHubToken struct {
	Value     string
	Login     string // the account that GitHub shows for what is done with it
	Repos     []string
	ExpiresAt time.Time
}

// GitHubTokens issues tokens of the user's GitHub App, whose private key never leaves this computer.
type GitHubTokens interface {
	// IssueToken returns a token for those of repos, named owner/repo, that belong to the installation of the first one with the app.
	IssueToken(ctx context.Context, app protocol.CloudGitHubApp, repos []string) (GitHubToken, error)
	RevokeToken(ctx context.Context, token string) error
}

// GitHubApp talks to GitHub as an app.
type GitHubApp struct {
	// URL replaces the address of GitHub's API (tests).
	URL string
}

func (g GitHubApp) client(token string) (*github.Client, error) {
	opts := []github.ClientOptionsFunc{github.WithAuthToken(token)}
	if g.URL != "" {
		opts = append(opts, github.WithURLs(&g.URL, nil))
	}
	return github.NewClient(opts...)
}

func appJWT(app protocol.CloudGitHubApp) (string, error) {
	info, err := os.Stat(app.KeyFile)
	if err != nil {
		return "", fmt.Errorf("cloud_pool.github_app.key_file: %w", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("cloud_pool.github_app.key_file: other users of this computer can read %s; run chmod 600 on it", app.KeyFile)
	}
	b, err := os.ReadFile(app.KeyFile)
	if err != nil {
		return "", fmt.Errorf("cloud_pool.github_app.key_file: %w", err)
	}
	key, err := jwt.ParseRSAPrivateKeyFromPEM(b)
	if err != nil {
		return "", errors.New("cloud_pool.github_app.key_file is not the private key of a GitHub App")
	}
	now := time.Now()
	// GitHub takes at most ten minutes, and its clock may be behind.
	return jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer: strconv.FormatInt(app.ID, 10), IssuedAt: jwt.NewNumericDate(now.Add(-time.Minute)), ExpiresAt: jwt.NewNumericDate(now.Add(8 * time.Minute)),
	}).SignedString(key)
}

func (g GitHubApp) IssueToken(ctx context.Context, app protocol.CloudGitHubApp, repos []string) (GitHubToken, error) {
	signed, err := appJWT(app)
	if err != nil {
		return GitHubToken{}, err
	}
	client, err := g.client(signed)
	if err != nil {
		return GitHubToken{}, err
	}
	var at *github.Installation
	var out GitHubToken
	var names []string
	for _, full := range repos {
		owner, name, _ := strings.Cut(full, "/")
		found, resp, err := client.Apps.GetRepositoryInstallation(ctx, owner, name)
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			continue
		}
		if err != nil {
			return GitHubToken{}, err
		}
		if at == nil {
			at = found
		}
		if found.GetID() == at.GetID() {
			out.Repos, names = append(out.Repos, full), append(names, name)
		}
	}
	if at == nil {
		return GitHubToken{}, fmt.Errorf("the GitHub App %d is not installed on %s", app.ID, strings.Join(repos, ", "))
	}
	has := at.GetPermissions()
	if has.GetPullRequests() != "write" || has.GetContents() == "" {
		return GitHubToken{}, errors.New("the GitHub App needs the permissions Pull requests: write and Contents: read")
	}
	// Contents stays at read, even if the app has more: the deploy key pushes, and a token that can write could also merge.
	want := &github.InstallationPermissions{PullRequests: new("write"), Contents: new("read")}
	for _, p := range []struct{ has, want **string }{{&has.Checks, &want.Checks}, {&has.Actions, &want.Actions}, {&has.Statuses, &want.Statuses}} {
		if *p.has != nil {
			*p.want = new("read")
		}
	}
	token, _, err := client.Apps.CreateInstallationToken(ctx, at.GetID(), github.CreateInstallationTokenRequest{Repositories: names, Permissions: want})
	if err != nil {
		return GitHubToken{}, err
	}
	out.Value, out.Login, out.ExpiresAt = token.GetToken(), at.GetAppSlug()+"[bot]", token.GetExpiresAt().Time
	return out, nil
}

func (g GitHubApp) RevokeToken(ctx context.Context, token string) error {
	client, err := g.client(token)
	if err != nil {
		return err
	}
	resp, err := client.Apps.RevokeInstallationToken(ctx)
	if resp != nil && resp.StatusCode == http.StatusUnauthorized {
		return nil // it ended already
	}
	return err
}

// GitIdentity returns the name and address that commits of this computer's user carry.
func GitIdentity(ctx context.Context) (name, email string) {
	get := func(key string) string {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "git", "config", "--global", "--includes", "--get", key)
		out, _ := cmd.Output()
		return strings.TrimSpace(string(out))
	}
	return get("user.name"), get("user.email")
}

func quote1(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// identityScript has commits on a node carry a name, unless the setup script chose one.
func identityScript(name, email string) string {
	return "git config --global --get user.name >/dev/null || git config --global user.name " + quote1(name) + " || exit 1\n" +
		"git config --global --get user.email >/dev/null || git config --global user.email " + quote1(email) + "\n"
}

// ownSignIn is what ghScript prints when somebody signed in to GitHub on the node.
const ownSignIn = "own sign-in"

var gitHubTokenChars = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// ghScript signs gh in on a node. gh reads the file each time it runs, so sessions that are under way get the next token too. A file that is not as Kaji left it has a sign-in of the user, and stays while it works: one that ended would keep the node without access for good. Two copies tell that, because the script may stop between any two steps.
func ghScript(t GitHubToken) (string, error) {
	if !gitHubTokenChars.MatchString(t.Value) || strings.ContainsAny(t.Login, "\"\\\r\n") {
		return "", errors.New("GitHub answered with a token that cannot be used")
	}
	return `set -e
umask 077
dir=$HOME/.config/kaji-node
gh=$HOME/.config/gh
mkdir -p "$dir" "$gh"
if [ -s "$gh/hosts.yml" ] && ! cmp -s "$gh/hosts.yml" "$dir/gh-last" && ! cmp -s "$gh/hosts.yml" "$dir/gh-next"; then
  code=0
  problem=$(env -u GH_TOKEN -u GITHUB_TOKEN timeout 20 gh api --hostname github.com rate_limit 2>&1 >/dev/null) || code=$?
  # 4 means that nobody is signed in to github.com.
  case "$code $problem" in
  "4 "* | *"(HTTP 401)"*) cp "$gh/hosts.yml" "$dir/gh-ended" ;;
  *)
    echo '` + ownSignIn + `'
    exit 0
    ;;
  esac
fi
[ ! -s "$gh/hosts.yml" ] || cp "$gh/hosts.yml" "$dir/gh-last"
[ -e "$gh/config.yml" ] || echo 'version: "1"' >"$gh/config.yml"
cat >"$dir/gh-next" <<'KAJI_GITHUB'
github.com:
    git_protocol: ssh
    users:
        "` + t.Login + `":
            oauth_token: ` + t.Value + `
    user: "` + t.Login + `"
    oauth_token: ` + t.Value + `
KAJI_GITHUB
cp "$dir/gh-next" "$gh/hosts.yml.kaji"
mv "$gh/hosts.yml.kaji" "$gh/hosts.yml"
`, nil
}

// equip gives a node what its agents need to commit and to open pull requests, when that is due. The caller holds n.prepare.
func (m *Manager) equip(ctx context.Context, n *node, target sshtunnel.Target) {
	if time.Now().Before(n.accessRetry) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, accessTimeout)
	defer cancel()
	var notes []string
	if err := m.identify(ctx, n, target); err != nil {
		notes = append(notes, "Commits on the node need an author: "+err.Error()+".")
	}
	if err := m.renewGitHub(ctx, n, target); err != nil {
		m.o.Logger.Warn("cloud node without a new GitHub token", "node", m.record(n).Node.ID, "error", err)
		n.accessRetry = time.Now().Add(accessRetry)
		// Until the last token ends, nothing is missing.
		if !time.Now().Before(n.gitHub.ExpiresAt) {
			notes = append(notes, "The node cannot open pull requests: "+err.Error()+".")
		}
	}
	if len(notes) > 0 {
		n.accessRetry = time.Now().Add(accessRetry)
	}
	if len(n.gitHubLacks) > 0 {
		notes = append(notes, "The node cannot open pull requests in "+strings.Join(n.gitHubLacks, ", ")+": the GitHub App is not installed there, or for another account than its first repository.")
	}
	// As joinNotes writes it into Node.Missing, or it would not be found there again.
	note := joinNotes(notes...)
	if ctx.Err() != nil && n.step.Err() != nil || m.record(n).AccessNote == note {
		return
	}
	if err := m.change(n, func(rec *store.CloudNodeRecord) {
		rec.Node.Missing = joinNotes(strings.Replace(rec.Node.Missing, rec.AccessNote, "", 1), note)
		rec.AccessNote = note
	}); err != nil && !errors.Is(err, errDestroying) {
		m.o.Logger.Warn("save cloud node", "error", err)
	}
}

func joinNotes(notes ...string) string {
	return strings.Join(strings.Fields(strings.Join(notes, " ")), " ")
}

func (m *Manager) identify(ctx context.Context, n *node, target sshtunnel.Target) error {
	if n.identified || m.o.GitIdentity == nil {
		return nil
	}
	name, email := m.o.GitIdentity(ctx)
	if name == "" || email == "" {
		return errors.New("set user.name and user.email with git config --global on the daemon's computer")
	}
	if _, err := m.o.Run(ctx, target, identityScript(name, email)); err != nil {
		return err
	}
	n.identified = true
	return nil
}

func (m *Manager) renewGitHub(ctx context.Context, n *node, target sshtunnel.Target) error {
	pool, rec := m.o.Pool(), m.record(n)
	repos := strings.Fields(rec.DeployRepos)
	if pool.GitHub == protocol.CloudGitHubOff || pool.GitHubApp.ID == 0 || m.o.GitHubTokens == nil || len(repos) == 0 {
		return nil
	}
	if n.gitHubFor == rec.DeployRepos && time.Until(n.gitHub.ExpiresAt) > tokenRenew {
		return nil
	}
	token, err := m.o.GitHubTokens.IssueToken(ctx, pool.GitHubApp, repos)
	if err != nil {
		return err
	}
	fresh := false
	for _, repo := range token.Repos {
		if hasRepo(rec.TokenRepos, repo) {
			continue
		}
		c := protocol.NodeCredential{Kind: protocol.NodeCredentialGitHubToken, Scope: repo}
		if err := m.issued(rec, c); err != nil {
			return errors.Join(err, m.o.GitHubTokens.RevokeToken(ctx, token.Value))
		}
		m.credential(true, rec.Node, c)
		rec.TokenRepos, fresh = strings.TrimSpace(rec.TokenRepos+" "+repo), true
	}
	if fresh {
		if err := m.change(n, func(r *store.CloudNodeRecord) { r.TokenRepos = rec.TokenRepos }); err != nil {
			return errors.Join(err, m.o.GitHubTokens.RevokeToken(ctx, token.Value))
		}
	}
	script, err := ghScript(token)
	if err != nil {
		return errors.Join(err, m.o.GitHubTokens.RevokeToken(ctx, token.Value))
	}
	out, err := m.o.Run(ctx, target, script)
	if err != nil {
		// Nobody has it, or it cannot be told.
		_ = m.o.GitHubTokens.RevokeToken(context.WithoutCancel(ctx), token.Value)
		return errors.New(strings.ReplaceAll(err.Error(), token.Value, "[token]"))
	}
	if strings.Contains(out, ownSignIn) {
		_ = m.o.GitHubTokens.RevokeToken(ctx, token.Value)
	}
	// The one before stays until it ends, for a command that is under way.
	n.gitHub, n.gitHubFor = token, rec.DeployRepos
	n.gitHubLacks = slices.DeleteFunc(repos, func(repo string) bool { return slices.Contains(token.Repos, repo) })
	return nil
}

// keepAccess renews the access of a ready node. Work that is being prepared there does it by itself.
func (m *Manager) keepAccess(n *node) {
	if !n.prepare.TryLock() {
		return
	}
	defer n.prepare.Unlock()
	rec := m.record(n)
	target, err := nodeTarget(m.dir(rec.Node.ID), rec.Node.Address)
	if err != nil {
		return
	}
	m.equip(n.step, n, target)
}

// endGitHubToken takes back the token of a node that is to be destroyed. One from before a restart of the daemon is not known any more and ends within the hour, so this never keeps the node. The caller holds n.prepare.
func (m *Manager) endGitHubToken(ctx context.Context, n *node) {
	rec := m.record(n)
	if n.gitHub.Value != "" && m.o.GitHubTokens != nil {
		if err := m.o.GitHubTokens.RevokeToken(ctx, n.gitHub.Value); err != nil {
			m.o.Logger.Warn("the GitHub token of a cloud node ends by itself", "node", rec.Node.ID, "at", n.gitHub.ExpiresAt, "error", err)
		}
		n.gitHub = GitHubToken{}
	}
	if rec.TokenRepos == "" {
		return
	}
	for _, repo := range strings.Fields(rec.TokenRepos) {
		m.revoked(rec.Node.ID, protocol.NodeCredentialGitHubToken, repo)
		m.credential(false, rec.Node, protocol.NodeCredential{Kind: protocol.NodeCredentialGitHubToken, Scope: repo})
	}
	if err := m.save(n, func(rec *store.CloudNodeRecord) error { rec.TokenRepos = ""; return nil }); err != nil {
		m.o.Logger.Warn("save cloud node", "node", rec.Node.ID, "error", err)
	}
}
