//go:build !js && !ios && !android

package rollout

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// A host gets the build that a rollout made here, because it may be one that nobody can download.
func TestForHostTakesTheBuildOfARollout(t *testing.T) {
	const version = "0.2.0.1-dev.1"
	home, linux := t.TempDir(), sshtunnel.Platform{OS: "linux", Arch: "amd64"}
	dir := DirIn(home)
	if ForHost(home, version) != nil {
		t.Fatal("a development version that was not built here has a source")
	}
	if ForHost(home, "0.2.0.1") == nil {
		t.Fatal("a release has no source")
	}
	keep := func(i int, age time.Duration) Build {
		t.Helper()
		b := testBuild(t, commit(i))
		path := filepath.Join(dir, "builds", b.Commit+"-release", "build.json")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := devrelease.WriteJSON(path, b); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		return b
	}
	keep(1, time.Hour)
	newest := keep(2, 0)
	keep(3, 2*time.Hour)

	fetch := ForHost(home, version)
	if fetch == nil {
		t.Fatal("no source for a version that was built here")
	}
	want := newest.Binaries[linux.String()]
	got, err := fetch(t.Context(), linux)
	if err != nil || *got != (sshtunnel.LocalBinary{Path: want.Path, Platform: linux, Version: version, SHA256: want.SHA256, Size: want.Size}) {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}

	// Nothing is sent that is not what was built.
	for _, b := range buildsOf(dir, version) {
		if err := os.WriteFile(b.Binaries[linux.String()].Path, []byte("damaged"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var be *sshtunnel.BootstrapError
	if got, err := fetch(t.Context(), linux); !errors.As(err, &be) || be.Code != sshtunnel.ErrNoBinaryForPlatform {
		t.Fatalf("a damaged build gave %+v, %v", got, err)
	}

	// The upload has the platforms that no node had.
	complete := testBuild(t, commit(2))
	if err := devrelease.WriteJSON(publicationPath(dir), Publication{Build: complete}); err != nil {
		t.Fatal(err)
	}
	if got, err := fetch(t.Context(), linux); err != nil || got.Path != complete.Binaries[linux.String()].Path {
		t.Fatalf("the publication gave %+v, %v", got, err)
	}
}

// A build has no build.json until its tests passed, but it can run on this computer before. Its hosts then need the files beside the program that runs, and nobody else gets them.
func TestForHostTakesTheBuildThatRuns(t *testing.T) {
	const version = "0.2.0.1-dev.1"
	home, linux := t.TempDir(), sshtunnel.Platform{OS: "linux", Arch: "amd64"}
	write := func(path, content string) string {
		t.Helper()
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), 0o700)); err != nil {
			t.Fatal(err)
		}
		return path
	}
	build := func(name, content string) string {
		dir := filepath.Join(DirIn(home), "builds", name)
		write(devrelease.PlatformFile(dir, runtime.GOOS, runtime.GOARCH), content)
		if runtime.GOOS+"/"+runtime.GOARCH != linux.String() {
			write(devrelease.PlatformFile(dir, linux.OS, linux.Arch), "linux of "+content)
		}
		return dir
	}
	build("other-release", "build A")
	exe := write(filepath.Join(home, "installed", "kaji-cli"), "build B")
	if forHost(home, version, exe) != nil {
		t.Fatal("another build of the same size is a source")
	}

	dir := build("mine-release", "build B")
	want := devrelease.PlatformFile(dir, linux.OS, linux.Arch)
	fetch := forHost(home, version, exe)
	if fetch == nil {
		t.Fatal("no source for the build that runs")
	}
	got, err := fetch(t.Context(), linux)
	if err != nil {
		t.Fatal(err)
	}
	if sum, err := devrelease.Digest(want); err != nil || got.Path != want || got.SHA256 != sum || got.Version != version || got.Platform != linux {
		t.Fatalf("got %+v, %v; want %s", got, err, want)
	}

	// While it compiles, a file may be incomplete.
	write(filepath.Join(dir, ".temp-1", "x"), "")
	if forHost(home, version, exe) != nil {
		t.Fatal("a build that is not done is a source")
	}
}

func TestWithCloudBuildsForLinux(t *testing.T) {
	if got := WithCloud([]string{"darwin/arm64"}); !slices.Equal(slices.Sorted(slices.Values(got)), []string{"darwin/arm64", "linux/amd64", "linux/arm64"}) {
		t.Fatalf("got %v", got)
	}
}
