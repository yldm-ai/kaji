//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/google/go-github/v94/github"
	gitrepo "github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/sync/errgroup"
)

// gitHub keeps each build in a prerelease of its own, in a repository that does not have the releases of Kaji (see Release for the one that has). Its tag does not start with "v", and it is never the latest release, so neither the release workflows nor any updater takes it for an official release.
type gitHub struct {
	client      *github.Client
	owner, repo string
	// tagCommit is set when the repository has the commits that are built, so that the tags can point to them.
	tagCommit bool
	// pause is the wait before something is sent again that GitHub did not take.
	pause time.Duration
}

const gitHubHost = "github.com"

// gitHubTransport notices a lost connection. All calls share one, and while the files go up over others it can be lost without a word. A call over it then waited 4 minutes for the TCP of the system to give up.
func gitHubTransport(quiet, answer time.Duration) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: quiet, PingTimeout: answer}
	return t
}

func newGitHub(c protocol.RolloutGitHubConfig, source string) (*gitHub, error) {
	origin, originErr := repository.Parse(source)
	repo := origin
	if c.Repo != "" {
		var err error
		if repo, err = repository.ParseWithHost(c.Repo, gitHubHost); err != nil {
			return nil, fmt.Errorf("rollout.github.repo must be owner/name: %w", err)
		}
	} else if originErr != nil || origin.Host != gitHubHost {
		return nil, fmt.Errorf("%s is not a GitHub repository: set rollout.github.repo with `kaji daemon config set` to the one whose releases get the builds", source)
	}
	if repo.Host != gitHubHost {
		return nil, errors.New("rollout.github.repo must be a repository on github.com")
	}
	token := gitrepo.GitHubCLIToken(gitHubHost)
	if token == "" {
		return nil, errors.New("no GitHub credentials: run `gh auth login`, or set GH_TOKEN to a token that may write the contents of " + repo.Owner + "/" + repo.Name)
	}
	client, err := github.NewClient(github.WithAuthToken(token), github.WithTransport(gitHubTransport(15*time.Second, 30*time.Second)), github.WithEnvProxy())
	if err != nil {
		return nil, err
	}
	same := originErr == nil && strings.EqualFold(origin.Host+"/"+origin.Owner+"/"+origin.Name, repo.Host+"/"+repo.Owner+"/"+repo.Name)
	return &gitHub{client: client, owner: repo.Owner, repo: repo.Name, tagCommit: same, pause: 5 * time.Second}, nil
}

func (t *gitHub) String() string { return "the GitHub releases of " + t.owner + "/" + t.repo }

func tagOf(b Build) string { return targetName + "-" + b.uploadID() }

// find returns the published release of b with the given tag, or nil when it is not there with all its files.
func (t *gitHub) find(ctx context.Context, tag string, b Build) (*github.RepositoryRelease, error) {
	rel, resp, err := t.client.Repositories.GetReleaseByTag(ctx, t.owner, t.repo, tag)
	if resp != nil && resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for platform, bin := range b.Binaries {
		if a := asset(rel, platform); a == nil || int64(a.GetSize()) != bin.Size || a.GetDigest() != "" && a.GetDigest() != "sha256:"+bin.SHA256 {
			return nil, nil
		}
	}
	return rel, nil
}

func asset(rel *github.RepositoryRelease, platform string) *github.ReleaseAsset {
	want := fileName(platform)
	for _, a := range rel.Assets {
		if a.GetName() == want && a.GetState() == "uploaded" {
			return a
		}
	}
	return nil
}

func (t *gitHub) Upload(ctx context.Context, b Build) error {
	_, err := t.publish(ctx, b)
	return err
}

// publish returns the release of b and creates it when it is not there. It stays a draft until it has all files, so nobody sees a part of it.
func (t *gitHub) publish(ctx context.Context, b Build) (*github.RepositoryRelease, error) {
	tag := tagOf(b)
	rel, err := t.find(ctx, tag, b)
	if rel != nil || err != nil {
		return rel, err
	}
	// What an interrupted upload left behind.
	left, err := t.releases(ctx)
	if err != nil {
		return nil, err
	}
	for _, old := range left {
		if old.TagName == tag {
			if err := t.remove(ctx, old); err != nil {
				return nil, err
			}
		}
	}

	platforms := slices.Sorted(maps.Keys(b.Binaries))
	notes := &strings.Builder{}
	fmt.Fprintf(notes, "The `kaji` command built by `kaji rollout` from %s. This is a development build and not a release of Kaji.\n\nSHA-256:\n\n```\n", b.Commit)
	for _, platform := range platforms {
		fmt.Fprintf(notes, "%s  %s\n", b.Binaries[platform].SHA256, fileName(platform))
	}
	notes.WriteString("```\n")
	req := github.CreateReleaseRequest{TagName: tag, Name: new("Rollout " + b.Version), Body: new(notes.String()), Draft: new(true), Prerelease: new(true), MakeLatest: new("false")}
	if t.tagCommit {
		req.TargetCommitish = &b.Commit
	}
	files := map[string]string{}
	for platform, bin := range b.Binaries {
		files[fileName(platform)] = bin.Path
	}
	if err := t.create(ctx, req, files); err != nil {
		return nil, err
	}
	if rel, err = t.find(ctx, tag, b); err == nil && rel == nil {
		err = errIncomplete
	}
	return rel, err
}

var errIncomplete = errors.New("the release is not complete after the upload")

// uploadsAtOnce is how many files of a release are sent beside each other. One after the other, the 1.5 GB of a release took up to 10 minutes, as long as the next rollout.
const uploadsAtOnce = 4

// create makes the draft req, uploads files to it by name and publishes it as a prerelease.
func (t *gitHub) create(ctx context.Context, req github.CreateReleaseRequest, files map[string]string) error {
	draft, _, err := t.client.Repositories.CreateRelease(ctx, t.owner, t.repo, req)
	if err != nil {
		return err
	}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(uploadsAtOnce)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		g.Go(func() error {
			if err := t.attach(gctx, draft.ID, files[name], name); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return err
	}
	return t.update(ctx, draft.ID, github.UpdateReleaseRequest{Draft: new(false), Prerelease: new(true), MakeLatest: new("false")})
}

// update changes a release, and does so again when that may help: otherwise one lost connection costs all files of the release, which then go up again.
func (t *gitHub) update(ctx context.Context, release int64, req github.UpdateReleaseRequest) error {
	_, err := backoff.Retry(ctx, func() (struct{}, error) {
		_, _, err := t.client.Repositories.UpdateRelease(ctx, t.owner, t.repo, release, req)
		return struct{}{}, permanentUnlessPassing(err)
	}, backoff.WithBackOff(backoff.NewConstantBackOff(t.pause)), backoff.WithMaxTries(4), backoff.WithMaxElapsedTime(0))
	return backoff.LastError(err)
}

// permanentUnlessPassing marks err as not worth another try, unless it is a fault of GitHub or a lost connection.
func permanentUnlessPassing(err error) error {
	if fault, ok := errors.AsType[*github.ErrorResponse](err); ok && fault.Response.StatusCode >= http.StatusInternalServerError {
		return err
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		return err
	}
	return backoff.Permanent(err)
}

// attach uploads one file and tries a second time when GitHub has a fault, as it does now and then, or the connection is lost. Without that, one bad moment costs the files that are there already.
func (t *gitHub) attach(ctx context.Context, release int64, path, name string) error {
	again := false
	_, err := backoff.Retry(ctx, func() (struct{}, error) {
		if again {
			if err := t.detach(ctx, release, name); err != nil {
				return struct{}{}, err
			}
		}
		again = true
		return struct{}{}, permanentUnlessPassing(t.send(ctx, release, path, name))
	}, backoff.WithBackOff(backoff.NewConstantBackOff(t.pause)), backoff.WithMaxTries(2), backoff.WithMaxElapsedTime(0))
	return backoff.LastError(err)
}

// detach removes the unfinished file that a failed upload can leave in a release, because its name is taken as long as it is there.
func (t *gitHub) detach(ctx context.Context, release int64, name string) error {
	for a, err := range t.client.Repositories.ListReleaseAssetsIter(ctx, t.owner, t.repo, release, &github.ListOptions{PerPage: 100}) {
		if err != nil {
			return err
		}
		if a.GetName() == name {
			_, err := t.client.Repositories.DeleteReleaseAsset(ctx, t.owner, t.repo, a.GetID())
			return err
		}
	}
	return nil
}

func (t *gitHub) send(ctx context.Context, release int64, path, name string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, _, err = t.client.Repositories.UploadReleaseAsset(ctx, t.owner, t.repo, release, &github.UploadOptions{Name: name, MediaType: "application/octet-stream"}, f)
	return err
}

// Link returns the address to which GitHub redirects a download. It is signed, so nodes can also download from a private repository.
func (t *gitHub) Link(ctx context.Context, b Build, platform string) (string, error) {
	// Someone may have deleted the release since the upload.
	rel, err := t.publish(ctx, b)
	if err != nil {
		return "", fmt.Errorf("upload to %s: %w", t, err)
	}
	return t.link(ctx, rel, platform)
}

func (t *gitHub) link(ctx context.Context, rel *github.RepositoryRelease, platform string) (string, error) {
	a := asset(rel, platform)
	if a == nil {
		return "", errors.New("no build for " + platform)
	}
	body, address, err := t.client.Repositories.DownloadReleaseAsset(ctx, t.owner, t.repo, a.GetID(), nil)
	if body != nil {
		body.Close()
	}
	if err == nil && address == "" {
		err = errors.New("GitHub returned no download address")
	}
	return address, err
}

// releases returns the releases that rollouts made, drafts included.
func (t *gitHub) releases(ctx context.Context) ([]*github.RepositoryRelease, error) {
	var ours []*github.RepositoryRelease
	for rel, err := range t.client.Repositories.ListReleasesIter(ctx, t.owner, t.repo, &github.ListOptions{PerPage: 100}) {
		if err != nil {
			return nil, err
		}
		if id, ok := strings.CutPrefix(rel.TagName, targetName+"-"); ok && rel.Prerelease && isUploadID(id) {
			ours = append(ours, rel)
		}
	}
	return ours, nil
}

func (t *gitHub) remove(ctx context.Context, rel *github.RepositoryRelease) error {
	if _, err := t.client.Repositories.DeleteRelease(ctx, t.owner, t.repo, rel.ID); err != nil {
		return err
	}
	if rel.Draft {
		// A draft has no tag yet.
		return nil
	}
	_, err := t.client.Git.DeleteRef(ctx, t.owner, t.repo, "tags/"+rel.TagName)
	return err
}

func (t *gitHub) Prune(ctx context.Context, b Build) error {
	ours, err := t.releases(ctx)
	if err != nil {
		return err
	}
	all := make([]upload, 0, len(ours))
	for _, rel := range ours {
		at := rel.CreatedAt.Time
		if rel.PublishedAt != nil {
			at = rel.PublishedAt.Time
		}
		all = append(all, upload{id: strings.TrimPrefix(rel.TagName, targetName+"-"), at: at})
	}
	old := outdated(all, b.uploadID())
	if len(old) == 0 {
		return nil
	}
	stale := make(map[string]struct{}, len(old))
	for _, u := range old {
		stale[u.id] = struct{}{}
	}
	for _, rel := range ours {
		id := strings.TrimPrefix(rel.TagName, targetName+"-")
		if _, ok := stale[id]; ok {
			if err := t.remove(ctx, rel); err != nil {
				return err
			}
		}
	}
	return nil
}
