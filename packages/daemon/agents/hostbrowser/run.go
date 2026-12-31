//go:build !js

package hostbrowser

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
)

const (
	startTimeout = 30 * time.Second
	stopTimeout  = 5 * time.Second

	viewWidth, viewHeight = 1280, 800
)

// run is one run of the browser.
type run struct {
	// ctx belongs to an empty page that stays open as long as the browser runs; it ends with the browser.
	ctx context.Context
	// mu guards scopes. It is taken before Browser.mu.
	mu sync.Mutex
	// scopes are the pages, cookies and storage of each session, by its name.
	scopes map[string]context.Context
	cmd    *exec.Cmd
	// up is the user's own proxy, and signIn what the guards ask for while that one takes a password.
	up     upstream
	signIn *url.Userinfo
	// guards are the proxies of the scopes, by name. The one of Chrome itself, which belongs to no session, is own. r.mu guards the map.
	guards  map[string]*guard
	own     *guard
	ownPort func(uint16) bool
	// files is the folder for downloads.
	files string
	// unwatch ends what clears up when the daemon is killed.
	unwatch func()
}

func (r *run) alive() bool { return r != nil && r.ctx.Err() == nil }

// start runs the browser at path. Everything it writes goes into dir, an empty folder: its data, its temporary files and what pages give.
func start(path, dir string, ownPort func(uint16) bool, note func(ev any)) (*run, error) {
	profile, temp, files := filepath.Join(dir, "profile"), filepath.Join(dir, "tmp"), filepath.Join(dir, "files")
	for _, d := range []string{profile, temp, files} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return nil, err
		}
	}
	r := &run{scopes: map[string]context.Context{}, guards: map[string]*guard{}, files: files, unwatch: func() {}, up: upstreamOf(os.Getenv), ownPort: ownPort}
	if r.up.through != nil && r.up.through.User != nil {
		r.signIn = newSignIn()
	}
	var err error
	if r.own, err = newGuard(r.up, r.signIn, func() bool { return true }, ownPort); err != nil {
		return nil, err
	}
	said := &tail{}
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(path),
		chromedp.UserDataDir(profile),
		chromedp.WindowSize(viewWidth, viewHeight),
		// chromedp would run it without its sandbox as root. The pages are not Kaji's, so without a sandbox it does not run at all.
		chromedp.Flag("no-sandbox", false),
		chromedp.Flag("disable-crash-reporter", true),
		// With an empty folder it would load its components again at every start.
		chromedp.Flag("disable-component-update", true),
		// Chrome for macOS copies its own app into the user's temporary folder at every start, and leaves the copy there when it is killed.
		chromedp.Flag("disable-features", "Translate,BlinkGenPropertyTrees,MacAppCodeSignClone"),
		// chromedp lets every page open windows by itself, and nobody is there to close them.
		chromedp.Flag("disable-popup-blocking", false),
		chromedp.ProxyServer(r.own.address),
		chromedp.Flag("proxy-bypass-list", guardBypass),
		// WebRTC would otherwise send packets to any address without asking the proxy.
		chromedp.Flag("force-webrtc-ip-handling-policy", "disable_non_proxied_udp"),
		chromedp.Flag("webrtc-ip-handling-policy", "disable_non_proxied_udp"),
		chromedp.NoInheritEnv,
		chromedp.Env(environment(dir, temp)...),
		chromedp.CombinedOutput(said),
		chromedp.StartTimeout(startTimeout),
		chromedp.ModifyCmdFunc(func(cmd *exec.Cmd) {
			procgroup.KillOnCancel(cmd)
			endWithDaemon(cmd)
			r.cmd = cmd
		}),
	)
	silent := func(string, ...any) {}
	alloc, _ := chromedp.NewExecAllocator(context.Background(), opts...)
	r.ctx, _ = chromedp.NewContext(alloc, chromedp.WithLogf(silent), chromedp.WithErrorf(silent), chromedp.WithDebugf(silent))
	err = chromedp.Do(r.ctx)
	if err == nil && r.cmd != nil {
		r.unwatch, err = watch(r.cmd.Process.Pid, dir)
	}
	if err == nil {
		err = chromedp.ListenBrowser(r.ctx, note)
	}
	if err == nil {
		err = r.takeDownloads("")
	}
	if err != nil {
		r.stop()
		return nil, startError(err, said.String())
	}
	return r, nil
}

// startError says why the browser did not start, in the browser's own words where it gave a reason.
func startError(err error, said string) error {
	low := strings.ToLower(said)
	if strings.Contains(low, "no-sandbox") || strings.Contains(low, "no usable sandbox") || strings.Contains(low, "sandbox_host") {
		why := "Chrome could not start in its own sandbox on this host, and Kaji does not run it without one, because pages could then reach the rest of the host."
		if os.Getuid() == 0 {
			return errors.New(why + " Chrome has no sandbox for root: run the daemon as another user.")
		}
		return errors.New(why + " The system must let it create user namespaces; the package of Google Chrome from google.com/chrome brings what it needs for that.")
	}
	if line := lastLine(said); line != "" && !strings.Contains(err.Error(), line) {
		return fmt.Errorf("the browser of this host did not start: %w (%s)", err, line)
	}
	return fmt.Errorf("the browser of this host did not start: %w", err)
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	return strings.TrimSpace(s[strings.LastIndexByte(s, '\n')+1:])
}

// stop asks the browser to end, and ends it and everything it started when it does not.
func (r *run) stop() {
	ctx, cancel := context.WithTimeout(r.ctx, stopTimeout)
	defer cancel()
	_ = chromedp.Cancel(ctx)
	if r.cmd != nil {
		procgroup.Kill(r.cmd)
	}
	r.unwatch()
	r.own.close()
	r.mu.Lock()
	defer r.mu.Unlock()
	for name := range r.guards {
		r.closeGuard(name)
	}
}

// closeGuard ends the guard of a scope. r.mu is held.
func (r *run) closeGuard(name string) {
	if g := r.guards[name]; g != nil {
		g.close()
		delete(r.guards, name)
	}
}

// guardOf returns the guard of a scope, nil when it has none.
func (r *run) guardOf(name string) *guard {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.guards[name]
}

// scope returns the context whose pages keep their cookies and storage apart under name. A new one starts with the cookies that have returns, unless that says that the session has ended. publicOnly says whether its pages reach only the internet.
func (r *run) scope(name string, have func() ([]*network.CookieParam, bool), publicOnly func() bool) (context.Context, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cookies, lives := have()
	if !lives {
		return nil, errTabClosed
	}
	if ctx := r.scopes[name]; ctx != nil && ctx.Err() == nil {
		return ctx, nil
	}
	r.closeGuard(name)
	g, err := newGuard(r.up, r.signIn, publicOnly, r.ownPort)
	if err != nil {
		return nil, err
	}
	ctx, cancel := chromedp.NewContext(r.ctx, chromedp.WithNewBrowserContext(func(p *target.CreateBrowserContextParams) {
		p.ProxyServer, p.ProxyBypassList = g.address, guardBypass
	}))
	// The context lives as long as the scope, so it gets no deadline, but a browser that hangs must not keep r.mu.
	late := time.AfterFunc(startTimeout, func() { go cancel() })
	defer late.Stop()
	err = chromedp.Do(ctx)
	if err == nil {
		id := chromedp.FromContext(ctx).BrowserContextID
		if err = r.takeDownloads(id); err == nil {
			r.giveCookies(id, cookies)
		}
	}
	if err != nil {
		go cancel()
		g.close()
		return nil, err
	}
	r.scopes[name], r.guards[name] = ctx, g
	return ctx, nil
}

// endScope drops the pages, cookies and storage of a scope if really says so.
func (r *run) endScope(name string, really func() bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ctx := r.scopes[name]; really() && ctx != nil {
		delete(r.scopes, name)
		_ = chromedp.Cancel(ctx)
		r.closeGuard(name)
	}
}

// restScope is endScope for a session that goes on: keep gets the cookies it had.
func (r *run) restScope(name string, really func() bool, keep func([]*network.CookieParam)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ctx := r.scopes[name]
	if ctx == nil || !really() {
		return
	}
	cctx, cancel := context.WithTimeout(r.ctx, stopTimeout)
	defer cancel()
	if cookies, err := r.cookies(cctx, chromedp.FromContext(ctx).BrowserContextID); err == nil {
		keep(cookies)
	}
	delete(r.scopes, name)
	_ = chromedp.Cancel(ctx)
	r.closeGuard(name)
}

// eachScope gives the cookies of every scope to keep, as far as the browser still answers.
func (r *run) eachScope(keep func(name string, cookies []*network.CookieParam)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.ctx, stopTimeout)
	defer cancel()
	for name, scope := range r.scopes {
		if cookies, err := r.cookies(ctx, chromedp.FromContext(scope).BrowserContextID); err == nil {
			keep(name, cookies)
		}
	}
}

// takeDownloads puts the files that pages give into Kaji's own folder, each under its id.
func (r *run) takeDownloads(id cdp.BrowserContextID) error {
	yes := true
	_, err := chromedp.CallBrowser(r.ctx, browser.SetDownloadBehavior, browser.SetDownloadBehaviorParams{Behavior: browser.SetDownloadBehaviorBehaviorAllowAndName, BrowserContextID: id, DownloadPath: r.files, EventsEnabled: &yes})
	return err
}

// maxSocketPath is the longest path of a socket on macOS, which has the shortest one.
const maxSocketPath = 103

// environment is what the browser needs of the daemon's environment. The rest can hold keys of providers. Its temporary files go into temp and its reports of crashes into dir.
func environment(dir, temp string) []string {
	// Chrome's reports would otherwise land beside those of the user's own Chrome.
	out := []string{"BREAKPAD_DUMP_LOCATION=" + dir}
	// It makes a socket there, whose path the system limits. In a home with a very long path they stay in the usual folder.
	own := len(filepath.Join(temp, ".org.chromium.Chromium.XXXXXX", "SingletonSocket")) <= maxSocketPath
	if own {
		out = append(out, "TMPDIR="+temp, "MAC_CHROMIUM_TMPDIR="+temp)
	}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch {
		case name == "PATH", name == "HOME", name == "USER", name == "LOGNAME", name == "TZ", name == "LANG", name == "LANGUAGE",
			name == "TMPDIR" && !own, name == "XDG_RUNTIME_DIR", strings.HasPrefix(name, "LC_"), strings.HasPrefix(name, "FONTCONFIG_"):
			out = append(out, kv)
		}
	}
	return out
}

// tail keeps the end of what the browser prints.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - 8<<10; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}
