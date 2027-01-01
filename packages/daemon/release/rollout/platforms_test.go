//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

func TestFleetPlatforms(t *testing.T) {
	if !slices.Contains(protocol.RolloutPlatforms, hostPlatform) {
		t.Skip("no rollout is built for this computer")
	}
	other := slices.DeleteFunc(slices.Clone(protocol.RolloutPlatforms), func(p string) bool { return p == hostPlatform })
	answers := map[string]string{"twin": hostPlatform, "one": other[0], "win": "windows"}
	var logged string
	f := Fleet{Dir: t.TempDir(), Log: func(format string, args ...any) { logged += fmt.Sprintf(format, args...) }}
	f.probe = func(_ context.Context, target sshtunnel.Target) (sshtunnel.ProbeResult, error) {
		switch answer := answers[target.Host]; answer {
		case "":
			return sshtunnel.ProbeResult{}, errors.New("out of reach")
		case "windows":
			return sshtunnel.ProbeResult{}, &sshtunnel.BootstrapError{Code: sshtunnel.ErrUnsupportedPlatform}
		default:
			goos, arch, _ := strings.Cut(answer, "/")
			return sshtunnel.ProbeResult{Platform: sshtunnel.Platform{OS: goos, Arch: arch}}, nil
		}
	}
	host := func(name string) protocol.ConnectedHost {
		return protocol.ConnectedHost{ID: name, Name: name, URL: "ssh://" + name}
	}
	check := func(what string, want []string, hosts ...protocol.ConnectedHost) {
		t.Helper()
		got := f.Platforms(t.Context(), hosts)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	off, relay := host("off"), host("relay")
	off.Disabled, relay.URL = true, "wss://relay"
	check("only this computer", []string{hostPlatform})
	check("hosts that take no build", []string{hostPlatform}, host("twin"), host("win"), off, relay)
	check("a host of another kind", []string{hostPlatform, other[0]}, host("twin"), host("one"))
	delete(answers, "one")
	check("a host that is off now", []string{hostPlatform, other[0]}, host("one"))
	if logged != "" {
		t.Errorf("logged %q", logged)
	}
	check("a host that never answered", slices.Clone(protocol.RolloutPlatforms), host("new"))
	if !strings.Contains(logged, "new") {
		t.Errorf("logged %q", logged)
	}
}

// The nodes get only what they need. A build that was made without the rest of its release gets it for the upload, and the files of the nodes stay as they are.
func TestReleaseIsCompletedAfterTheNodes(t *testing.T) {
	if !slices.Contains(protocol.RolloutPlatforms, hostPlatform) {
		t.Skip("no rollout is built for this computer")
	}
	origin, run := newOrigin(t)
	s := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts"), Release: true}
	if _, err := s.Head(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	nodes := Build{Commit: run("rev-parse", "HEAD"), Version: "0.2.0.101", Binaries: testBuild(t, commit(1)).Binaries}
	for _, p := range protocol.RolloutPlatforms {
		if p != hostPlatform {
			delete(nodes.Binaries, p)
		}
	}
	full, err := s.complete(t.Context(), nodes)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes.Binaries) != 1 || len(full.Binaries) != len(protocol.RolloutPlatforms) || full.Binaries[hostPlatform] != nodes.Binaries[hostPlatform] || full.Version != nodes.Version {
		t.Fatalf("%+v became %+v", nodes, full)
	}
	if again, err := s.complete(t.Context(), full); err != nil || again.Binaries[protocol.RolloutPlatforms[0]] != full.Binaries[protocol.RolloutPlatforms[0]] {
		t.Fatalf("a complete release was built again: %+v, %v", again, err)
	}
}

// A signed release is published without another build, which would wait for a slot behind the tests of the clients. What the signature needs is built beside the checks, and the signature itself comes after them.
func TestReleaseIsBuiltBesideItsChecks(t *testing.T) {
	if !slices.Contains(protocol.RolloutPlatforms, hostPlatform) {
		t.Skip("no rollout is built for this computer")
	}
	tool := signTool(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	next, err := os.ReadFile("../../../../.github/scripts/next-version.sh")
	if err != nil {
		t.Fatal(err)
	}
	origin, run := newOrigin(t)
	commit := func(files map[string]string) string {
		t.Helper()
		for name, content := range files {
			path := filepath.Join(origin, name)
			if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(content), 0o644)); err != nil {
				t.Fatal(err)
			}
		}
		run("add", ".")
		run("commit", "--quiet", "-m", "change")
		return run("rev-parse", "HEAD")
	}
	// The command and the signing tool hand over to programs of this test: a daemon that says its version, and the real tool.
	good := commit(map[string]string{
		".github/scripts/next-version.sh": string(next),
		"go.work":                         "go 1.27\n\nuse (\n\t./apps/cli\n\t./apps/kaji\n\t./packages/daemon\n\t./packages/nsgo\n)\n",
		"packages/daemon/go.mod":          "module github.com/yldm-ai/kaji/packages/daemon\n\ngo 1.27\n",
		"packages/daemon/server/build.go": "package server\n\nvar Version string\n",
		"packages/nsgo/go.mod":            "module github.com/nsgo-dev/nsgo\n\ngo 1.27\n",
		"packages/nsgo/cmd/nsgo/main.go":  fmt.Sprintf("package main\n\nimport (\n\t\"os\"\n\t\"syscall\"\n)\n\nfunc main() { panic(syscall.Exec(%q, os.Args, os.Environ())) }\n", tool),
		"apps/cli/main.go":                fmt.Sprintf("package main\n\nimport (\n\t\"os\"\n\t\"syscall\"\n\n\t\"github.com/yldm-ai/kaji/packages/daemon/server\"\n)\n\nfunc main() { panic(syscall.Exec(%q, os.Args, append(os.Environ(), %q+server.Version))) }\n", exe, daemonVersionEnv+"="),
	})
	failing := commit(map[string]string{"apps/cli/main_test.go": "package main\n\nimport \"testing\"\n\nfunc TestBroken(t *testing.T) { t.Fatal(\"it is broken\") }\n"})
	run("rm", "--quiet", "apps/cli/main_test.go")
	other := protocol.RolloutPlatforms[slices.IndexFunc(protocol.RolloutPlatforms, func(p string) bool { return p != hostPlatform })]
	foreign := commit(map[string]string{"apps/cli/foreign_" + strings.ReplaceAll(other, "/", "_") + ".go": "package main\n\nvar number int = \"text\"\n"})

	_, key := testKey(t)
	slots := &devrelease.BuildSlotPool{Dir: t.TempDir(), Limit: 1, Poll: 10 * time.Millisecond}
	s := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts"), Release: true, Key: &key, BuildSlots: slots, Platforms: func(context.Context) []string { return []string{hostPlatform} }, Log: t.Logf}
	if _, err := s.Head(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	signed := func() (found []string) {
		_ = filepath.WalkDir(s.Dir, func(path string, _ os.DirEntry, _ error) error {
			if filepath.Base(path) == backendrelease.Index {
				found = append(found, path)
			}
			return nil
		})
		return found
	}

	t.Run("a failed check", func(t *testing.T) {
		if _, err := s.Build(t.Context(), failing); err == nil || !strings.Contains(err.Error(), "it is broken") {
			t.Errorf("a commit whose test fails: %v", err)
		}
		if _, err := s.Load(failing); err == nil || len(signed()) != 0 {
			t.Errorf("it left a build (%v) and the signed files %v", err, signed())
		}
	})
	t.Run("a platform that no node has", func(t *testing.T) {
		if _, err := s.Build(t.Context(), foreign); err == nil || !strings.Contains(err.Error(), "build for "+other) {
			t.Errorf("a commit that does not build for %s: %v", other, err)
		} else if retry, ok := asRetryableBuild(err); !ok || retry.maxRetries != defaultCheckFailureRetries {
			// A module that could not be downloaded looks the same.
			t.Errorf("it is tried again %d times (%v)", retry.maxRetries, ok)
		}
	})
	t.Run("a good commit", func(t *testing.T) {
		if _, err := s.Build(t.Context(), good); err != nil {
			t.Fatal(err)
		}
		// The watch may have been started again since.
		b, err := s.Load(good)
		if err != nil {
			t.Fatal(err)
		}
		if len(b.Binaries) != 1 || b.Index != "" || len(signed()) != 0 {
			t.Fatalf("before the publication the nodes get %v, and %v are signed", b.Binaries, signed())
		}
		slot, ok, err := slots.TryAcquire("the tests of a client")
		if err != nil || !ok {
			t.Fatalf("the build still holds its slot: %v", err)
		}
		defer slot.Release()
		// complete tells when it starts to wait, which would take until the end of those tests.
		complete := func(b Build) (Build, error) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s := s
			s.Log = func(format string, args ...any) {
				if strings.Contains(format, "waits for a build slot") {
					cancel()
				}
			}
			return s.complete(ctx, b)
		}
		full, err := complete(b)
		if err != nil {
			t.Fatalf("the release could not be completed while a client was tested: %v", err)
		}
		if len(full.Binaries) != len(protocol.RolloutPlatforms) || full.Binaries[hostPlatform].SHA256 != b.Binaries[hostPlatform].SHA256 || len(b.Binaries) != 1 || full.Rest != nil || full.SignTool.Path != "" {
			t.Errorf("%+v became %+v", b, full)
		}
		index, err := os.ReadFile(full.Index)
		if err != nil {
			t.Fatal(err)
		}
		for platform, bin := range full.Binaries {
			if sum, err := devrelease.Digest(bin.Path); err != nil || sum != bin.SHA256 || !strings.Contains(string(index), fileName(platform)) {
				t.Errorf("%s: %+v, %v; the index says\n%s", platform, bin, err, index)
			}
		}
		// A watch that was cut off before it noted the signature begins again with b.
		if again, err := complete(b); err != nil || again.Index != full.Index {
			t.Errorf("signed again: %+v, %v", again, err)
		}

		// Without the files as they were built it is a build of its own, which waits for its turn.
		built, err := os.ReadFile(b.SignTool.Path)
		if err := errors.Join(err, os.Truncate(b.SignTool.Path, 0)); err != nil {
			t.Fatal(err)
		}
		if _, err := complete(b); !errors.Is(err, context.Canceled) {
			t.Errorf("a build with a damaged signing tool did not wait for the slot: %v", err)
		}
		if err := os.WriteFile(b.SignTool.Path, built, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := complete(b); err != nil {
			t.Errorf("the signing tool is as it was: %v", err)
		}
		if err := os.Remove(b.Rest[other].Path); err != nil {
			t.Fatal(err)
		}
		if _, err := complete(b); !errors.Is(err, context.Canceled) {
			t.Errorf("a build without its files did not wait for the slot: %v", err)
		}
		slot.Release()
		if again, err := complete(b); err != nil || len(again.Binaries) != len(protocol.RolloutPlatforms) || again.Index != full.Index {
			t.Errorf("built again: %+v, %v", again, err)
		}
	})
	t.Run("a disk that fills up", func(t *testing.T) {
		// The commit passed its checks before, so only the rest looks at the disk once the node has its platform.
		dir := s.buildDir(s.buildName(good))
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		goos, arch, _ := strings.Cut(hostPlatform, "/")
		s := s
		s.MinFree = 2
		s.free = func(string) (int64, error) {
			if _, err := os.Stat(devrelease.PlatformFile(dir, goos, arch)); err == nil {
				return 1, nil
			}
			return 2, nil
		}
		b, err := s.Build(t.Context(), good)
		if err != nil || len(b.Binaries) != 1 || b.Rest != nil || b.SignTool.Path != "" {
			t.Fatalf("the rest was built on a full disk: %+v, %v", b, err)
		}
		s.free = nil
		if full, err := s.complete(t.Context(), b); err != nil || len(full.Binaries) != len(protocol.RolloutPlatforms) || full.Index == "" {
			t.Errorf("completed when there was room: %+v, %v", full, err)
		}
	})
}
