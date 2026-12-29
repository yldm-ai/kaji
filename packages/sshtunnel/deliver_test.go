//go:build !js && !ios && !android

package sshtunnel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestRunDeliveredSendsABuildOnce(t *testing.T) {
	home, _ := setupFakeSSH(t)
	t.Setenv("KAJI_HOST", "somewhere:1")
	// Bytes after the script show that the binary arrives whole.
	content := "#!/bin/sh\necho \"host=${KAJI_HOST:-none}\"\nfor a in \"$@\"; do echo \"[$a]\"; done\nexit 0\n" + strings.Repeat("\x00\xff binary", 1000)
	path := filepath.Join(t.TempDir(), "kaji")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(content))
	bin := LocalBinary{Path: path, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	target := Target{Host: "box"}
	want := "host=none\n[--home]\n[" + home + "/.kaji]\n[rollout]\n[a b'c]\n"
	out, err := RunDelivered(t.Context(), target, bin, "", "1.0-abc", nil, "rollout", "a b'c")
	if err != nil || out != want {
		t.Fatalf("%q, %v", out, err)
	}
	installed := filepath.Join(home, ".kaji", "daemon-builds", "versions", "1.0-abc", "kaji-cli")
	if got, err := os.ReadFile(installed); err != nil || string(got) != content {
		t.Fatalf("installed %d bytes, %v", len(got), err)
	}
	// Only the connection with the build compresses, not the one that asked whether it is there.
	if got, _ := os.ReadFile(filepath.Join(home, "compressed")); string(got) != "yes\n" {
		t.Fatalf("compressed connections: %q", got)
	}

	// The second time nothing is sent.
	gone := bin
	gone.Path = filepath.Join(t.TempDir(), "gone")
	if out, err := RunDelivered(t.Context(), target, gone, "", "1.0-abc", nil, "rollout", "a b'c"); err != nil || out != want {
		t.Fatalf("%q, %v", out, err)
	}
	// A damaged copy is replaced.
	if err := os.WriteFile(installed, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := RunDelivered(t.Context(), target, bin, "", "1.0-abc", nil, "rollout", "a b'c"); err != nil || out != want {
		t.Fatalf("%q, %v", out, err)
	}
}

func TestRunDeliveredRefusesADamagedTransfer(t *testing.T) {
	home, kaji := setupFakeSSH(t)
	info, err := os.Stat(kaji)
	if err != nil {
		t.Fatal(err)
	}
	var be *BootstrapError
	_, err = RunDelivered(t.Context(), Target{Host: "box"}, LocalBinary{Path: kaji, SHA256: strings.Repeat("0", 64), Size: info.Size()}, "", "bad", nil, "rollout")
	if !errors.As(err, &be) || be.Code != "checksum_mismatch" {
		t.Fatalf("error %v", err)
	}
	builds := filepath.Join(home, ".kaji", "daemon-builds")
	if _, err := os.Stat(filepath.Join(builds, "versions", "bad", "kaji-cli")); !os.IsNotExist(err) {
		t.Fatalf("a damaged build was installed: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(builds, ".receiving*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	if _, err := RunDelivered(t.Context(), Target{Host: "locked-box"}, LocalBinary{Path: kaji}, "", "x", nil); err == nil {
		t.Fatal("delivered to a host that refuses the login")
	}
}

func TestRunDeliveredGivesUpOnASlowHost(t *testing.T) {
	setupFakeSSH(t)
	paceAfter = 0
	t.Cleanup(func() { paceAfter = time.Minute })
	path := filepath.Join(t.TempDir(), "kaji")
	if err := os.WriteFile(path, make([]byte, 20e6), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	_, err := RunDelivered(ctx, Target{Host: "slow-box"}, LocalBinary{Path: path, SHA256: strings.Repeat("0", 64), Size: 20e6}, "", "slow", nil, "rollout")
	if err == nil || !strings.Contains(err.Error(), "too slow for the build") {
		t.Fatalf("error %v", err)
	}
	if ctx.Err() != nil {
		t.Fatal("it waited until the deadline")
	}
}

// slowReader gives perSecond bytes each second.
type slowReader int

func (r slowReader) Read(p []byte) (int, error) {
	time.Sleep(time.Second)
	return min(len(p), int(r)), nil
}

func TestPaced(t *testing.T) {
	const size = 180e6
	for _, tc := range []struct {
		name      string
		perSecond int
		// ends is when the transfer is given up, or 0 when it is not.
		ends time.Duration
	}{
		{"hopeless", 22e3, time.Minute},
		{"late by less than twice the time", 90e3, 0},
		{"in time", 1e6, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 20*time.Minute)
				defer cancel()
				r, ctx, stop := paced(ctx, slowReader(tc.perSecond), size)
				defer stop()
				start, buf := time.Now(), make([]byte, 2e6)
				// A slow transfer is judged by the pace it had for a while, not by how little time is left near the end.
				for sent := 0; sent < size && ctx.Err() == nil && time.Since(start) < 5*time.Minute; {
					n, _ := r.Read(buf)
					sent += n
				}
				took := time.Since(start).Round(5 * time.Second)
				if gaveUp := ctx.Err() != nil; gaveUp != (tc.ends > 0) || gaveUp && took != tc.ends {
					t.Fatalf("ended after %s: %v", took, context.Cause(ctx))
				}
			})
		})
	}
	if _, ctx, _ := paced(t.Context(), slowReader(1), size); ctx != t.Context() {
		t.Fatal("a transfer without a deadline is judged")
	}
}

func TestRunDeliveredLetsTheHostDownload(t *testing.T) {
	content := "#!/bin/sh\necho \"ran $*\"\nexit 0\n" + strings.Repeat("\x00\xff binary", 1000)
	served, fail, cleaned := content, false, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail || r.URL.Query().Get("sig") != "a&b" {
			http.Error(w, "denied", http.StatusForbidden)
			return
		}
		if cleaned != "" {
			if err := os.Remove(cleaned); err != nil {
				t.Error(err)
			}
		}
		_, _ = io.WriteString(w, served)
	}))
	defer srv.Close()
	sum := sha256.Sum256([]byte(content))
	// The computer that runs the rollout sends nothing itself.
	bin := LocalBinary{Path: filepath.Join(t.TempDir(), "gone"), SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	links := 0
	link := func(context.Context) (string, error) { links++; return srv.URL + "/kaji?sig=a%26b", nil }

	for _, tool := range []string{"curl", "wget"} {
		t.Run(tool, func(t *testing.T) {
			if _, err := exec.LookPath(tool); err != nil {
				t.Skip(tool + " not installed")
			}
			home, _ := setupFakeSSH(t)
			onlyTools(t, tool)
			builds := filepath.Join(home, ".kaji", "daemon-builds")
			served, fail, links = content, false, 0
			for range 2 {
				out, err := RunDelivered(t.Context(), Target{Host: "box"}, bin, "", "good", link, "apply")
				if err != nil || !strings.HasSuffix(out, " apply\n") {
					t.Fatalf("%q, %v", out, err)
				}
			}
			if links != 1 {
				t.Fatalf("asked for %d links, want 1", links)
			}

			// The host cleans up during the transfer.
			cleaned = filepath.Join(builds, "versions", "cleaned")
			out, err := RunDelivered(t.Context(), Target{Host: "box"}, bin, "", "cleaned", link, "apply")
			cleaned = ""
			if err != nil || !strings.HasSuffix(out, " apply\n") {
				t.Fatalf("%q, %v", out, err)
			}

			refused := func(name string, code BootstrapErrorCode) {
				t.Helper()
				var be *BootstrapError
				_, err := RunDelivered(t.Context(), Target{Host: "box"}, bin, "", name, link, "apply")
				if !errors.As(err, &be) || be.Code != code || strings.Contains(err.Error(), "sig=") {
					t.Fatalf("error %v, want %s", err, code)
				}
				if _, err := os.Stat(filepath.Join(builds, "versions", name, "kaji-cli")); !os.IsNotExist(err) {
					t.Fatalf("installed: %v", err)
				}
				if left, _ := filepath.Glob(filepath.Join(builds, ".receiving*")); len(left) != 0 {
					t.Fatalf("left behind: %v", left)
				}
			}
			// Whoever can write to the bucket cannot make a host run something else.
			served = strings.Replace(content, "ran", "bad", 1)
			refused("tampered", ErrChecksumMismatch)
			fail = true
			refused("denied", ErrDownloadFailed)
		})
	}

	t.Run("none", func(t *testing.T) {
		setupFakeSSH(t)
		onlyTools(t)
		var be *BootstrapError
		if _, err := RunDelivered(t.Context(), Target{Host: "box"}, bin, "", "x", link); !errors.As(err, &be) || be.Code != ErrNoDownloader {
			t.Fatalf("error %v", err)
		}
		evil := func(context.Context) (string, error) { return "http://x/\"\noutput = /etc/passwd", nil }
		if _, err := RunDelivered(t.Context(), Target{Host: "box"}, bin, "", "x", evil); err == nil || !strings.Contains(err.Error(), "not a valid URL") {
			t.Fatalf("error %v", err)
		}
	})
}

// Other users of the host see the arguments of its programs, and the address may be signed.
func TestDownloadAddressIsNoArgument(t *testing.T) {
	content := []byte("#!/bin/sh\necho \"ran $*\"\nexit 0\n")
	path := filepath.Join(t.TempDir(), "kaji")
	if err := os.WriteFile(path, content, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	bin := LocalBinary{Path: path, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	link := func(context.Context) (string, error) { return "https://builds.example/kaji?sig=abc", nil }
	for name, wget := range map[string]string{
		"GNU":     `[ "$1" = --version ] && exit 0; while [ $# -gt 0 ]; do [ "$1" = -O ] && out=$2; shift; done; [ "$(cat)" = "https://builds.example/kaji?sig=abc" ] && cat "$BUILD" >"$out"`,
		"BusyBox": `case "$*" in *--version*|*"-i "*) exit 1;; esac; while [ $# -gt 0 ]; do [ "$1" = -O ] && out=$2; shift; done; cat "$BUILD" >"$out"`,
	} {
		t.Run(name, func(t *testing.T) {
			setupFakeSSH(t)
			onlyTools(t)
			seen := filepath.Join(t.TempDir(), "seen")
			t.Setenv("SEEN", seen)
			t.Setenv("BUILD", path)
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "wget"), []byte("#!/bin/sh\necho \"$*\" >>\"$SEEN\"\n"+wget+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := RunDelivered(t.Context(), Target{Host: "box"}, bin, "", "build", link, "apply")
			if err != nil || !strings.HasSuffix(out, " apply\n") {
				t.Errorf("%q, %v", out, err)
			}
			if args, err := os.ReadFile(seen); err != nil || strings.Contains(string(args), "sig=") {
				t.Errorf("arguments of wget: %s, %v", args, err)
			}
		})
	}
}

// onlyTools leaves the fake ssh, what deliver.sh always needs, and extra on the PATH.
func onlyTools(t *testing.T, extra ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, tool := range append([]string{"ssh", "sh", "bash", "awk", "cat", "chmod", "head", "mkdir", "mv", "rm", "touch", "tr", "sha256sum", "shasum", "openssl", "perl"}, extra...) {
		if path, err := exec.LookPath(tool); err == nil {
			if err := os.Symlink(path, filepath.Join(dir, tool)); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("PATH", dir)
}
