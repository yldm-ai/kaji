//go:build !js && !ios && !android

package backendrelease

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestPublicKeyMatchesProject(t *testing.T) {
	project, err := os.ReadFile("../../../../apps/ade/nsgo.yaml")
	if errors.Is(err, fs.ErrNotExist) {
		project, err = os.ReadFile("../../../../apps/kaji/nsgo.yaml")
	}
	if err != nil {
		t.Fatal(err)
	}
	key, err := Key(project)
	if err != nil {
		t.Fatal(err)
	}
	if key.String() != PublicKey {
		t.Fatalf("PublicKey is %s, but nsgo.yaml has %s", PublicKey, key)
	}
}

func TestDevelopmentVersionHasNoRelease(t *testing.T) {
	if ForHost(t.TempDir(), "0.1.0.3-dev.11") != nil {
		t.Error("a development version has a release source")
	}
	if ForHost(t.TempDir(), "0.1.0.3") == nil {
		t.Error("a released version has no release source")
	}
}

// TestARemovedReleaseLeadsToTheNewest: only the newest few releases stay on GitHub, and a computer that has not updated since still sets up hosts.
func TestARemovedReleaseLeadsToTheNewest(t *testing.T) {
	real := latestHTTP.Transport
	t.Cleanup(func() { latestHTTP.Transport = real })
	newest := "https://github.com/yldm-ai/kaji/releases/tag/v0.3.0.105"
	latestHTTP.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		if newest == "" {
			return nil, errors.New("no connection")
		}
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {newest}}, Body: http.NoBody}, nil
	})
	get := func(version string) (Release, error) {
		switch version {
		case "0.3.0.105", "0.3.0.104":
			return Release{Tag: "v" + version}, nil
		case "0.3.0.103":
			return Release{}, errors.New("timeout")
		}
		return Release{}, notPublished{version}
	}
	for version, want := range map[string]string{
		"0.3.0.104": "0.3.0.104",
		"0.2.6.107": "0.3.0.105",
		// Not out yet.
		"0.3.0.106": "",
		// An error that says nothing about whether it is there.
		"0.3.0.103": "",
	} {
		r, err := published(t.Context(), version, get)
		if want == "" && err == nil || want != "" && (err != nil || r.Version() != want) {
			t.Errorf("%s led to %q, %v; want %q", version, r.Tag, err, want)
		}
	}
	newest = ""
	var missing notPublished
	if _, err := published(t.Context(), "0.2.6.107", get); !errors.As(err, &missing) || missing.version != "0.2.6.107" {
		t.Errorf("without an answer about the newest release: %v", err)
	}
}

func TestFetchForAnotherPlatform(t *testing.T) {
	home := t.TempDir()
	payload := []byte("linux CLI")
	downloads := 0
	serve := payload
	real := releaseHTTP.Transport
	t.Cleanup(func() { releaseHTTP.Transport = real })
	releaseHTTP.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		downloads++
		if want := download + "v1.0.0.0/kaji-cli-linux-"; !strings.HasPrefix(req.URL.String(), want) {
			t.Errorf("requested %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(serve))}, nil
	})
	r := Release{Tag: "v1.0.0.0", SHA256: devrelease.Hash(payload), Size: int64(len(payload))}
	arm := sshtunnel.Platform{OS: "linux", Arch: "arm64"}
	got, err := r.fetch(t.Context(), home, arm)
	if err != nil {
		t.Fatal(err)
	}
	if got.Platform != arm || got.Version != "1.0.0.0" || got.SHA256 != r.SHA256 || got.Size != r.Size {
		t.Fatalf("fetched %+v", got)
	}
	if _, err = r.fetch(t.Context(), home, arm); err != nil || downloads != 1 {
		t.Fatalf("cached file: %d downloads, %v", downloads, err)
	}
	if intel, err := r.fetch(t.Context(), home, sshtunnel.Platform{OS: "linux", Arch: "amd64"}); err != nil || intel.Path == got.Path {
		t.Fatalf("platforms share a file: %+v, %v", intel, err)
	}
	if err = os.WriteFile(got.Path, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = r.fetch(t.Context(), home, arm); err != nil || downloads != 3 {
		t.Fatalf("a changed file must be downloaded again: %d downloads, %v", downloads, err)
	}
	serve = []byte("tampered")
	if err = os.Remove(got.Path); err != nil {
		t.Fatal(err)
	}
	if _, err = r.fetch(t.Context(), home, arm); err == nil {
		t.Fatal("accepted a file without the signed hash")
	}
	if left, err := os.ReadDir(filepath.Dir(got.Path)); err != nil || len(left) != 0 {
		t.Fatalf("a rejected download left %v, %v", left, err)
	}
}

// TestStalledDownloadEnds: a server that stops sending but keeps the connection must not keep the updater from ever looking again.
func TestStalledDownloadEnds(t *testing.T) {
	real := releaseHTTP.Transport
	t.Cleanup(func() { releaseHTTP.Transport = real })
	synctest.Test(t, func(t *testing.T) {
		releaseHTTP.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
			body, sent := io.Pipe()
			go func() {
				for range 10 {
					if _, err := sent.Write([]byte("slow ")); err != nil {
						return
					}
					time.Sleep(time.Minute)
				}
				<-req.Context().Done()
				sent.CloseWithError(req.Context().Err())
			}()
			return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
		})
		ctx, cancel := context.WithTimeout(t.Context(), 24*time.Hour)
		defer cancel()
		var got bytes.Buffer
		started := time.Now()
		_, err := Release{Tag: "v1.0.0.0", Size: 1 << 20}.write(ctx, &got, sshtunnel.Platform{OS: "linux", Arch: "arm64"})
		if !errors.Is(err, errStalled) || got.Len() != 50 || time.Since(started) > time.Hour {
			t.Fatalf("got %q after %s: %v", got.String(), time.Since(started), err)
		}
	})
}

// TestABrokenDownloadGoesOn: over a line that never stays up for the whole file, each connection brings the next part of it.
func TestABrokenDownloadGoesOn(t *testing.T) {
	payload := bytes.Repeat([]byte("kaji "), 1000)
	home := t.TempDir()
	real := releaseHTTP.Transport
	t.Cleanup(func() { releaseHTTP.Transport = real })
	broken := errors.New("stream error: PROTOCOL_ERROR")
	arm := sshtunnel.Platform{OS: "linux", Arch: "arm64"}
	r := Release{Tag: "v1.0.0.0", SHA256: devrelease.Hash(payload), Size: int64(len(payload))}
	synctest.Test(t, func(t *testing.T) {
		requests, dead := 0, false
		releaseHTTP.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
			requests++
			if dead && requests > 1 || !dead && requests%3 == 0 {
				return nil, errors.New("TLS handshake timeout")
			}
			rec := httptest.NewRecorder()
			http.ServeContent(rec, req, "", time.Time{}, bytes.NewReader(payload))
			resp := rec.Result()
			resp.Body = io.NopCloser(io.MultiReader(io.LimitReader(resp.Body, 700), iotest.ErrReader(broken)))
			return resp, nil
		})
		if got, err := r.fetch(t.Context(), home, arm); err != nil || got.SHA256 != r.SHA256 {
			t.Fatalf("%+v, %v after %d requests", got, err, requests)
		}
		// One that brings nothing more ends, with the reason.
		requests, dead = 0, true
		if _, err := r.fetch(t.Context(), t.TempDir(), arm); err == nil || requests != 1+resumeTries {
			t.Fatalf("%v after %d requests", err, requests)
		}
	})
}

func TestLatest(t *testing.T) {
	to := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if to != "" {
			w.Header().Set("Location", to)
			w.WriteHeader(http.StatusFound)
		}
	}))
	defer srv.Close()
	for location, want := range map[string]string{
		"https://github.com/yldm-ai/kaji/releases/tag/v0.1.1.12": "0.1.1.12",
		"https://github.com/yldm-ai/kaji/releases":               "",
		"https://github.com/yldm-ai/kaji/releases/tag/nightly":   "",
		"": "",
	} {
		to = location
		got, err := latest(t.Context(), srv.URL)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("redirect to %q: version %q, %v; want %q", location, got, err, want)
		}
	}
}
