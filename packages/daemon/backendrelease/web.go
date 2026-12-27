//go:build !js && !ios && !android

package backendrelease

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/updater/component"
	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

const (
	// WebIndex is the signed list of the web app in a release. Only a release that builds the desktop app builds the web app; the releases after it carry both on, so the web app can be older than the daemon.
	WebIndex   = "kaji-web.yaml"
	webApp     = "dev.yldm.kaji.web.p"
	webMaxSize = 256 << 20
)

// ErrNoWebApp is why a daemon has no web app to fetch: its release has none, or none that speaks a protocol the daemon knows.
var ErrNoWebApp = errors.New("there is no web app for this version of kaji yet")

// WebApp is the web app of a release, the build of apps/kaji for the browser as a zip archive.
type WebApp struct {
	Version  string
	Protocol int
	SHA256   string
	Size     int64
	binary   component.Binary
}

// Web returns the web app that release version offers, or ErrNoWebApp.
func Web(ctx context.Context, version string) (WebApp, error) {
	data, tag, err := signedList(ctx, version, WebIndex)
	if missing := (notPublished{}); errors.As(err, &missing) {
		return WebApp{}, fmt.Errorf("%w: release %s has none", ErrNoWebApp, version)
	}
	if err != nil {
		return WebApp{}, err
	}
	key, err := parsePublicKey()
	if err != nil {
		return WebApp{}, err
	}
	return verifyWeb(data, tag, key)
}

func verifyWeb(data []byte, tag string, key updatekey.PublicKey) (WebApp, error) {
	// These only say what to ask the verified list for.
	var list struct{ App, Version string }
	if err := yaml.Unmarshal(data, &list); err != nil {
		return WebApp{}, err
	}
	number, _ := strings.CutPrefix(list.App, webApp)
	speaks, err := strconv.Atoi(number)
	if err != nil {
		return WebApp{}, fmt.Errorf("%s lists %q, which is no web app of kaji", WebIndex, list.App)
	}
	// The archive is the same for every computer. NSGo lists files by the system they run on, so the list names it for each.
	req := component.Request{App: list.App, Version: list.Version, Target: "linux_x64", ManifestURL: download + tag + "/" + WebIndex}
	binary, err := req.Verify(data, key)
	if err != nil {
		return WebApp{}, err
	}
	if !WebFits(speaks) {
		return WebApp{}, fmt.Errorf("%w: the newest is %s and speaks protocol %d, this version needs %d or later", ErrNoWebApp, list.Version, speaks, protocol.MinProtocolVersion)
	}
	if binary.Size() > webMaxSize {
		return WebApp{}, errors.New("oversized web app")
	}
	return WebApp{Version: list.Version, Protocol: speaks, SHA256: binary.SHA256(), Size: binary.Size(), binary: binary}, nil
}

// WebFits reports whether this daemon serves a web app that speaks protocol version speaks. One that is newer than the daemon would find a daemon that is too old, so it does not fit either.
func WebFits(speaks int) bool {
	return speaks >= protocol.MinProtocolVersion && speaks <= protocol.ProtocolVersion
}

// Download puts the verified archive into dir and returns its path. The caller removes it.
func (w WebApp) Download(ctx context.Context, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return w.binary.Download(ctx, dir)
}
