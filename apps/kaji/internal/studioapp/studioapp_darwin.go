//go:build darwin && !ios

package studioapp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/nsgo-dev/nsgo/updater/component"
	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/packages/daemon/config"
)

var (
	targets = map[string]string{"arm64": "macos_arm64", "amd64": "macos_x64"}

	client = &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 10 {
			return errors.New("invalid redirect")
		}
		return nil
	}}
)

// Download gets the disk image of the newest Kaji Studio into home, the Kaji home ("" for the usual one), and returns its path. The image is checked against the list signed with key, and the app in it for our signature. progress hears the bytes that arrived, from another goroutine.
func Download(ctx context.Context, home string, key updatekey.PublicKey, progress func(loaded, total int64)) (string, error) {
	home, err := config.ResolveHomeDir(home)
	if err != nil {
		return "", err
	}
	data, err := read(ctx, Feed)
	if err != nil {
		return "", err
	}
	app := component.App{ID: appID, Target: targets[runtime.GOARCH], Kinds: []string{"dmg"}, ManifestURL: Feed}
	in, err := app.Newest(data, key)
	switch {
	case errors.Is(err, component.ErrNoInstaller):
		return "", ErrNone
	case err != nil:
		return "", err
	}
	dir := staging(home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path, err := in.Download(ctx, dir, progress)
	if err != nil {
		return "", err
	}
	if err := check(ctx, path); err != nil {
		return "", errors.Join(err, os.Remove(path))
	}
	return path, nil
}

func read(ctx context.Context, feed string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feed, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, ErrNone
	default:
		return nil, fmt.Errorf("the list of releases: %s", resp.Status)
	}
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err == nil && len(data) > limit {
		err = errors.New("the list of releases is too large")
	}
	return data, err
}

func staging(home string) string { return filepath.Join(home, "downloads", "studio") }

// Clean removes the disk images that Download left in home, once Kaji Studio is there.
func Clean(home string) {
	if home, err := config.ResolveHomeDir(home); err == nil {
		_ = os.RemoveAll(staging(home))
	}
}
