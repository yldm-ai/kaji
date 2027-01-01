//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/google/go-github/v94/github"
	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Release publishes each build as the next official release of Kaji, with the files that backend-release.yml gives one. It is a canary first: a prerelease, which no updater, installer or website takes for the latest release. Promote makes it a release.
type Release struct {
	*gitHub
	// key is nil when the releases are not signed. Daemons then do not update themselves to them.
	key    *backendrelease.SigningKey
	source Source
}

// Bind makes the builds of source releases, and lets the target take the scripts of the release workflow from it.
func (t *Release) Bind(source *Source) {
	source.Release, source.Key = true, t.key
	t.source = *source
}

// releaseMark starts the notes of a release from a rollout. Only drafts that have it are ever removed.
const releaseMark = "Built and tested by `kaji rollout`"

// Signed reports whether daemons update themselves to the releases.
func (t *Release) Signed() bool { return t.key != nil }

// Environ returns env with the key that newRelease took out of the environment, if there is one. It is only for this program again, which needs the key to go on.
func (t *Release) Environ(env []string) []string {
	if t.key == nil {
		return env
	}
	return t.key.Environ(env)
}

// isOfficial reports whether source is the repository whose releases are those of Kaji.
func isOfficial(source string) bool {
	repo, err := repository.Parse(source)
	return err == nil && strings.EqualFold(repo.Host+"/"+repo.Owner+"/"+repo.Name, gitHubHost+"/"+backendrelease.Repository)
}

// newRelease returns the target for the repository source. Without needKey the releases are signed only when there is a key.
func newRelease(source string, needKey bool) (*Release, error) {
	if !isOfficial(source) {
		return nil, fmt.Errorf("daemons update themselves only from the releases of %s, so the rollout target release has to follow that repository and not %s", backendrelease.Repository, source)
	}
	if !slices.Contains(protocol.RolloutPlatforms, hostPlatform) {
		return nil, errors.New("a release of Kaji needs a Mac or a Linux computer, which tries out the build")
	}
	for _, tool := range []string{"bash", "curl", "gh"} {
		if _, err := exec.LookPath(tool); err != nil {
			return nil, fmt.Errorf("a release of Kaji needs %s: %w", tool, err)
		}
	}
	gh, err := newGitHub(protocol.RolloutGitHubConfig{}, source)
	if err != nil {
		return nil, err
	}
	secret := os.Getenv(backendrelease.KeyVariable)
	if secret == "" && !needKey {
		return &Release{gitHub: gh}, nil
	}
	if secret == "" {
		return nil, fmt.Errorf("the rollout target release needs the key that signs releases: set %s to it", backendrelease.KeyVariable)
	}
	// The builds, and what they start, have no business with it.
	if err := os.Unsetenv(backendrelease.KeyVariable); err != nil {
		return nil, err
	}
	key, err := backendrelease.ParseSigningKey(secret, backendrelease.PublicKey)
	if err != nil {
		return nil, err
	}
	return &Release{gitHub: gh, key: &key}, nil
}

// ReleaseChannels returns the channels of Kaji for versions that are published already. It signs nothing, so it needs no key.
func ReleaseChannels() (*Release, error) {
	return newRelease("https://"+gitHubHost+"/"+backendrelease.Repository, false)
}

// Channels finds a published canary and makes it a release.
type Channels interface {
	Canary(ctx context.Context, version string) (Build, error)
	Promote(ctx context.Context, b Build) error
}

// PromoteCanary tries the published canary of version with accept and makes it a release when it passed. It reports the end with tell, like a rollout does.
func PromoteCanary(ctx context.Context, t Channels, version string, accept func(context.Context, Build, func(Acceptance)) Acceptance, log func(string, ...any), tell func(string, protocol.HookRollout)) (Acceptance, error) {
	b, err := t.Canary(ctx, version)
	if err != nil {
		return Acceptance{}, err
	}
	ev := protocol.HookRollout{Repository: backendrelease.Repository, Commit: b.Commit, Version: version, URL: "https://" + gitHubHost + "/" + backendrelease.Repository + "/releases/tag/" + b.releaseTag()}
	seen := 0
	a := accept(ctx, b, func(a Acceptance) {
		lines := a.Lines()
		for _, line := range lines[min(seen, len(lines)):] {
			log("%s", line)
		}
		seen = len(lines)
	})
	if err = ctx.Err(); err != nil {
		return a, err
	}
	if !a.Accepts(version) {
		err = errors.New("the canary was not accepted: " + a.Failure())
	} else if err = t.Promote(ctx, b); err != nil {
		err = fmt.Errorf("the canary was accepted, but could not become a release: %w", err)
	}
	if err != nil {
		ev.Error = err.Error()
		tell(protocol.HookRolloutFailed, ev)
		return a, err
	}
	tell(protocol.HookReleasePublished, ev)
	return a, nil
}

func (b Build) releaseTag() string { return "v" + b.Version }

func (t *Release) Complete(ctx context.Context, b Build) (Build, error) {
	return t.source.complete(ctx, b)
}

func (t *Release) Upload(ctx context.Context, b Build) error {
	_, err := t.publish(ctx, b)
	return err
}

func (t *Release) Link(ctx context.Context, b Build, platform string) (string, error) {
	rel, err := t.publish(ctx, b)
	if err != nil {
		return "", err
	}
	return t.link(ctx, rel, platform)
}

// PublishedLink returns a signed download URL if b's release is already uploaded on GitHub, or "" without uploading when it is not published yet.
func (t *Release) PublishedLink(ctx context.Context, b Build, platform string) (string, error) {
	rel, err := t.find(ctx, b.releaseTag(), b)
	if err != nil || rel == nil || rel.Draft {
		return "", err
	}
	return t.link(ctx, rel, platform)
}

// Prune removes the drafts of older versions whose upload broke off. One that is still to be published gets a new one when its turn comes. It keeps every release: other computers may run it, and its tag numbers the next one.
func (t *Release) Prune(ctx context.Context, b Build) error {
	return t.removeDrafts(ctx, func(tag string) bool {
		return backendrelease.Version(tag) != "" && backendrelease.Newer(b.Version, strings.TrimPrefix(tag, "v"))
	})
}

// removeDrafts removes what interrupted uploads of rollouts left behind for the tags that match. It never touches a release, or a draft that something else made.
func (t *Release) removeDrafts(ctx context.Context, match func(tag string) bool) error {
	var failed error
	for old, err := range t.client.Repositories.ListReleasesIter(ctx, t.owner, t.repo, &github.ListOptions{PerPage: 100}) {
		if err != nil {
			return errors.Join(failed, err)
		}
		if old.Draft && strings.HasPrefix(old.GetBody(), releaseMark) && match(old.TagName) {
			failed = errors.Join(failed, t.remove(ctx, old))
		}
	}
	return failed
}

// Canary returns the build of version as it is in the canary channel, whoever published it. Its files are only at GitHub.
func (t *Release) Canary(ctx context.Context, version string) (Build, error) {
	b := Build{Version: version, Binaries: map[string]devrelease.PlatformBinary{}}
	if backendrelease.Version(b.releaseTag()) == "" {
		return b, fmt.Errorf("%q is not the version of a release, such as 0.2.4.112", version)
	}
	rel, resp, err := t.client.Repositories.GetReleaseByTag(ctx, t.owner, t.repo, b.releaseTag())
	switch {
	case resp != nil && resp.StatusCode == http.StatusNotFound:
		return b, fmt.Errorf("%s is not published", b.releaseTag())
	case err != nil:
		return b, err
	case !rel.GetPrerelease():
		return b, fmt.Errorf("%s is a release already", b.releaseTag())
	}
	if !slices.ContainsFunc(rel.Assets, func(a *github.ReleaseAsset) bool {
		return a.GetName() == backendrelease.Index && a.GetState() == "uploaded"
	}) {
		return b, fmt.Errorf("%s is not signed, so no daemon could update itself to it", b.releaseTag())
	}
	for _, platform := range protocol.RolloutPlatforms {
		a := asset(rel, platform)
		sum, ok := strings.CutPrefix(a.GetDigest(), "sha256:")
		if a == nil || !ok {
			return b, fmt.Errorf("%s has no complete command for %s", b.releaseTag(), platform)
		}
		b.Binaries[platform] = devrelease.PlatformBinary{SHA256: sum, Size: int64(a.GetSize())}
	}
	key, err := updatekey.ParsePublic(backendrelease.PublicKey)
	if err != nil {
		return b, err
	}
	if signed, err := backendrelease.Check(ctx, key, version); err != nil {
		return b, fmt.Errorf("the signature of %s: %w", b.releaseTag(), err)
	} else if signed.SHA256 != b.Binaries[hostPlatform].SHA256 {
		return b, fmt.Errorf("the command of %s for %s is not the one that was signed", b.releaseTag(), hostPlatform)
	}
	if b.Commit, _, err = t.client.Repositories.GetCommitSHA1(ctx, t.owner, t.repo, b.releaseTag(), ""); err != nil {
		return b, fmt.Errorf("find the commit of %s: %w", b.releaseTag(), err)
	}
	return b, nil
}

// publish returns the release of b and creates it as a prerelease when it is not there.
func (t *Release) publish(ctx context.Context, b Build) (*github.RepositoryRelease, error) {
	rel, err := t.find(ctx, b.releaseTag(), b)
	if rel != nil || err != nil {
		return rel, err
	}
	// A tag comes with the release here. One without it belongs to the release workflow, which tags first and uploads later, or to another computer.
	switch _, resp, err := t.client.Git.GetRef(ctx, t.owner, t.repo, "tags/"+b.releaseTag()); {
	case err == nil:
		return nil, fmt.Errorf("%s was tagged elsewhere, by the release workflow for example", b.releaseTag())
	case resp == nil || resp.StatusCode != http.StatusNotFound:
		return nil, err
	}
	if err := t.removeDrafts(ctx, func(tag string) bool { return tag == b.releaseTag() }); err != nil {
		return nil, err
	}

	dir, err := os.MkdirTemp(filepath.Dir(b.Binaries[hostPlatform].Path), ".carried-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	carried, err := t.carry(ctx, b, dir)
	if err != nil {
		return nil, err
	}
	files := map[string]string{}
	if b.Index != "" {
		files[backendrelease.Index] = b.Index
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		files[e.Name()] = filepath.Join(dir, e.Name())
	}
	for platform, bin := range b.Binaries {
		files[fileName(platform)] = bin.Path
	}
	notes := releaseMark + " on a developer's computer. The commands for macOS are not signed with a Developer ID."
	if b.Index == "" {
		notes += " This release is not signed for automatic updates, so daemons do not update themselves to it."
	}
	if carried != "" {
		notes += " These desktop installers are of an earlier version, as this release did not build them: " + strings.ReplaceAll(carried, "\n", ", ") + "."
	}
	if err := t.create(ctx, github.CreateReleaseRequest{
		TagName: b.releaseTag(), TargetCommitish: &b.Commit, Name: new(b.releaseTag() + " · " + time.Now().UTC().Format(time.DateOnly)), Body: &notes,
		Draft: new(true), Prerelease: new(true), MakeLatest: new("false"), GenerateReleaseNotes: new(true),
	}, files); err != nil {
		return nil, err
	}
	if rel, err = t.find(ctx, b.releaseTag(), b); err == nil && rel == nil {
		err = errIncomplete
	}
	return rel, err
}

// carry copies the desktop files of the latest release to dir, because each release has to hold them, and returns their versions. They seldom change, and GitHub can take many minutes to send a big file that was uploaded only just now, so a copy stays here.
func (t *Release) carry(ctx context.Context, b Build, dir string) (string, error) {
	return script(ctx, t.source.repo(), b.Commit, "carry-desktop.sh", []string{"GITHUB_REPOSITORY=" + t.owner + "/" + t.repo, "CARRY_CACHE=" + filepath.Join(t.source.Dir, "carried")}, "", dir)
}

// Promote turns the prerelease of b into a full release. It becomes the latest one, to which daemons update themselves, unless a newer one is out already.
func (t *Release) Promote(ctx context.Context, b Build) error {
	rel, err := t.find(ctx, b.releaseTag(), b)
	if err != nil {
		return err
	}
	if rel == nil {
		return fmt.Errorf("%s is not there any more or has other files", b.releaseTag())
	}
	latest := "true"
	switch newest, resp, err := t.client.Repositories.GetLatestRelease(ctx, t.owner, t.repo); {
	case resp != nil && resp.StatusCode == http.StatusNotFound:
	case err != nil:
		return err
	case backendrelease.Newer(strings.TrimPrefix(newest.TagName, "v"), b.Version):
		latest = "false"
	}
	_, _, err = t.client.Repositories.UpdateRelease(ctx, t.owner, t.repo, rel.ID, github.UpdateReleaseRequest{Prerelease: new(false), MakeLatest: &latest})
	return err
}
