package state

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
)

// webFolder serves the web page at one folder of a workspace to the browser, from this device's loopback address, and reads each file from the workspace's computer as it is asked for.
//
// A page can read what comes from its own address, so its scripts get only what lies in the folder of the page and below. Around that, in the rest of the workspace, a page finds the styles, scripts, fonts and media it shows and the pages it links to. Hidden files, where secrets are kept, are never served.
type webFolder struct {
	root string // the workspace's folder on its computer
	base string // the page's folder, a slash path from root, "." for root itself
	// token is what a request has to know, as other programs and other web pages can reach the address too. The first request has it in its address and gets it back as a cookie.
	token string
	open  func(ctx context.Context, rel string) (io.ReadSeekCloser, error)
}

const webFolderParam = "kaji"

// webFolderBeside are the kinds of request (Sec-Fetch-Dest) that a page may make for a file outside its folder: none of them lets its scripts read the file.
var webFolderBeside = []string{"document", "style", "script", "image", "font", "audio", "video", "track"}

// webTypes are the types a page does not work without. What a system says about them is not always right: on Windows other programs change it.
var webTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".json": "application/json", ".svg": "image/svg+xml", ".wasm": "application/wasm", ".woff2": "font/woff2", ".woff": "font/woff", ".webp": "image/webp", ".avif": "image/avif",
}

func (w *webFolder) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Set("Cache-Control", "no-store")
	port := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr).Port
	// A name that leads to this device is how a page of the internet would ask.
	if r.Host != net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) {
		http.Error(rw, "wrong host", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(rw, "read only", http.StatusMethodNotAllowed)
		return
	}
	// Cookies do not tell ports apart.
	name := "kaji-files-" + strconv.Itoa(port)
	if q := r.URL.Query(); w.knows(q.Get(webFolderParam)) {
		http.SetCookie(rw, &http.Cookie{Name: name, Value: w.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		q.Del(webFolderParam)
		w.redirect(rw, r, r.URL.Path, q.Encode())
		return
	}
	if c, err := r.Cookie(name); err != nil || !w.knows(c.Value) {
		http.Error(rw, "not allowed", http.StatusForbidden)
		return
	}
	rel := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if strings.HasSuffix(r.URL.Path, "/") {
		rel = path.Join(rel, "index.html")
	}
	if slices.ContainsFunc(strings.Split(rel, "/"), func(part string) bool { return strings.HasPrefix(part, ".") }) {
		http.NotFound(rw, r)
		return
	}
	inside := w.base == "." || strings.HasPrefix(rel, w.base+"/")
	dest := r.Header.Get("Sec-Fetch-Dest")
	var file io.ReadSeekCloser
	err := errors.New("outside the page's folder")
	if inside || slices.Contains(webFolderBeside, dest) {
		file, err = w.open(r.Context(), rel)
	}
	if err != nil && !inside && !errors.Is(err, errForwardOffline) {
		// A site that was built to stand at the top of a server names its files from there.
		if file, err = w.open(r.Context(), path.Join(w.base, rel)); err == nil && dest == "document" {
			_ = file.Close()
			w.redirect(rw, r, "/"+path.Join(w.base, rel), r.URL.RawQuery)
			return
		}
	}
	switch {
	case errors.Is(err, errForwardOffline):
		http.Error(rw, err.Error(), http.StatusServiceUnavailable)
		return
	case err != nil:
		http.NotFound(rw, r)
		return
	}
	defer file.Close()
	ext := strings.ToLower(path.Ext(rel))
	kind := webTypes[ext]
	if kind == "" {
		kind = mime.TypeByExtension(ext)
	}
	if kind != "" {
		rw.Header().Set("Content-Type", kind)
	}
	http.ServeContent(rw, r, "", time.Time{}, file)
}

func (w *webFolder) knows(token string) bool {
	return subtle.ConstantTimeCompare([]byte(token), []byte(w.token)) == 1
}

// redirect leads to another path of this server.
func (w *webFolder) redirect(rw http.ResponseWriter, r *http.Request, to, query string) {
	// Two slashes at the start would name another server.
	u := url.URL{Path: "/" + strings.TrimLeft(to, "/"), RawQuery: query}
	http.Redirect(rw, r, u.String(), http.StatusFound)
}

type wholeFile struct{ *bytes.Reader }

func (wholeFile) Close() error { return nil }

type partFile struct {
	io.ReadSeekCloser
	file *HostFile
}

func (p partFile) Close() error { p.file.Close(); return nil }

// openWebFile opens the file at rel in the folder root of cl's computer. The first request brings a small file whole, or the start and the size of a large one.
func openWebFile(ctx context.Context, cl *client.Client, root, rel string) (io.ReadSeekCloser, error) {
	if !cl.ServerInfo().Features.FileRanges {
		data, err := cl.DownloadFile(ctx, root, rel)
		if err != nil {
			return nil, err
		}
		return wholeFile{bytes.NewReader(data)}, nil
	}
	data, size, err := cl.DownloadFileRange(ctx, root, rel, 0, hostFileBlock)
	if err != nil {
		return nil, err
	}
	if size <= int64(len(data)) {
		return wholeFile{bytes.NewReader(data)}, nil
	}
	f, err := OpenHostFile(cl, root, rel, size)
	if err != nil {
		return nil, err
	}
	return partFile{f.Reader(ctx), f}, nil
}

// fileAddress is the address the browser shows for a file at a full path of the workspace's computer.
func fileAddress(full string) string {
	full = strings.ReplaceAll(full, `\`, "/")
	return (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(full, "/")}).String()
}

// webFile finds the file of a file address in one of folders, the deepest that holds it, and its slash path from there.
func webFile(u *url.URL, folders []string) (root, rel string, ok bool) {
	if u.Host != "" && u.Host != "localhost" {
		return "", "", false
	}
	for _, dir := range folders {
		at, err := url.Parse(fileAddress(dir))
		if err != nil || len(dir) <= len(root) {
			continue
		}
		if below, in := strings.CutPrefix(path.Clean(u.Path), strings.TrimSuffix(path.Clean(at.Path), "/")+"/"); in {
			root, rel, ok = dir, below, true
		}
	}
	if ok && strings.HasSuffix(u.Path, "/") {
		rel += "/"
	}
	return root, rel, ok
}

// workspaceFolders are the folders of all open workspaces.
func (s *AppState) workspaceFolders() []string {
	var folders []string
	for _, w := range s.Workspaces.GetUntracked() {
		if !w.Archived && w.Cwd != "" {
			folders = append(append(folders, w.Cwd), w.ExtraDirs...)
		}
	}
	return folders
}

// fileSource is source for the address of a file on host, "" for this device: a loopback address of this device, where the tab finds the file's folder.
func (b *BrowserState) fileSource(id, host string, u *url.URL) (src, needs string) {
	root, rel, ok := webFile(u, b.app.workspaceFolders())
	if !ok && b.folders[id] != "" {
		// The workspaces are not known yet while the app is still connecting.
		root, rel, ok = webFile(u, []string{b.folders[id]})
	}
	if !ok || runtime.GOOS == "js" {
		b.app.NotifyError(locales.BrowserFileElsewhere(b.app.Scope))
		return "", ""
	}
	b.folders[id] = root
	base := path.Dir(rel)
	if strings.HasSuffix(rel, "/") {
		base = path.Clean(rel)
	}
	server := host
	if server == "" {
		server = "local"
	}
	f, err := b.forwardFolder(id, server, root, base)
	if err != nil {
		b.app.NotifyError(err.Error())
		return "", host
	}
	q := u.Query()
	q.Set(webFolderParam, f.files.token)
	to := url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(f.local)), Path: "/" + rel, RawQuery: q.Encode(), Fragment: u.Fragment}
	return to.String(), host
}

// forwardFolder is the server of a tab for the pages in base below root. A tab has one for each folder it opened a page in, and keeps it as long as it is open.
func (b *BrowserState) forwardFolder(id, host, root, base string) (*browserForward, error) {
	for _, f := range b.forwards[id] {
		if f.files != nil && f.host == host && f.files.root == root && f.files.base == base {
			return f.browserForward, nil
		}
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("no address on this device: %w", err)
	}
	f := &browserForward{app: b.app, host: host, local: ln.Addr().(*net.TCPAddr).Port, listener: ln}
	f.files = &webFolder{root: root, base: base, token: rand.Text(), open: func(ctx context.Context, rel string) (io.ReadSeekCloser, error) {
		waited, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		cl, err := f.connection(waited)
		if err != nil {
			return nil, err
		}
		return openWebFile(ctx, cl, root, rel)
	}}
	f.ctx, f.cancel = context.WithCancel(context.Background())
	go f.serve(ln)
	b.forwards[id] = append(b.forwards[id], shownForward{f, ""})
	return f, nil
}

// pageFile is the file address of a page that f serves at u.
func (f *browserForward) pageFile(u *url.URL) string {
	q := u.Query()
	q.Del(webFolderParam)
	at, err := url.Parse(fileAddress(f.files.root))
	if err != nil {
		return u.String()
	}
	at.Path = strings.TrimSuffix(at.Path, "/") + u.Path
	at.RawQuery, at.Fragment = q.Encode(), u.Fragment
	return at.String()
}

// WebPageFile reports whether the browser can show the file as a page.
func WebPageFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm", ".xhtml":
		return runtime.GOOS != "js"
	}
	return false
}

// OpenFileInBrowser shows a file of the open workspace as the web page it is. rel is its path in the workspace, or a full path.
func (s *AppState) OpenFileInBrowser(rel string) {
	ws := s.SelectedWorkspace()
	if ws == nil {
		return
	}
	full := strings.ReplaceAll(rel, `\`, "/")
	if !isHostPath(full) {
		full = path.Join(strings.ReplaceAll(ws.Cwd, `\`, "/"), full)
	}
	s.OpenInBrowserTab(fileAddress(full))
}
