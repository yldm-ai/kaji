//go:build !js

// Package uilink is how the kaji command reaches a running desktop app on the same computer: HTTP on a Unix socket that only the user can open.
//
// macOS gives its Screen Recording and Accessibility permissions to a program, and the command is another program after each rollout. The app is not, so it does for the command what needs them.
//
// Note: why the app does it: see .agents/notes/implemented/bug-fix/2026-12-26-the-app-does-what-kaji-ui-may-not.md.
package uilink

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
)

var (
	uiJSONMarshalOpts   = jsonv1.DefaultOptionsV1()
	uiJSONUnmarshalOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsonv1.ReportErrorsWithLegacySemantics(false),
	)
)

type pooledUIEncoder struct {
	buf bytes.Buffer
	enc *jsontext.Encoder
}

var uiEncPool = sync.Pool{
	New: func() any {
		p := &pooledUIEncoder{}
		p.buf.Grow(512)
		p.enc = jsontext.NewEncoder(&p.buf, uiJSONMarshalOpts)
		return p
	},
}

func (p *pooledUIEncoder) encode(v any) ([]byte, error) {
	p.buf.Reset()
	p.enc.Reset(&p.buf, uiJSONMarshalOpts)
	if err := jsonv2.MarshalEncode(p.enc, v); err != nil {
		return nil, err
	}
	raw := p.buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	return raw, nil
}

func putUIEncoder(p *pooledUIEncoder) {
	if p.buf.Cap() > 256*1024 {
		return
	}
	p.buf.Reset()
	uiEncPool.Put(p)
}

// DirectEnv marks a kaji command that the app runs, which must not ask the app again.
const DirectEnv = "KAJI_UI_DIRECT"

const (
	dialTimeout = 2 * time.Second
	maxRequest  = 1 << 20
	maxAnswer   = 256 << 20
)

// ErrNoLink reports an app that does not listen or does not know the request, as an older one.
var ErrNoLink = errors.New("the Kaji app does not take requests from the kaji command")

// Command is a kaji ui command for one window. Flags are complete, as in --name=Settings.
type Command struct {
	Window int      `json:"window"`
	Op     string   `json:"op"`
	Args   []string `json:"args,omitempty"`
	Flags  []string `json:"flags,omitempty"`
	Stdin  string   `json:"stdin,omitempty"`
}

// Result is what a command wrote and its exit code.
type Result struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
	Code   int    `json:"code"`
}

// Bounds is a place in points, from the top left of the window.
type Bounds struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Element is a control as kaji ui tree lists it. Path is its place in the tree: "0" is the window and "0.2" the third control in it.
type Element struct {
	Path     string   `json:"path"`
	Role     string   `json:"role"`
	ID       string   `json:"id,omitempty"`
	Name     string   `json:"name,omitempty"`
	Value    string   `json:"value,omitempty"`
	Bounds   Bounds   `json:"bounds"`
	Focused  bool     `json:"focused,omitempty"`
	Disabled bool     `json:"disabled,omitempty"`
	Selected bool     `json:"selected,omitempty"`
	Expanded bool     `json:"expanded,omitempty"`
	Actions  []string `json:"actions,omitempty"`
}

// App answers the requests, each on a goroutine of its own.
type App interface {
	// Windows returns the window numbers of the app.
	Windows() []int
	// Screenshot returns a PNG of a window.
	Screenshot(ctx context.Context, window int) ([]byte, error)
	// Tree returns the controls of a window, parents first, and their values when values is set, but never that of a password field.
	Tree(ctx context.Context, window int, values bool) ([]Element, error)
	Run(ctx context.Context, c Command) (Result, error)
}

// Dir is the folder of the sockets. It comes from the user's account and not from $HOME or $TMPDIR, which differ between an app and a shell over SSH.
func Dir() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	return filepath.Join(u.HomeDir, "Library", "Application Support", "Kaji", "ui"), nil
}

func socket(dir string, pid int) string { return filepath.Join(dir, strconv.Itoa(pid)+".sock") }

// Serve answers requests to this process below dir until stop is called.
func Serve(dir string, app App) (stop func(), err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// The folder is what keeps others out: the socket gets its own mode only after it exists.
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	removeStale(dir)
	path := socket(dir, os.Getpid())
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	srv := &http.Server{Handler: handler(app), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	return func() { _ = srv.Close() }, nil
}

// removeStale removes the sockets of apps that ended without doing it.
func removeStale(dir string) {
	paths, _ := filepath.Glob(filepath.Join(dir, "*.sock"))
	for _, path := range paths {
		c, err := net.DialTimeout("unix", path, dialTimeout)
		if err == nil {
			_ = c.Close()
		} else if refused(err) {
			_ = os.Remove(path)
		}
	}
}

func handler(app App) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /windows", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, app.Windows())
	})
	mux.HandleFunc("POST /screenshot", func(w http.ResponseWriter, r *http.Request) {
		window, err := strconv.Atoi(r.URL.Query().Get("window"))
		if err != nil {
			http.Error(w, "expected a window number", http.StatusBadRequest)
			return
		}
		png, err := app.Screenshot(r.Context(), window)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	})
	mux.HandleFunc("GET /tree", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		window, err := strconv.Atoi(q.Get("window"))
		if err != nil {
			http.Error(w, "expected a window number", http.StatusBadRequest)
			return
		}
		tree, err := app.Tree(r.Context(), window, q.Get("values") == "true")
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		answer(w, tree)
	})
	mux.HandleFunc("POST /command", func(w http.ResponseWriter, r *http.Request) {
		var c Command
		if err := jsonv2.UnmarshalRead(http.MaxBytesReader(w, r.Body, maxRequest), &c, uiJSONUnmarshalOpts); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		res, err := app.Run(r.Context(), c)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		answer(w, res)
	})
	return mux
}

func answer(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	p := uiEncPool.Get().(*pooledUIEncoder)
	if raw, err := p.encode(v); err == nil {
		_, _ = w.Write(raw)
	}
	putUIEncoder(p)
}

// Client asks the app with one process ID.
type Client struct{ http *http.Client }

// Dial returns a client for the app pid below dir. It connects with the first request.
func Dial(dir string, pid int) *Client {
	path := socket(dir, pid)
	return &Client{&http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: dialTimeout}
			c, err := d.DialContext(ctx, "unix", path)
			if err != nil && (errors.Is(err, os.ErrNotExist) || refused(err)) {
				return nil, ErrNoLink
			}
			return c, err
		},
	}}}
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://kaji"+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if e, ok := errors.AsType[*url.Error](err); ok {
			err = e.Err
		}
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return data, nil
	case http.StatusNotFound:
		return nil, ErrNoLink
	case http.StatusUnprocessableEntity:
		return nil, errors.New(strings.TrimSpace(string(data)))
	}
	return nil, fmt.Errorf("the Kaji app answered %s: %s", resp.Status, strings.TrimSpace(string(data)))
}

// Windows returns the window numbers of the app.
func (c *Client) Windows(ctx context.Context) ([]int, error) {
	data, err := c.do(ctx, http.MethodGet, "/windows", nil)
	if err != nil {
		return nil, err
	}
	var out []int
	return out, jsonv2.Unmarshal(data, &out, uiJSONUnmarshalOpts)
}

// Screenshot returns a PNG of a window.
func (c *Client) Screenshot(ctx context.Context, window int) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/screenshot?window="+strconv.Itoa(window), nil)
}

// Tree returns the controls of a window.
func (c *Client) Tree(ctx context.Context, window int, values bool) ([]Element, error) {
	data, err := c.do(ctx, http.MethodGet, fmt.Sprintf("/tree?window=%d&values=%t", window, values), nil)
	if err != nil {
		return nil, err
	}
	var out []Element
	return out, jsonv2.Unmarshal(data, &out, uiJSONUnmarshalOpts)
}

// Run has the app run a command.
func (c *Client) Run(ctx context.Context, cmd Command) (Result, error) {
	// Not from the pool: the transport may still read the body once the call has ended.
	body, err := jsonv2.Marshal(&cmd, uiJSONMarshalOpts)
	if err != nil {
		return Result{}, err
	}
	var res Result
	data, err := c.do(ctx, http.MethodPost, "/command", body)
	if err != nil {
		return res, err
	}
	return res, jsonv2.Unmarshal(data, &res, uiJSONUnmarshalOpts)
}
