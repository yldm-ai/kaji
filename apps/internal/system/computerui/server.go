package computerui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

const (
	// port is tried first. The page keeps its settings by its origin, so they are only found again on the same port.
	port = 47613
	// cookie holds the secret that only the app's web view knows. Every program on the device can reach a loopback port.
	cookie = "kaji-ui"
	// readLimit is the daemon's largest message with room to spare.
	readLimit = 64 << 20
)

// Dial opens a connection to the computer and gives the credential for its hello.
type Dial func(ctx context.Context) (relay.Transport, string, error)

// Server serves one user interface at a time to the web view, and passes the page's connections on to the computer. The page never sees the credential.
type Server struct {
	store  *Store
	dial   Dial
	secret string
	ctx    context.Context
	stop   context.CancelFunc

	mu       sync.Mutex
	listener net.Listener
	http     *http.Server
	files    map[string]protocol.PhoneUIFile
}

func NewServer(store *Store, dial Dial) (*Server, error) {
	s := &Server{store: store, dial: dial, secret: rand.Text()}
	s.ctx, s.stop = context.WithCancel(context.Background())
	if err := s.Listen(); err != nil {
		s.stop()
		return nil, err
	}
	return s, nil
}

// Listen opens the port again, the same one if it can: iOS closes the ports of a suspended app.
func (s *Server) Listen() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	want := port
	if s.listener != nil {
		want = s.listener.Addr().(*net.TCPAddr).Port
		_ = s.listener.Close()
	}
	ln, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(want)))
	if err != nil {
		if ln, err = net.Listen("tcp4", "127.0.0.1:0"); err != nil {
			return err
		}
	}
	s.listener = ln
	if s.http == nil {
		s.http = &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	}
	go func() { _ = s.http.Serve(ln) }()
	return nil
}

// Show has the server answer with ui, and returns the address that opens it.
func (s *Server) Show(ui protocol.PhoneUI) string {
	files := make(map[string]protocol.PhoneUIFile, len(ui.Files))
	for _, f := range ui.Files {
		files[f.Path] = f
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files = files
	return "http://" + s.listener.Addr().String() + "/?key=" + s.secret + "&revision=" + ui.Revision
}

func (s *Server) Close() {
	s.stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.http.Close()
}

func (s *Server) knows(given string) bool {
	return subtle.ConstantTimeCompare([]byte(given), []byte(s.secret)) == 1
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	host, files := s.listener.Addr().String(), s.files
	s.mu.Unlock()
	// A web page elsewhere can point a name of its own at this device.
	if r.Host != host {
		http.Error(w, "unknown host", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/" && s.knows(r.URL.Query().Get("key")) {
		// With an age it outlives the web view's network process, which iOS ends while the app is out of sight. Without it a page that is still there could not connect any more.
		http.SetCookie(w, &http.Cookie{Name: cookie, Value: s.secret, Path: "/", MaxAge: 30 * 24 * 60 * 60, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if c, err := r.Cookie(cookie); err != nil || !s.knows(c.Value) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.URL.Path == "/ws" {
		s.connect(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	f, ok := files[name]
	if !ok {
		if path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		// A path without a file is a place in the app.
		f, name = files["index.html"], "index.html"
	}
	file, err := os.Open(s.store.file(f.SHA256))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	h := w.Header()
	if t := mime.TypeByExtension(path.Ext(name)); t != "" {
		h.Set("Content-Type", t)
	} else {
		h.Set("Content-Type", "application/octet-stream")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "frame-ancestors 'none'")
	// The files are on this device already, and the web view would keep each a second time.
	h.Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, time.Time{}, file)
}

// connect passes a socket of the page on to the computer. websocket.Accept refuses pages of another origin.
func (s *Server) connect(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	dialing, done := context.WithTimeout(ctx, 30*time.Second)
	to, credential, err := s.dial(dialing)
	done()
	if err != nil {
		http.Error(w, "the computer cannot be reached", http.StatusBadGateway)
		return
	}
	defer to.Close(websocket.StatusNormalClosure, "")
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(readLimit)
	go func() {
		defer cancel()
		first := true
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if first {
				if data, err = signIn(data, credential); err != nil {
					return
				}
				first = false
			}
			if to.Write(ctx, typ, data) != nil {
				return
			}
		}
	}()
	for {
		typ, data, err := to.Read(ctx)
		if err != nil {
			code, reason := websocket.StatusGoingAway, "the computer closed the connection"
			if closed, ok := errors.AsType[websocket.CloseError](err); ok && closed.Code != websocket.StatusNoStatusRcvd && closed.Code != websocket.StatusAbnormalClosure {
				code, reason = closed.Code, closed.Reason
			}
			_ = conn.Close(code, reason)
			return
		}
		if conn.Write(ctx, typ, data) != nil {
			return
		}
	}
}

// signIn puts the credential into a hello and leaves every other first message as it is: a tunnel has a ticket of its own.
func signIn(data []byte, credential string) ([]byte, error) {
	var hello map[string]jsontext.Value
	if err := jsonv2.Unmarshal(data, &hello); err != nil {
		return nil, err
	}
	if string(hello["type"]) != strconv.Quote(string(protocol.EnvelopeHello)) || credential == "" {
		return data, nil
	}
	token, err := jsonv2.Marshal(credential)
	if err != nil {
		return nil, err
	}
	hello["authToken"] = token
	return jsonv2.Marshal(hello)
}
