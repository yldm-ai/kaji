//go:build unix && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// testKey returns a new secret key and the signing key made of it.
func testKey(t *testing.T) (string, backendrelease.SigningKey) {
	t.Helper()
	secret, err := updatekey.Generate(updatekey.Ed25519)
	if err != nil {
		t.Fatal(err)
	}
	key, err := backendrelease.ParseSigningKey(secret.String(), secret.Public().String())
	if err != nil {
		t.Fatal(err)
	}
	return secret.String(), key
}

func TestReleaseTargetNeedsTheKeyOfInstalledDaemons(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GH_TOKEN", "gh-token")
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	other, _ := testKey(t)
	for key, want := range map[string]string{"": "set NSGO_UPDATES_KEY", other: "installed daemons trust", "hunter2": "NSGO_UPDATES_KEY"} {
		t.Setenv(backendrelease.KeyVariable, key)
		_, err := NewTarget(t.Context(), protocol.RolloutConfig{Target: "release"}, "git@github.com:yldm-ai/kaji.git")
		if err == nil || !strings.Contains(err.Error(), want) || key != "" && strings.Contains(err.Error(), key) {
			t.Errorf("error %v, want %q", err, want)
		}
		if key != "" && os.Getenv(backendrelease.KeyVariable) != "" {
			t.Error("the builds inherit the key")
		}
	}
}

// `github` publishes releases of Kaji, and nothing but Kaji's own repository gets them.
func TestGitHubTargetPublishesReleasesOfKaji(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GH_TOKEN", "gh-token")
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv(backendrelease.KeyVariable, "")
	const kaji = "git@github.com:yldm-ai/kaji.git"
	for _, c := range []struct {
		source, repo string
		release      bool
	}{
		{kaji, "", true},
		{kaji, "YLDM-ai/kaji", true},
		{kaji, "me/builds", false},
		{"https://github.com/me/kaji", "", false},
		{"https://github.com/me/kaji", "yldm-ai/kaji", false},
	} {
		target, err := NewTarget(t.Context(), protocol.RolloutConfig{Target: "github", GitHub: protocol.RolloutGitHubConfig{Repo: c.repo}}, c.source)
		if err != nil {
			t.Fatal(err)
		}
		release, ok := target.(*Release)
		if ok != c.release {
			t.Errorf("%+v: got %T", c, target)
		}
		if !ok {
			continue
		}
		var source Source
		if release.Bind(&source); release.Signed() || !source.Release || source.Key != nil {
			t.Errorf("%+v: signed without a key, source %+v", c, source)
		}
	}
	// A wrong key is a mistake and not a wish for an unsigned release.
	other, _ := testKey(t)
	t.Setenv(backendrelease.KeyVariable, other)
	if _, err := NewTarget(t.Context(), protocol.RolloutConfig{Target: "github"}, kaji); err == nil || !strings.Contains(err.Error(), "installed daemons trust") {
		t.Fatalf("error %v", err)
	}
}

// releaseTarget returns a Release for s whose latest release holds the desktop files, also those for Windows that releases had once, with a stand-in for gh that lists them.
func releaseTarget(t *testing.T, s *releases) (*Release, string) {
	t.Helper()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.url = srv.URL
	base := srv.URL + "/"
	client, err := github.NewClient(github.WithAuthToken("gh-token"), github.WithURLs(&base, &base))
	if err != nil {
		t.Fatal(err)
	}
	origin, run := newOrigin(t)
	carry, err := os.ReadFile("../../../../.github/scripts/carry-desktop.sh")
	if err != nil {
		t.Fatal(err)
	}
	scripts, bin := filepath.Join(origin, ".github", "scripts"), t.TempDir()
	gh := `#!/bin/sh
[ "$GITHUB_REPOSITORY" = o/r ] || exit 1
case "$2" in --paginate) echo 0.2.0.7; exit ;; repos/o/r/releases/tags/v0.2.0.7) ;; *) exit 1 ;; esac
cd "$(dirname "$0")" && echo desktop > desktop
printf 'targets:\n  linux_x64:\n    - url: kaji-0.2.0.7-linux-x64.deb\n      sha256: "e1eb72e080d8498fb7988921455ab4e66cc25cefd4b1a802446ed9e798e18b8b"\n' > list
echo "nsgo-update.yaml file://$PWD/list 03611f6f7215ab51e2843f19b113c2b20b1bb5d2908639fd114bab23148d1f37"
for f in kaji-0.2.0.7-linux-x64.deb kaji-0.2.0.7-linux-x64.AppImage kaji-0.2.0.7-macos-arm64.dmg appcast-macos_arm64.xml install.sh kaji-0.2.0.8-windows-x64-setup.exe appcast-windows_x64.xml install.ps1 kaji-cli-windows-amd64.exe; do echo "$f file://$PWD/desktop e1eb72e080d8498fb7988921455ab4e66cc25cefd4b1a802446ed9e798e18b8b"; done
`
	if err := errors.Join(os.MkdirAll(scripts, 0o755), os.WriteFile(filepath.Join(scripts, "carry-desktop.sh"), carry, 0o644), os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o700)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	run("add", ".")
	run("commit", "--quiet", "-m", "three")
	source := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts")}
	head, err := source.Head(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := source.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	target := &Release{gitHub: &gitHub{client: client, owner: "o", repo: "r", tagCommit: true}}
	_, key := testKey(t)
	target.key = &key
	target.Bind(&source)
	if source.Key == nil || !source.Release {
		t.Fatal("the source builds no releases")
	}
	return target, head
}

func releaseBuild(t *testing.T, commit, version string) Build {
	t.Helper()
	b := testBuild(t, commit)
	b.Version = version
	b.Index = filepath.Join(t.TempDir(), backendrelease.Index)
	if err := os.WriteFile(b.Index, []byte("signed"), 0o600); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRelease(t *testing.T) {
	s := &releases{files: map[int64][]byte{}, next: 100, latest: "v0.2.0.170", tags: []string{"v0.2.0.170"}, list: []*github.RepositoryRelease{
		{ID: 1, TagName: "v0.2.0.170"},
		{ID: 2, TagName: "v0.2.0.171", Draft: true, Body: new("written by hand")},
	}}
	target, head := releaseTarget(t, s)
	b := releaseBuild(t, head, "0.2.0.171")

	// An upload that breaks off is visible to nobody. The next one starts over and leaves alone what is not its own.
	s.failOn = backendrelease.Index
	if err := target.Upload(t.Context(), b); err == nil || !strings.Contains(err.Error(), s.failOn) {
		t.Fatalf("error %v", err)
	}
	s.failOn = ""
	for range 2 {
		if err := errors.Join(target.Upload(t.Context(), b), target.Prune(t.Context(), b)); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := s.names(), []string{"v0.2.0.170", "v0.2.0.171", "v0.2.0.171"}; !slices.Equal(got, want) {
		t.Fatalf("releases %v, want %v", got, want)
	}
	if want := "draft=true prerelease=true latest=false " + head; s.seen[len(s.seen)-1] != want {
		t.Fatalf("created %q, want %q", s.seen, want)
	}
	rel := s.list[2]
	var names []string
	for _, a := range rel.Assets {
		names = append(names, a.GetName())
	}
	slices.Sort(names)
	want := []string{"appcast-macos_arm64.xml", "install.sh", "kaji-0.2.0.7-linux-x64.AppImage", "kaji-0.2.0.7-linux-x64.deb", "kaji-0.2.0.7-macos-arm64.dmg", "kaji-backend.yaml", "kaji-cli-darwin-amd64", "kaji-cli-darwin-arm64", "kaji-cli-linux-amd64", "kaji-cli-linux-arm64", "nsgo-update.yaml"}
	if !slices.Equal(names, want) {
		t.Fatalf("files %v, want %v", names, want)
	}
	if !strings.Contains(rel.GetBody(), "macOS 0.2.0.7, Linux 0.2.0.7.") {
		t.Fatalf("notes %q", rel.GetBody())
	}
	if out, err := download(t, target, b); err != nil || !strings.HasSuffix(out, "linux/amd64 apply\n") {
		t.Fatalf("%q, %v", out, err)
	}

	// Only the promotion shows it to updaters.
	if !rel.Prerelease || s.latest != "v0.2.0.170" {
		t.Fatalf("%+v is out before the nodes ran it, latest %s", rel, s.latest)
	}
	if err := target.Promote(t.Context(), b); err != nil || rel.Prerelease || s.latest != "v0.2.0.171" {
		t.Fatalf("%v, %+v, latest %s", err, rel, s.latest)
	}

	// A newer release stays the latest one.
	s.list = append(s.list, &github.RepositoryRelease{ID: 3, TagName: "v0.2.0.180"})
	s.latest = "v0.2.0.180"
	if err := target.Promote(t.Context(), b); err != nil || s.latest != "v0.2.0.180" {
		t.Fatalf("%v, latest %s", err, s.latest)
	}

	// The release workflow tags first and uploads later.
	s.tags = append(s.tags, "v0.2.0.181")
	taken := releaseBuild(t, head, "0.2.0.181")
	if err := target.Upload(t.Context(), taken); err == nil || !strings.Contains(err.Error(), "tagged elsewhere") {
		t.Fatalf("error %v", err)
	}
	if err := target.Promote(t.Context(), taken); err == nil {
		t.Fatal("promoted a release that is not there")
	}
}

// TestAReplacedUploadIsRemoved covers the draft that stays when the upload of a version broke off and the next version came before it was repeated.
func TestAReplacedUploadIsRemoved(t *testing.T) {
	mark := new(releaseMark + " on a developer's computer.")
	s := &releases{files: map[int64][]byte{}, next: 100, latest: "v0.2.0.170", list: []*github.RepositoryRelease{
		{ID: 1, TagName: "v0.2.0.170", Body: mark},
		{ID: 2, TagName: "v0.2.0.99", Draft: true, Body: mark},
		{ID: 3, TagName: "v0.2.0.150", Draft: true, Body: new("written by hand")},
		{ID: 4, TagName: "v0.2.0.151", Draft: true, Body: new("Not " + releaseMark)},
		{ID: 5, TagName: "v0.2.0.160", Prerelease: true, Body: mark},
		{ID: 6, TagName: "v0.2.0.171", Draft: true, Body: new("written by hand")},
		{ID: 7, TagName: "v0.2.0.180", Draft: true, Body: mark},
		{ID: 8, TagName: "nightly", Draft: true, Body: mark},
	}}
	target, head := releaseTarget(t, s)
	broken, b := releaseBuild(t, head, "0.2.0.161"), releaseBuild(t, head, "0.2.0.171")
	s.failOn = backendrelease.Index
	if err := target.Upload(t.Context(), broken); err == nil {
		t.Fatal("the upload did not break off")
	}
	s.failOn = ""
	before := s.names()
	if before[len(before)-1] != "v0.2.0.161" {
		t.Fatalf("no draft is left of the upload that broke off: %v", before)
	}

	dir := t.TempDir()
	var log strings.Builder
	publish := func() {
		p := &publisher{dir: dir, target: target, promoter: target, cur: &Publication{Build: b}, published: func(context.Context, Publication) {}, log: func(format string, args ...any) { fmt.Fprintf(&log, format+"\n", args...) }}
		p.publish(t.Context())
		if pub := publication(t, dir); pub.Released == nil || pub.Error != "" || s.latest != "v0.2.0.171" {
			t.Fatalf("publication %+v, latest %s, log %s", pub, s.latest, &log)
		}
	}
	// A draft that cannot be removed does not hold back the release or the removal of the others.
	s.keep = "v0.2.0.99"
	kept := append(before[:len(before)-1:len(before)-1], "v0.2.0.171")
	if publish(); !slices.Equal(s.names(), kept) || !strings.Contains(log.String(), "could not be removed") {
		t.Fatalf("releases %v, want %v, log %s", s.names(), kept, &log)
	}
	s.keep = ""
	publish()
	want := []string{"v0.2.0.170", "v0.2.0.150", "v0.2.0.151", "v0.2.0.160", "v0.2.0.171", "v0.2.0.180", "nightly", "v0.2.0.171"}
	if got := s.names(); !slices.Equal(got, want) {
		t.Fatalf("releases %v, want %v", got, want)
	}
}

func TestAFileIsSentAgainAfterAFault(t *testing.T) {
	s := &releases{files: map[int64][]byte{}, next: 100, latest: "v0.2.0.170", list: []*github.RepositoryRelease{{ID: 1, TagName: "v0.2.0.170"}}}
	target, head := releaseTarget(t, s)
	b := releaseBuild(t, head, "0.2.0.171")
	s.failOn, s.faults = "kaji-cli-linux-arm64", 1
	if err := target.Upload(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	if len(s.seen) != 1 || len(s.list) != 2 || asset(s.list[1], "linux/arm64") == nil {
		t.Fatalf("drafts %v, releases %v, files %v", s.seen, s.names(), s.list[1].Assets)
	}
	// A second fault in a row ends the upload.
	s.failOn, s.faults = "kaji-cli-linux-arm64", 2
	if err := target.Upload(t.Context(), releaseBuild(t, head, "0.2.0.172")); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("error %v", err)
	}
}

func TestUnsignedReleaseBecomesTheLatest(t *testing.T) {
	s := &releases{files: map[int64][]byte{}, next: 100, latest: "v0.2.0.170", list: []*github.RepositoryRelease{{ID: 1, TagName: "v0.2.0.170"}}}
	target, head := releaseTarget(t, s)
	target.key = nil
	b := releaseBuild(t, head, "0.2.0.171")
	b.Index = ""
	if err := errors.Join(target.Upload(t.Context(), b), target.Promote(t.Context(), b)); err != nil {
		t.Fatal(err)
	}
	rel := s.list[1]
	if rel.TagName != "v0.2.0.171" || rel.Draft || rel.Prerelease || s.latest != rel.TagName {
		t.Fatalf("%+v, latest %s", rel, s.latest)
	}
	if !strings.Contains(rel.GetBody(), "not signed for automatic updates") {
		t.Fatalf("notes %q", rel.GetBody())
	}
	if len(rel.Assets) != len(protocol.RolloutPlatforms)+6 || slices.ContainsFunc(rel.Assets, func(a *github.ReleaseAsset) bool { return a.GetName() == backendrelease.Index }) {
		t.Fatalf("files %v", rel.Assets)
	}
}

// TestSignedIndexIsAccepted signs with the NSGo command that a release build uses.
func TestSignedIndexIsAccepted(t *testing.T) {
	tool := filepath.Join(t.TempDir(), "nsgo")
	if out, err := exec.Command("go", "build", "-o", tool, "github.com/nsgo-dev/nsgo/cmd/nsgo").CombinedOutput(); err != nil {
		t.Skipf("the NSGo command does not build here: %v\n%s", err, out)
	}
	_, key := testKey(t)
	b := releaseBuild(t, commit(0), "0.2.0.171")
	b.Index = filepath.Join(t.TempDir(), backendrelease.Index)
	// BuildPlatforms gives the binaries the same name in different folders.
	for platform, bin := range b.Binaries {
		path := filepath.Join(filepath.Dir(b.Index), strings.ReplaceAll(platform, "/", "-"), "kaji-cli")
		if err := errors.Join(os.Mkdir(filepath.Dir(path), 0o700), os.Rename(bin.Path, path)); err != nil {
			t.Fatal(err)
		}
		bin.Path = path
		b.Binaries[platform] = bin
	}
	if err := b.sign(t.Context(), tool, key, protocol.ProtocolVersion); err != nil {
		t.Fatal(err)
	}
	index, err := os.ReadFile(b.Index)
	if err != nil {
		t.Fatal(err)
	}
	for platform, bin := range b.Binaries {
		if name := fileName(platform); filepath.Base(bin.Path) != name || !strings.Contains(string(index), name) {
			t.Errorf("%s is at %s, and the index says\n%s", platform, bin.Path, index)
		}
	}
}

func TestOnlyABuildThatWorksIsReleased(t *testing.T) {
	works := func(o Outcome) Result { return Result{Outcome: o, Version: "v-c1"} }
	for name, c := range map[string]struct {
		nodes    [][]Result
		failures int
		want     int
		released bool
	}{
		"rolled out":                {[][]Result{{works(Rolled), works(Current)}}, 0, 1, true},
		"one host is off":           {[][]Result{{works(Rolled), works(Current)}, {{Outcome: Waiting}}, {{Outcome: Skipped}}}, 0, 1, true},
		"GitHub is out of reach":    {[][]Result{{works(Rolled), works(Current)}}, 2, 3, true},
		"a later host fails":        {[][]Result{{works(Rolled), works(Current)}, {{Outcome: Failed, Detail: "crashed"}}}, 0, 0, false},
		"nobody took it":            {[][]Result{{{Outcome: Skipped}}, {{Outcome: Waiting}}}, 0, 0, false},
		"the hosts run a newer one": {[][]Result{{{Outcome: Current, Version: "v-c2"}}}, 0, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &fixture{head: "c0"}
				for i, results := range c.nodes {
					f.nodes = append(f.nodes, &fakeNode{id: fmt.Sprint(i), results: results})
				}
				dir, target := t.TempDir(), &promoter{failures: c.failures}
				r := f.runner(t, dir)
				r.Target = target
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() { done <- r.Watch(ctx) }()
				pause(time.Second)
				f.head = "c1"
				pause(time.Hour)
				cancel()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if pub := publication(t, dir); target.calls != c.want || (pub != nil && pub.Released != nil) != c.released {
					t.Fatalf("%d promotions, want %d; publication %+v", target.calls, c.want, pub)
				}
				// Nothing is uploaded that did not work on the nodes.
				if target.uploads != c.want {
					t.Fatalf("%d uploads, want %d", target.uploads, c.want)
				}
			})
		})
	}
}

func publication(t *testing.T, dir string) *Publication {
	t.Helper()
	pub, err := LoadPublication(dir)
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

// slowTarget is a target whose uploads take until gate is closed, or fail while it is offline.
type slowTarget struct {
	fakeTarget
	gate     chan struct{}
	started  []string
	promoted []string
}

func (s *slowTarget) Upload(ctx context.Context, b Build) error {
	s.started = append(s.started, b.Commit)
	select {
	case <-s.gate:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *slowTarget) Complete(_ context.Context, b Build) (Build, error) { return b, nil }

func (s *slowTarget) Promote(_ context.Context, b Build) error {
	s.promoted = append(s.promoted, b.Commit)
	return nil
}

// TestASlowUploadHoldsNothingBack covers that the nodes get every merge while an upload hangs, that every build that the nodes ran is published in turn, and that a restart loses none of them.
func TestASlowUploadHoldsNothingBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		f := &fixture{head: "c0"}
		node := &recorder{}
		f.nodes = []Node{node}
		target := &slowTarget{gate: make(chan struct{})}
		watch := func(fn func()) {
			ctx, cancel := context.WithCancel(t.Context())
			r := f.runner(t, dir)
			r.Target = target
			done := make(chan error, 1)
			go func() { done <- r.Watch(ctx) }()
			fn()
			cancel()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		watch(func() {
			pause(time.Second)
			for _, commit := range []string{"c1", "c2", "c3"} {
				f.head = commit
				pause(3 * time.Minute)
				if ro := state(t, dir).Rollout; ro.Commit != commit || ro.Phase != PhaseDone || node.has != "v-"+commit {
					t.Fatalf("%s waits for an upload: %+v, the node has %s", commit, ro, node.has)
				}
			}
			if pub := publication(t, dir); fmt.Sprint(target.started) != "[c1]" || pub.Build.Commit != "c1" || pub.Released != nil || len(pub.Waiting) != 2 {
				t.Fatalf("uploads %v, publication %+v", target.started, pub)
			}
		})
		// The restart offers c3 again, which waits already.
		watch(func() {
			pause(10 * time.Second)
			close(target.gate)
			pause(10 * time.Second)
		})
		if pub := publication(t, dir); fmt.Sprint(target.promoted) != "[c1 c2 c3]" || pub.Build.Commit != "c3" || pub.Released == nil || pub.Error != "" || pub.Since != "c2" || len(pub.Waiting) != 0 {
			t.Fatalf("published %v, publication %+v", target.promoted, pub)
		}
	})
}

// pickyTarget cannot take some commits.
type pickyTarget struct {
	fakeTarget
	sync.Mutex
	refuses  map[string]bool
	promoted []string
}

func (p *pickyTarget) Upload(_ context.Context, b Build) error {
	p.Lock()
	defer p.Unlock()
	if p.refuses[b.Commit] {
		return errors.New("refused")
	}
	return nil
}

func (p *pickyTarget) Complete(_ context.Context, b Build) (Build, error) { return b, nil }

func (p *pickyTarget) Promote(_ context.Context, b Build) error {
	p.Lock()
	defer p.Unlock()
	p.promoted = append(p.promoted, b.Commit)
	return nil
}

// allow lets it take commit from now on.
func (p *pickyTarget) allow(commit string) {
	p.Lock()
	defer p.Unlock()
	delete(p.refuses, commit)
}

func (p *pickyTarget) released() string {
	p.Lock()
	defer p.Unlock()
	return fmt.Sprint(p.promoted)
}

// TestAFailedUploadHoldsNoOtherBack covers a build whose upload fails for a while, and one whose files are gone.
func TestAFailedUploadHoldsNoOtherBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, target := t.TempDir(), &pickyTarget{refuses: map[string]bool{"c1": true, "c2": true}}
		r := (&fixture{}).runner(t, dir)
		r.Target = target
		p, err := r.newPublisher()
		if err != nil {
			t.Fatal(err)
		}
		lost := map[string]devrelease.PlatformBinary{"linux/amd64": {Path: filepath.Join(dir, "gone")}}
		for _, b := range []Build{{Commit: "c1", Version: "1"}, {Commit: "c2", Version: "2", Binaries: lost}, {Commit: "c3", Version: "3"}, {Commit: "c3", Version: "3"}} {
			p.offer(b)
		}
		if pub := publication(t, dir); len(pub.unreleased()) != 3 {
			t.Fatalf("not everything is on the disk: %+v", pub)
		}
		ctx, cancel := context.WithCancel(t.Context())
		var running sync.WaitGroup
		running.Go(func() { p.run(ctx) })
		time.Sleep(10 * r.Retry)
		synctest.Wait()
		if pub := publication(t, dir); target.released() != "[c3]" || len(pub.unreleased()) != 1 || pub.unreleased()[0].Commit != "c1" {
			t.Fatalf("published %v, publication %+v", target.released(), pub)
		}
		target.allow("c1")
		time.Sleep(2 * r.Retry)
		synctest.Wait()
		if pub := publication(t, dir); target.released() != "[c3 c1]" || pub.Released == nil || len(pub.unreleased()) != 0 {
			t.Fatalf("published %v, publication %+v", target.released(), pub)
		}
		cancel()
		running.Wait()
	})
}

// recorder is a node that takes every build.
type recorder struct{ has string }

func (*recorder) ID() string   { return "n" }
func (*recorder) Name() string { return "n" }
func (n *recorder) Roll(_ context.Context, b Build, _, _ bool) Result {
	if n.has == b.Version {
		return Result{Outcome: Current, Version: n.has}
	}
	from := n.has
	n.has = b.Version
	return Result{Outcome: Rolled, From: from, Version: n.has}
}

func TestNowPublishesBeforeItEnds(t *testing.T) {
	for _, failures := range []int{0, 1} {
		dir, target := t.TempDir(), &promoter{failures: failures}
		f := &fixture{head: "c1", nodes: []Node{&recorder{}}}
		r := f.runner(t, dir)
		r.Target = target
		ro, err := r.Now(t.Context())
		pub := publication(t, dir)
		if err != nil || ro.Phase != PhaseDone || target.calls != 1 || (pub.Released != nil) != (failures == 0) || (pub.Error != "") != (failures == 1) {
			t.Fatalf("%d failures: %v, rollout %+v, publication %+v", failures, err, ro, pub)
		}
	}
}

func TestAnOfferedNumberIsUsedUp(t *testing.T) {
	dir := t.TempDir()
	f := &fixture{head: "c1", nodes: []Node{&fakeNode{id: "0", results: []Result{{Outcome: Failed, Detail: "crashed"}}}}}
	for _, step := range []struct{ version, newest string }{{"0.2.0.171-dev.3", ""}, {"0.2.0.171", "0.2.0.171"}, {"0.2.0.99", "0.2.0.171"}, {"0.3.0.100", "0.3.0.100"}} {
		r := f.runner(t, dir)
		r.Build = func(_ context.Context, commit string) (Build, error) {
			return Build{Commit: commit, Version: step.version}, nil
		}
		if _, err := r.Now(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := state(t, dir).Newest; got != step.newest {
			t.Fatalf("after %s: %q, want %q", step.version, got, step.newest)
		}
	}
}

func TestAReleaseGoesOnUpdatingItself(t *testing.T) {
	got := map[string]string{}
	for _, version := range []string{"0.2.0.171", "0.2.0.171-dev.3"} {
		got[version] = repoOf(version)
	}
	if want := map[string]string{"0.2.0.171": backendrelease.Repository, "0.2.0.171-dev.3": Repo}; !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestHostsReceiveAReleaseFromThisComputer(t *testing.T) {
	for want, target := range map[bool]Target{true: &promoter{}, false: &fakeTarget{}} {
		nodes := Nodes([]protocol.ConnectedHost{{ID: "ok", URL: "ssh://box"}}, NodeOptions{Target: target})
		if got := nodes[1].(sshNode).opts.Target == nil; got != want {
			t.Errorf("%T: over SSH is %v, want %v", target, got, want)
		}
	}
	rel := &Release{}
	nodes := Nodes([]protocol.ConnectedHost{{ID: "ok", URL: "ssh://box"}}, NodeOptions{Target: rel})
	sn := nodes[1].(sshNode)
	if sn.opts.Target != nil {
		t.Errorf("Release target should stay nil on sshNode.opts.Target so unpromoted builds use SSH")
	}
	if sn.published == nil {
		t.Errorf("Release target should wire PublishedLinker on sshNode.published")
	}
}
