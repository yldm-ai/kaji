//go:build !js && !ios && !android

package sshtunnel

import (
	"bytes"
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
	"slices"
	"strings"
	"sync"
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

func TestRunDeliveredUsesTheHostsConfiguredProxy(t *testing.T) {
	home, _ := setupFakeSSH(t)
	if err := os.MkdirAll(filepath.Join(home, ".kaji"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".kaji", "config.yaml"), []byte("proxy:\n  url: http://127.0.0.1:7890\n  bypass: localhost,127.0.0.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	content := []byte("#!/bin/sh\necho proxy-ok\n")
	path := filepath.Join(t.TempDir(), "kaji")
	if err := os.WriteFile(path, content, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	bin := LocalBinary{Path: filepath.Join(t.TempDir(), "missing"), SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	seen := filepath.Join(t.TempDir(), "proxy-env")
	t.Setenv("SEEN_PROXY", seen)
	t.Setenv("BUILD", path)
	tools := t.TempDir()
	if err := os.WriteFile(filepath.Join(tools, "wget"), []byte(`#!/bin/sh
	if [ "$1" = "--version" ]; then exit 0; fi
	echo "$HTTP_PROXY|$HTTPS_PROXY|$ALL_PROXY|$NO_PROXY" >"$SEEN_PROXY"
	while [ "$#" -gt 0 ]; do
		if [ "$1" = "-O" ]; then out=$2; shift 2; continue; fi
		shift
	done
	cat "$BUILD" >"$out"
`), 0o755); err != nil {
		t.Fatal(err)
	}
	onlyTools(t)
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	link := func(context.Context) (string, error) { return "https://builds.example/kaji", nil }
	out, err := RunDelivered(t.Context(), Target{Host: "box"}, bin, "", "proxy-build", link, "apply")
	if err != nil || !strings.Contains(out, "PROGRESS downloading build via host proxy") {
		t.Fatalf("output %q, error %v", out, err)
	}
	if got, err := os.ReadFile(seen); err != nil || string(got) != "http://127.0.0.1:7890|http://127.0.0.1:7890|http://127.0.0.1:7890|localhost,127.0.0.1\n" {
		t.Fatalf("proxy environment %q, error %v", got, err)
	}
}

// deliverThrough has a host with the proxy settings of config download a build with tool, a script that finds its arguments in $all, the file it has to write in $out and the build in $BUILD.
func deliverThrough(t *testing.T, tool, config, script string) (string, error) {
	t.Helper()
	home, _ := setupFakeSSH(t)
	if err := os.MkdirAll(filepath.Join(home, ".kaji"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".kaji", "config.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	content := []byte("#!/bin/sh\necho \"the build has ${HTTPS_PROXY:-no proxy}\"\n")
	path := filepath.Join(t.TempDir(), "kaji")
	if err := os.WriteFile(path, content, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUILD", path)
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"} {
		t.Setenv(name, "")
		t.Setenv(strings.ToLower(name), "")
	}
	tools := t.TempDir()
	if err := os.WriteFile(filepath.Join(tools, tool), []byte("#!/bin/sh\nall=\"$*\"\nwhile [ $# -gt 0 ]; do case \"$1\" in -O | -o) out=$2;; esac; shift; done\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	onlyTools(t)
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	sum := sha256.Sum256(content)
	bin := LocalBinary{Path: filepath.Join(t.TempDir(), "gone"), SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	return RunDelivered(t.Context(), Target{Host: "box"}, bin, "", "build", func(context.Context) (string, error) { return "https://builds.example/kaji", nil }, "apply")
}

// A host whose connection is too slow for one try gets the build over several, each from where the last one stopped.
func TestASlowDownloadGoesOnWhereItStopped(t *testing.T) {
	was := deliverScript
	deliverScript = strings.Replace(was, "download_time=300", "download_time=2", 1)
	t.Cleanup(func() { deliverScript = was })
	if deliverScript == was {
		t.Fatal("deliver.sh has another download_time")
	}
	content := []byte("#!/bin/sh\necho \"ran $*\"\nexit 0\n" + strings.Repeat("0123456789abcdef", 20_000))
	sum := sha256.Sum256(content)
	bin := LocalBinary{Path: filepath.Join(t.TempDir(), "gone"), SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	for _, tool := range []string{"curl", "wget"} {
		t.Run(tool, func(t *testing.T) {
			if _, err := exec.LookPath(tool); err != nil {
				t.Skip(tool + " not installed")
			}
			var mu sync.Mutex
			var from []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				from = append(from, r.Header.Get("Range"))
				mu.Unlock()
				http.ServeContent(slowWriter{w}, r, "kaji", time.Time{}, bytes.NewReader(content))
			}))
			defer srv.Close()
			home, _ := setupFakeSSH(t)
			onlyTools(t, tool, "timeout", "sleep")
			link := func(context.Context) (string, error) { return srv.URL + "/kaji", nil }
			for try := 1; ; try++ {
				out, err := RunDelivered(t.Context(), Target{Host: "box"}, bin, "", "build", link, "apply")
				var be *BootstrapError
				if errors.As(err, &be) && be.Code == ErrTransferIncomplete && try < 6 {
					continue
				}
				if err != nil || !strings.HasSuffix(out, " apply\n") || try == 1 {
					t.Fatalf("try %d: %q, %v", try, out, err)
				}
				break
			}
			mu.Lock()
			defer mu.Unlock()
			if len(from) < 2 || from[0] != "" || slices.Contains(from[1:], "") {
				t.Errorf("the tries asked for %q", from)
			}
			if left, _ := filepath.Glob(filepath.Join(home, ".kaji", "daemon-builds", ".partial-*")); len(left) != 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

// slowWriter sends about 100 KB in a second.
type slowWriter struct{ http.ResponseWriter }

func (w slowWriter) Write(p []byte) (int, error) {
	n := 0
	for part := range slices.Chunk(p, 5_000) {
		m, err := w.ResponseWriter.Write(part)
		n += m
		if err != nil {
			return n, err
		}
		w.ResponseWriter.(http.Flusher).Flush()
		time.Sleep(50 * time.Millisecond)
	}
	return n, nil
}

// The password of a proxy is not in the config, so the proxy refuses the host. The host downloaded without it before.
func TestABuildArrivesAlthoughTheProxyRefuses(t *testing.T) {
	const config = "proxy:\n  url: http://user@127.0.0.1:7890\n"
	out, err := deliverThrough(t, "wget", config, `[ "$all" = --version ] && exit 0; [ -n "$HTTPS_PROXY" ] && { echo refused >"$out"; exit 8; }; cat "$BUILD" >"$out"`)
	if err != nil || !strings.Contains(out, "directly from signed URL") || strings.Contains(out, "ERROR") || !strings.HasSuffix(out, "the build has no proxy\n") {
		t.Errorf("%q, %v", out, err)
	}
	var be *BootstrapError
	if _, err := deliverThrough(t, "wget", config, `[ "$all" = --version ] && exit 0; exit 8`); !errors.As(err, &be) || be.Code != ErrDownloadFailed {
		t.Errorf("without any way out: %v", err)
	}
}

// A daemon that the build starts takes its environment for the one it falls back to when the proxy is taken out of the settings.
func TestTheProxyCountsForTheDownloadAlone(t *testing.T) {
	for _, config := range []string{
		"proxy:\n  url: http://127.0.0.1:7890\n  bypass: '*.local,10.0.0.0/8'\nlisten_addr: 127.0.0.1:6767\n",
		"proxy: # of the office\n  # url: http://old.example:1\n  bypass: \"*.local; 10.0.0.0/8\" # ours\n  url: \"http://127.0.0.1:7890\" # theirs\n",
	} {
		out, err := deliverThrough(t, "wget", config, `[ "$all" = --version ] && exit 0; [ "$https_proxy|$no_proxy" = 'http://127.0.0.1:7890|*.local,10.0.0.0/8' ] && cat "$BUILD" >"$out"`)
		if err != nil || !strings.Contains(out, "via host proxy") || strings.Contains(out, "directly") || !strings.HasSuffix(out, "the build has no proxy\n") {
			t.Errorf("%s%q, %v", config, out, err)
		}
	}
}

func TestAnOlderCurlDownloadsABuild(t *testing.T) {
	out, err := deliverThrough(t, "curl", "", `case "$all" in *--retry-all-errors*) echo "curl: option --retry-all-errors: is unknown" >&2; exit 2;; esac; cat "$BUILD" >"$out"`)
	if err != nil || !strings.HasSuffix(out, "the build has no proxy\n") {
		t.Errorf("%q, %v", out, err)
	}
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

func TestRunDeliveredResumesPartialTransfer(t *testing.T) {
	home, _ := setupFakeSSH(t)
	content := "#!/bin/sh\necho \"resumed $*\"\nexit 0\n" + strings.Repeat("0123456789abcdef", 2000)
	path := filepath.Join(t.TempDir(), "kaji")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(content))
	wantSHA := hex.EncodeToString(sum[:])
	bin := LocalBinary{Path: path, SHA256: wantSHA, Size: int64(len(content))}
	builds := filepath.Join(home, ".kaji", "daemon-builds")
	if err := os.MkdirAll(builds, 0o700); err != nil {
		t.Fatal(err)
	}

	// Case 1: valid partial file exists on host -> resumes remaining bytes and cleans stale partials.
	partialPath := filepath.Join(builds, ".partial-"+wantSHA)
	stalePath := filepath.Join(builds, ".partial-"+strings.Repeat("a", 64))
	splitAt := len(content) / 2
	if err := os.WriteFile(partialPath, []byte(content[:splitAt]), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stalePath, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := RunDelivered(t.Context(), Target{Host: "box"}, bin, "", "1.0-resumed", nil, "apply")
	if err != nil || !strings.HasSuffix(out, "resumed --home "+home+"/.kaji apply\n") {
		t.Fatalf("resume valid partial: %q, %v", out, err)
	}
	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Fatalf("stale partial was not cleaned: %v", err)
	}
	if _, err := os.Stat(partialPath); !os.IsNotExist(err) {
		t.Fatalf("partial was not moved into place: %v", err)
	}
	installed := filepath.Join(builds, "versions", "1.0-resumed", "kaji-cli")
	if got, err := os.ReadFile(installed); err != nil || string(got) != content {
		t.Fatalf("installed bytes differ after resume: len=%d, err=%v", len(got), err)
	}

	// Case 2: corrupted partial file exists -> SHA mismatch forces clean full transfer.
	corrupt := []byte(strings.Repeat("X", splitAt))
	if err := os.WriteFile(partialPath, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = RunDelivered(t.Context(), Target{Host: "box"}, bin, "", "1.0-corrupt-partial", nil, "apply")
	if err != nil || !strings.HasSuffix(out, "resumed --home "+home+"/.kaji apply\n") {
		t.Fatalf("recover corrupt partial: %q, %v", out, err)
	}

	// Case 3: partial file already has all bytes with valid SHA-256 -> promotes directly without re-sending.
	if err := os.WriteFile(partialPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	gone := bin
	gone.Path = filepath.Join(t.TempDir(), "gone")
	out, err = RunDelivered(t.Context(), Target{Host: "box"}, gone, "", "1.0-complete-partial", nil, "apply")
	if err != nil || !strings.HasSuffix(out, "resumed --home "+home+"/.kaji apply\n") {
		t.Fatalf("promote complete partial: %q, %v", out, err)
	}

	// Case 4: truncated stdin transfer keeps partial on disk so next call resumes and succeeds.
	truncPath := filepath.Join(t.TempDir(), "trunc")
	if err := os.WriteFile(truncPath, []byte(content[:splitAt]), 0o600); err != nil {
		t.Fatal(err)
	}
	truncBin := LocalBinary{Path: truncPath, SHA256: wantSHA, Size: int64(len(content))}
	_, err = RunDelivered(t.Context(), Target{Host: "box"}, truncBin, "", "1.0-interrupted", nil, "apply")
	var be *BootstrapError
	if !errors.As(err, &be) || be.Code != "transfer_incomplete" {
		t.Fatalf("truncated transfer error = %v, want transfer_incomplete", err)
	}
	info, err := os.Stat(partialPath)
	if err != nil || info.Size() != int64(splitAt) {
		t.Fatalf("expected partial of %d bytes to stay on disk, got info=%v err=%v", splitAt, info, err)
	}
	out, err = RunDelivered(t.Context(), Target{Host: "box"}, bin, "", "1.0-interrupted", nil, "apply")
	if err != nil || !strings.HasSuffix(out, "resumed --home "+home+"/.kaji apply\n") {
		t.Fatalf("resume after interrupted transfer: %q, %v", out, err)
	}
}

func TestPacedWithOffsetExtendsActiveResumableChunkAndReportsResume(t *testing.T) {
	const total = 191e6
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Minute)
		defer cancel()
		r, pctx, stop := pacedWithOffset(ctx, slowReader(56e3), total, 10e6)
		defer stop()
		start, buf := time.Now(), make([]byte, 2e6)
		for sent := int64(0); sent < total-10e6 && pctx.Err() == nil && time.Since(start) < 10*time.Minute; {
			n, _ := r.Read(buf)
			sent += int64(n)
		}
		if pctx.Err() == nil {
			t.Fatal("expected slow 56 KB/s transfer to yield after chunk window")
		}
		took := time.Since(start).Round(10 * time.Second)
		if took != 5*time.Minute {
			t.Fatalf("56 KB/s chunk yielded after %s, want 5m0s", took)
		}
		cause := context.Cause(pctx).Error()
		if !strings.Contains(cause, "resumed from 10 MB") || !strings.Contains(cause, "partial kept for resume") {
			t.Fatalf("unexpected cause: %s", cause)
		}
	})
}

func TestRunDeliveredEmptyLinkFallsBackToSSH(t *testing.T) {
	home, _ := setupFakeSSH(t)
	content := "#!/bin/sh\necho \"fallback $*\"\nexit 0\n"
	path := filepath.Join(t.TempDir(), "kaji")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(content))
	bin := LocalBinary{Path: path, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	emptyLink := func(context.Context) (string, error) { return "", nil }
	out, err := RunDelivered(t.Context(), Target{Host: "box"}, bin, "", "1.0-empty-link", emptyLink, "apply")
	if err != nil || !strings.HasSuffix(out, "fallback --home "+home+"/.kaji apply\n") {
		t.Fatalf("empty link fallback: %q, %v", out, err)
	}
}
