//go:build !js

package cloud

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"reflect"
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
	accessRetry = 5 * time.Minute
	// accessCheck is how often GitHub is asked whether the app may do something else than when the node got its token, which keeps the permissions it was made with.
	accessCheck       = 5 * time.Minute
	accessTimeout     = time.Minute
	revokeTimeout     = 15 * time.Second
	gitHubHTTPTimeout = 30 * time.Second
)

// GitHubAccess is what the user's GitHub App may do for a node.
type GitHubAccess struct {
	Installation int64
	Login        string   // the account that GitHub shows for what is done with it
	Repos        []string // in lower case, as owner/repo
	Permissions  *github.InstallationPermissions
	// Renamed holds the ID at GitHub of each of Repos that has another name there by now, nil for none.
	Renamed map[string]int64
}

// Pushes reports whether Git can push to repo with a token for this access.
func (a GitHubAccess) Pushes(repo string) bool {
	return a.Permissions.GetContents() == "write" && slices.Contains(a.Repos, repo)
}

// CanWriteContents reports whether this access grants Contents: write.
func (a GitHubAccess) CanWriteContents() bool {
	return a.Permissions.GetContents() == "write"
}

// IsAppRefusal reports whether err is a GitHub refusal that only a change to the app or its installations can fix.
func IsAppRefusal(err error) bool {
	_, ok := errors.AsType[appRefusal](err)
	return ok
}

// ValidGitHubToken reports whether s is a GitHub token value safe to write to configuration files.
func ValidGitHubToken(s string) bool { return isGitHubName(s) }

// GitHubToken lets a node use GitHub for some repositories, for an hour.
type GitHubToken struct {
	GitHubAccess
	Value     string
	Spelled   []string // Repos in the letters that GitHub shows, as far as it told them
	ExpiresAt time.Time
}

// appRefusal is an answer of GitHub that only a change of the app or its installations can turn around.
type appRefusal string

func (e appRefusal) Error() string { return string(e) }

// GitHubTokens issues tokens of the user's GitHub App, whose private key never leaves this computer.
type GitHubTokens interface {
	// Owners lists the accounts that the app is installed on.
	Owners(ctx context.Context, app protocol.CloudGitHubApp) ([]string, error)
	// FindAccess returns what the app may do in those of repos, named owner/repo, that belong to the installation of the first one with the app.
	FindAccess(ctx context.Context, app protocol.CloudGitHubApp, repos []string) (GitHubAccess, error)
	IssueToken(ctx context.Context, app protocol.CloudGitHubApp, access GitHubAccess) (GitHubToken, error)
	// ReadToken issues a token that only reads the contents of repos, which belong to one owner.
	ReadToken(ctx context.Context, app protocol.CloudGitHubApp, repos []string) (GitHubToken, error)
	RevokeToken(ctx context.Context, token string) error
}

// GitHubApp talks to GitHub as an app.
type GitHubApp struct {
	// URL replaces the address of GitHub's API (tests).
	URL string
}

func (g GitHubApp) client(token string) (*github.Client, error) {
	opts := []github.ClientOptionsFunc{github.WithTimeout(gitHubHTTPTimeout), github.WithAuthToken(token)}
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

func (g GitHubApp) appClient(app protocol.CloudGitHubApp) (*github.Client, error) {
	signed, err := appJWT(app)
	if err != nil {
		return nil, err
	}
	return g.client(signed)
}

func (g GitHubApp) Owners(ctx context.Context, app protocol.CloudGitHubApp) ([]string, error) {
	client, err := g.appClient(app)
	if err != nil {
		return nil, err
	}
	var out []string
	for at, err := range client.Apps.ListInstallationsIter(ctx, &github.ListOptions{PerPage: 100}) {
		if err != nil {
			return nil, err
		}
		if owner := at.GetAccount().GetLogin(); owner != "" && at.SuspendedAt == nil {
			out = append(out, owner)
		}
	}
	return out, nil
}

func (g GitHubApp) FindAccess(ctx context.Context, app protocol.CloudGitHubApp, repos []string) (GitHubAccess, error) {
	client, err := g.appClient(app)
	if err != nil {
		return GitHubAccess{}, err
	}
	type candidate struct {
		installation *github.Installation
		repos        []string
		renamed      map[string]int64
	}
	var candidates []*candidate
	byID := map[int64]*candidate{}
	if len(repos) == 0 {
		for found, err := range client.Apps.ListInstallationsIter(ctx, &github.ListOptions{PerPage: 100}) {
			if err != nil {
				return GitHubAccess{}, err
			}
			if found.SuspendedAt != nil {
				continue
			}
			candidates = append(candidates, &candidate{installation: found})
		}
		if len(candidates) == 0 {
			return GitHubAccess{}, appRefusal(fmt.Sprintf("the GitHub App %d is not installed on any account", app.ID))
		}
	}
	for _, full := range repos {
		owner, name, _ := strings.Cut(full, "/")
		found, resp, err := client.Apps.GetRepositoryInstallation(ctx, owner, name)
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			continue
		}
		if err != nil {
			return GitHubAccess{}, err
		}
		c := byID[found.GetID()]
		if c == nil {
			c = &candidate{installation: found}
			byID[found.GetID()] = c
			candidates = append(candidates, c)
		}
		c.repos = append(c.repos, full)
		if id := redirectedTo(resp); id != 0 {
			if c.renamed == nil {
				c.renamed = map[string]int64{}
			}
			c.renamed[full] = id
		}
	}
	if len(candidates) == 0 {
		return GitHubAccess{}, appRefusal(fmt.Sprintf("the GitHub App %d is not installed on %s", app.ID, strings.Join(repos, ", ")))
	}
	// Prefer an installation that can write, and then the one of the repository that was asked for first. How many repositories an owner has here says nothing about which of them the work needs.
	best := candidates[0]
	for _, c := range candidates[1:] {
		if betterInstallation(c.installation, best.installation) {
			best = c
		}
	}
	at := best.installation
	has := at.GetPermissions()
	if has.GetPullRequests() != "write" || has.GetContents() == "" {
		return GitHubAccess{}, appRefusal("the GitHub App needs the permissions Pull requests: write and Contents: read")
	}
	// As much as the user granted the app, but only of what work on code needs: a node never administers a repository or reads its secrets.
	out := GitHubAccess{Installation: at.GetID(), Login: at.GetAppSlug() + "[bot]"}
	out.Permissions = &github.InstallationPermissions{
		Contents: has.Contents, PullRequests: has.PullRequests, Workflows: has.Workflows, Issues: has.Issues,
		Checks: has.Checks, Actions: has.Actions, Statuses: has.Statuses,
	}
	out.Repos, out.Renamed = best.repos, best.renamed
	return out, nil
}

// redirectedTo returns the ID of the repository that GitHub passed a request with an old name on to, 0 when the name is the current one.
func redirectedTo(resp *github.Response) int64 {
	if resp == nil || resp.Request == nil {
		return 0
	}
	_, rest, _ := strings.Cut(resp.Request.URL.Path, "/repositories/")
	id, _, _ := strings.Cut(rest, "/")
	n, _ := strconv.ParseInt(id, 10, 64)
	return n
}

// tokenNames returns the names that GitHub takes for access.Repos in a request for a token. It follows an old name everywhere but there, where one would keep the node without a token for all of them. The new name comes with a token for the ID, which ends at once.
func (g GitHubApp) tokenNames(ctx context.Context, client *github.Client, access GitHubAccess) ([]string, error) {
	current := map[int64]string{}
	if len(access.Renamed) > 0 {
		token, _, err := client.Apps.CreateInstallationToken(ctx, access.Installation, github.CreateInstallationTokenRequest{
			RepositoryIDs: slices.Compact(slices.Sorted(maps.Values(access.Renamed))),
			Permissions:   &github.InstallationPermissions{Metadata: new("read")},
		})
		if err != nil {
			return nil, err
		}
		revokeCtx, cancelRevoke := context.WithTimeout(context.WithoutCancel(ctx), revokeTimeout)
		_ = g.RevokeToken(revokeCtx, token.GetToken())
		cancelRevoke()
		for _, repo := range token.Repositories {
			current[repo.GetID()] = repo.GetFullName()
		}
	}
	var names []string
	for _, full := range access.Repos {
		_, name, _ := strings.Cut(cmp.Or(current[access.Renamed[full]], full), "/")
		if !slices.ContainsFunc(names, func(have string) bool { return strings.EqualFold(have, name) }) {
			names = append(names, name)
		}
	}
	return names, nil
}

func betterInstallation(a, b *github.Installation) bool {
	aValid := a.GetPermissions().GetPullRequests() == "write" && a.GetPermissions().GetContents() != ""
	bValid := b.GetPermissions().GetPullRequests() == "write" && b.GetPermissions().GetContents() != ""
	if aValid != bValid {
		return aValid
	}
	aWrite := a.GetPermissions().GetContents() == "write"
	bWrite := b.GetPermissions().GetContents() == "write"
	return aWrite && !bWrite
}

func (g GitHubApp) IssueToken(ctx context.Context, app protocol.CloudGitHubApp, access GitHubAccess) (GitHubToken, error) {
	client, err := g.appClient(app)
	if err != nil {
		return GitHubToken{}, err
	}
	names, err := g.tokenNames(ctx, client, access)
	if err != nil {
		return GitHubToken{}, err
	}
	token, _, err := client.Apps.CreateInstallationToken(ctx, access.Installation, github.CreateInstallationTokenRequest{Repositories: names, Permissions: access.Permissions})
	if err != nil {
		return GitHubToken{}, err
	}
	out := GitHubToken{GitHubAccess: access, Value: token.GetToken(), ExpiresAt: token.GetExpiresAt().Time}
	fillRepos := len(out.Repos) == 0
	for _, repo := range token.Repositories {
		full := repo.GetFullName()
		out.Spelled = append(out.Spelled, full)
		if fillRepos {
			if r := gitHubRepo(full); r != "" && !slices.Contains(out.Repos, r) {
				out.Repos = append(out.Repos, r)
			}
		}
	}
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

// ghScript signs gh in on a node. gh reads the file each time it runs, so sessions that are under way get the next token too. A file that is not as Kaji left it has a sign-in of the user, and stays while it works: one that ended would keep the node without access for good. Two copies tell that, because the script may stop between any two steps.
func ghScript(t GitHubToken) (string, error) {
	if !isGitHubName(t.Value) || strings.ContainsAny(t.Login, "\"\\\r\n") {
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
			cannot := "open pull requests"
			if repos := strings.Fields(m.record(n).TokenPush); len(repos) > 0 {
				cannot = "push to " + strings.Join(repos, ", ") + " or " + cannot
			}
			notes = append(notes, "The node cannot "+cannot+": "+err.Error()+".")
		}
	}
	if err := m.renewReads(ctx, n, target); err != nil {
		m.o.Logger.Warn("cloud node without access to repositories to read", "node", m.record(n).Node.ID, "error", err)
		n.accessRetry = time.Now().Add(accessRetry)
		if lacks := n.unread(time.Now()); len(lacks) > 0 {
			notes = append(notes, "The node cannot read "+strings.Join(lacks, ", ")+": "+err.Error()+".")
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

// tokenRepos lists the repositories that a node's token is for. A repository
// from another owner that most recently needed access comes first, since its
// installation decides the token; repositories of the node's own owner retain
// the original order.
func tokenRepos(rec store.CloudNodeRecord) []string {
	repos := strings.Fields(rec.DeployRepos)
	preferred := rec.TokenRepository
	own := gitHubRepo(rec.Node.Spec.Repo)
	if preferred == "" || own != "" && sameGitHubOwner(preferred, own) {
		preferred = own
	}
	if preferred != "" {
		repos = append([]string{preferred}, slices.DeleteFunc(repos, func(repo string) bool { return strings.EqualFold(repo, preferred) })...)
	}
	return repos
}

// tokenFor has the node's token follow work for repo, which the node opens already, when the token is for another owner. The caller holds n.prepare.
func (m *Manager) tokenFor(ctx context.Context, n *node, repo string) error {
	rec := m.record(n)
	if m.o.Pool().GitHubApp.ID == 0 || rec.Node.Phase != protocol.CloudNodeReady || !hasRepo(rec.DeployRepos, repo) || sameGitHubOwner(tokenRepos(rec)[0], repo) {
		return nil
	}
	target, err := nodeTarget(m.dir(rec.Node.ID), rec.Node.Address)
	if err != nil {
		return err
	}
	if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.TokenRepository = repo }); err != nil {
		return err
	}
	n.accessRetry = time.Time{}
	m.equip(ctx, n, target)
	return nil
}

func sameGitHubOwner(a, b string) bool {
	aOwner, _, aOK := strings.Cut(a, "/")
	bOwner, _, bOK := strings.Cut(b, "/")
	return aOK && bOK && strings.EqualFold(aOwner, bOwner)
}

// renewGitHub gives a node its next token when the last one is about to end, when the node has other repositories, and when the app may do something else than before.
func (m *Manager) renewGitHub(ctx context.Context, n *node, target sshtunnel.Target) error {
	pool, rec := m.o.Pool(), m.record(n)
	repos := tokenRepos(rec)
	if pool.GitHub == protocol.CloudGitHubOff || pool.GitHubApp.ID == 0 || m.o.GitHubTokens == nil || len(repos) == 0 {
		return nil
	}
	wanted := strings.Join(repos, " ")
	due := n.gitHubFor != wanted || time.Until(n.gitHub.ExpiresAt) <= tokenRenew
	if !due && time.Since(n.gitHubChecked) < accessCheck {
		return m.pushWithToken(ctx, n, target)
	}
	access, err := m.o.GitHubTokens.FindAccess(ctx, pool.GitHubApp, repos)
	if _, refused := errors.AsType[appRefusal](err); refused {
		// GitHub ended the last token too, or it does less than it should.
		n.gitHub.ExpiresAt = time.Time{}
	} else if err != nil && !due {
		m.o.Logger.Warn("the access of the GitHub App could not be looked at", "node", rec.Node.ID, "error", err)
		n.gitHubChecked = time.Now()
		return m.pushWithToken(ctx, n, target)
	}
	if err != nil {
		return err
	}
	n.gitHubChecked = time.Now()
	if !due && reflect.DeepEqual(access, n.gitHub.GitHubAccess) {
		return m.pushWithToken(ctx, n, target)
	}
	token, err := m.o.GitHubTokens.IssueToken(ctx, pool.GitHubApp, access)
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
		revokeCtx, cancelRevoke := context.WithTimeout(context.WithoutCancel(ctx), revokeTimeout)
		_ = m.o.GitHubTokens.RevokeToken(revokeCtx, token.Value)
		cancelRevoke()
		return errors.New(strings.ReplaceAll(err.Error(), token.Value, "[token]"))
	}
	n.ownGitHub = strings.Contains(out, ownSignIn)
	if n.ownGitHub {
		_ = m.o.GitHubTokens.RevokeToken(ctx, token.Value)
	}
	// The one before stays until it ends, for a command that is under way.
	n.gitHub, n.gitHubFor = token, wanted
	n.gitHubLacks = slices.DeleteFunc(repos, func(repo string) bool { return slices.Contains(token.Repos, repo) })
	return m.pushWithToken(ctx, n, target)
}

// gitCredential answers Git with the sign-in of gh, which always has the current token. Plain Ubuntu has no gh, but the file that it would read.
const gitCredential = `#!/bin/sh
[ "$1" = get ] || exit 0
command -v gh >/dev/null && exec gh auth git-credential get
token=$(sed -n 's/^    oauth_token: //p' "$HOME/.config/gh/hosts.yml" | head -n 1)
[ -n "$token" ] && printf 'username=x-access-token\npassword=%s\n' "$token"
`

// gitTokenScript has Git use the node's token for repositories, whichever way their address is written. Git compares addresses letter by letter, so each spelling needs its own line. A helper that somebody set up for github.com stays.
func gitTokenScript(repos []string) string {
	var b strings.Builder
	b.WriteString(`set -e
dir=$HOME/.config/kaji-node
mkdir -p "$dir"
mv "$f" "$dir/git-credential"
chmod 700 "$dir/git-credential"
git config --global --get-all credential.https://github.com.helper | grep -q . || git config --global --add credential.https://github.com.helper "$dir/git-credential"
`)
	for _, repo := range repos {
		for _, from := range []string{"git@github.com:", "ssh://git@github.com/"} {
			address := from + repo
			b.WriteString(`git config --global --get-all url."https://github.com/` + repo + `".insteadOf | grep -qxF '` + address + `' || git config --global --add url."https://github.com/` + repo + `".insteadOf '` + address + "'\n")
		}
	}
	return fileScript(gitCredential, "{\n"+b.String()+"}")
}

// pushWithToken lets Git push with the node's token where the node could get no deploy key, such as in an organization that turned them off. A key goes first, because it outlasts a daemon that is away. The caller holds n.prepare.
func (m *Manager) pushWithToken(ctx context.Context, n *node, target sshtunnel.Target) error {
	if n.ownGitHub {
		return nil
	}
	rec := m.record(n)
	var open, names []string
	for _, repo := range n.gitHub.Repos {
		if accessNote(rec, repo) == "" || !n.gitHub.Pushes(repo) {
			continue
		}
		open, names = append(open, repo), append(names, repo)
		for _, spelled := range n.gitHub.Spelled {
			if spelled != repo && strings.EqualFold(spelled, repo) && gitHubRepo(spelled) == repo {
				names = append(names, spelled)
			}
		}
	}
	pushing := strings.Fields(rec.TokenPush)
	lost := slices.DeleteFunc(slices.Clone(pushing), n.gitHub.Pushes)
	if len(open)+len(lost) == 0 {
		return nil
	}
	if len(open) > 0 {
		if _, err := m.o.Run(ctx, target, gitTokenScript(names)); err != nil {
			return err
		}
	}
	return m.change(n, func(rec *store.CloudNodeRecord) {
		for _, repo := range open {
			noteAccess(rec, repo, "")
			if !hasRepo(rec.TokenPush, repo) {
				rec.TokenPush = strings.TrimSpace(rec.TokenPush + " " + repo)
			}
		}
		for _, repo := range lost {
			noteAccess(rec, repo, noAccess(repo, errors.New("the GitHub App may no longer write there")))
			rec.TokenPush = withoutRepo(rec.TokenPush, repo)
		}
	})
}

func withoutRepo(repos, repo string) string {
	return strings.Join(slices.DeleteFunc(strings.Fields(repos), func(r string) bool { return r == repo }), " ")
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
	for _, owner := range slices.Sorted(maps.Keys(n.reads)) {
		if err := m.o.GitHubTokens.RevokeToken(ctx, n.reads[owner].Value); err != nil {
			m.o.Logger.Warn("a GitHub token of a cloud node ends by itself", "node", rec.Node.ID, "at", n.reads[owner].ExpiresAt, "error", err)
		}
	}
	n.reads, n.readFor, n.readSet = nil, "", ""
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
