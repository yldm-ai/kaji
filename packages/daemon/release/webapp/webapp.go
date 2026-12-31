//go:build !js && !ios && !android

// Package webapp fetches the web app for a daemon whose binary carries none, and serves it. A release that has it has it as a signed file of its own beside the binaries, so only computers that turn it on download it.
package webapp

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/webui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// A release is often published minutes after its daemon runs, so the first tries come soon.
	firstRetry = time.Minute
	lastRetry  = time.Hour
	// downloadLimit ends a download that got stuck.
	downloadLimit = 30 * time.Minute
	// maxUnpacked bounds what the archive may take on the disk.
	maxUnpacked = 1 << 30
)

// installed says which web app lies in the folder it names.
type installed struct {
	Folder   string `json:"folder"`
	Version  string `json:"version"`
	Protocol int    `json:"protocol"`
	SHA256   string `json:"sha256"`
}

// App is the web app of one daemon.
type App struct {
	dir     string
	version string
	log     *slog.Logger
	find    func(ctx context.Context, version string) (backendrelease.WebApp, error)
	// fetch downloads a web app into dir and returns the archive's path.
	fetch func(ctx context.Context, app backendrelease.WebApp, dir string) (string, error)

	// change is held while the app is turned on or off.
	change sync.Mutex
	stop   func()

	mu      sync.RWMutex
	status  protocol.WebUIStatus
	handler http.Handler
}

// New returns the web app of the daemon that keeps its data in home. version is the daemon's release, or "" for a development build, which has none.
func New(home, version string, log *slog.Logger) *App {
	return &App{dir: filepath.Join(home, "web-app"), version: version, log: log, find: backendrelease.Web,
		fetch: func(ctx context.Context, app backendrelease.WebApp, dir string) (string, error) {
			return app.Download(ctx, dir)
		}}
}

// Turn starts or stops serving the web app. It returns at once; the download goes on beside it.
func (a *App) Turn(on bool) {
	a.change.Lock()
	defer a.change.Unlock()
	if on == (a.stop != nil) {
		return
	}
	if !on {
		a.stop()
		a.stop = nil
		a.set(nil, protocol.WebUIStatus{})
		return
	}
	have := a.load()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.stop = func() { cancel(); <-done }
	go func() {
		defer close(done)
		a.keep(ctx, have)
	}()
}

// Status says what the web app does.
func (a *App) Status() protocol.WebUIStatus {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.status
}

// Handler returns what serves the web app, or nil while there is none.
func (a *App) Handler() http.Handler {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.handler
}

func (a *App) set(h http.Handler, s protocol.WebUIStatus) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.handler, a.status = h, s
}

// problem adds why the web app of this version is missing, and leaves one that is served as it is.
func (a *App) problem(state string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status.Error = err.Error()
	if a.handler == nil {
		a.status.State = state
	}
}

func (a *App) record() string { return filepath.Join(a.dir, "installed.json") }

var webappJSONUnmarshalOpts = jsonv2.JoinOptions(
	jsonv1.DefaultOptionsV1(),
	jsonv1.ReportErrorsWithLegacySemantics(false),
)

// load serves what an earlier daemon fetched, when this one still speaks its protocol.
func (a *App) load() installed {
	a.set(nil, protocol.WebUIStatus{State: protocol.WebUIFetching})
	var have installed
	data, err := os.ReadFile(a.record())
	if err != nil || jsonv2.Unmarshal(data, &have, webappJSONUnmarshalOpts) != nil || !filepath.IsLocal(have.Folder) || !backendrelease.WebFits(have.Protocol) {
		return installed{}
	}
	if err := a.serve(have); err != nil {
		a.log.Warn("the web app has to be fetched again", "error", err)
		return installed{}
	}
	return have
}

func (a *App) serve(have installed) error {
	assets, err := webui.Dir(filepath.Join(a.dir, have.Folder))
	if err != nil {
		return err
	}
	a.set(webui.Handler(assets), protocol.WebUIStatus{State: protocol.WebUIReady, Version: have.Version})
	return nil
}

// keep looks for the web app of this daemon's release until it is there. A release never changes, so that is once.
func (a *App) keep(ctx context.Context, have installed) {
	if a.version == "" {
		a.problem(protocol.WebUIMissing, errors.New("a development build of kaji has no web app"))
		return
	}
	for wait := firstRetry; ; wait = min(2*wait, lastRetry) {
		err := a.update(ctx, have)
		if err == nil || ctx.Err() != nil {
			return
		}
		state := protocol.WebUIFailed
		if errors.Is(err, backendrelease.ErrNoWebApp) {
			state = protocol.WebUIMissing
		}
		if a.Status().Error != err.Error() {
			a.log.Warn("no new web app", "error", err)
		}
		a.problem(state, err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (a *App) update(ctx context.Context, have installed) error {
	app, err := a.find(ctx, a.version)
	if err != nil {
		return err
	}
	// An older one never takes the place of a newer one that fits, such as after a downgrade of the daemon.
	if app.SHA256 == have.SHA256 || have.Version != "" && !backendrelease.Newer(app.Version, have.Version) {
		return a.serve(have)
	}
	ctx, cancel := context.WithTimeout(ctx, downloadLimit)
	defer cancel()
	archive, err := a.fetch(ctx, app, a.dir)
	if err != nil {
		return fmt.Errorf("download the web app: %w", err)
	}
	defer os.Remove(archive)
	next := installed{Folder: app.Version + "-" + app.SHA256[:12], Version: app.Version, Protocol: app.Protocol, SHA256: app.SHA256}
	temp, err := os.MkdirTemp(a.dir, ".unpack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	if err := unpack(archive, temp); err != nil {
		return fmt.Errorf("unpack the web app: %w", err)
	}
	folder := filepath.Join(a.dir, next.Folder)
	if err := os.RemoveAll(folder); err != nil {
		return err
	}
	if err := os.Rename(temp, folder); err != nil {
		return err
	}
	if err := a.serve(next); err != nil {
		return err
	}
	if err := devrelease.WriteJSON(a.record(), next); err != nil {
		return err
	}
	a.log.Info("the web app is ready", "version", next.Version)
	a.prune(next.Folder)
	return nil
}

// prune removes every other web app and what an interrupted download left.
func (a *App) prune(keep string) {
	entries, _ := os.ReadDir(a.dir)
	for _, e := range entries {
		if e.Name() != keep && e.Name() != filepath.Base(a.record()) {
			_ = os.RemoveAll(filepath.Join(a.dir, e.Name()))
		}
	}
}

// link is os.Link. Tests replace it.
var link = os.Link

// unpack writes the files of a zip archive below dir.
func unpack(archive, dir string) error {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer r.Close()
	left := int64(maxUnpacked)
	for _, f := range r.File {
		if !filepath.IsLocal(f.Name) {
			return fmt.Errorf("unexpected path %q", f.Name)
		}
		path := filepath.Join(dir, f.Name)
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(path, 0o700); err != nil {
				return err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			return fmt.Errorf("%q is not a file", f.Name)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		n, err := unpackFile(f, path, left)
		if err != nil {
			return err
		}
		left -= n
		// NSGo's loader asks for the .gzip copy of a large file, and the handler looks for .gz to serve the file itself. Both have the same bytes, so the archive holds one.
		if plain, ok := strings.CutSuffix(path, ".gzip"); ok {
			if link(path, plain+".gz") != nil {
				// Some file systems have no links.
				if n, err = unpackFile(f, plain+".gz", left); err != nil {
					return err
				}
				left -= n
			}
		}
	}
	return nil
}

func unpackFile(f *zip.File, path string, limit int64) (int64, error) {
	from, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer from.Close()
	to, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(to, io.LimitReader(from, limit+1))
	if err == nil && n > limit {
		err = errors.New("the archive is too large")
	}
	return n, errors.Join(err, to.Close())
}
