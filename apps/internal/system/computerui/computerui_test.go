//go:build !js && !ios && !android

package computerui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

func iface(revision string, files map[string]string) protocol.PhoneUI {
	ui := protocol.PhoneUI{Revision: revision, Contract: protocol.PhoneUIContract}
	for path, text := range files {
		sum := sha256.Sum256([]byte(text))
		ui.Files = append(ui.Files, protocol.PhoneUIFile{Path: path, Size: int64(len(text)), SHA256: hex.EncodeToString(sum[:])})
	}
	return ui
}

func reader(files map[string]string, read *[]string) func(context.Context, protocol.PhoneUIFile, io.Writer) error {
	return func(_ context.Context, f protocol.PhoneUIFile, w io.Writer) error {
		*read = append(*read, f.Path)
		_, err := io.WriteString(w, files[f.Path])
		return err
	}
}

func TestKeepsWhatArrivedWhole(t *testing.T) {
	s, one := NewStore(t.TempDir()), map[string]string{"index.html": "one", "bell.wav": "ring"}
	var read []string
	if err := s.Keep(t.Context(), "studio", iface("1", one), reader(one, &read)); err != nil {
		t.Fatal(err)
	}
	if ui, ok := s.Load("studio"); !ok || ui.Revision != "1" || len(read) != 2 {
		t.Fatalf("kept %+v (%v) after reading %v", ui, ok, read)
	}
	if _, ok := s.Load("laptop"); ok {
		t.Error("another computer has the interface of the first")
	}

	// Only the file that changed is downloaded, and a damaged one changes nothing.
	two := map[string]string{"index.html": "two", "bell.wav": "ring"}
	read = nil
	if err := s.Keep(t.Context(), "studio", iface("2", two), reader(map[string]string{"index.html": "tw0"}, &read)); err == nil {
		t.Error("a damaged file was kept")
	}
	if ui, ok := s.Load("studio"); !ok || ui.Revision != "1" || len(read) != 1 {
		t.Errorf("after a damaged download: %+v (%v), read %v", ui, ok, read)
	}
	if err := s.Keep(t.Context(), "studio", iface("2", two), reader(two, &read)); err != nil {
		t.Fatal(err)
	}

	// The page that shows keeps its files until the next one is loaded.
	old, bell := iface("1", one), iface("", map[string]string{"index.html": "one"}).Files[0].SHA256
	s.Tidy(old)
	if _, err := os.Stat(s.file(bell)); err != nil {
		t.Errorf("a file of the page that shows: %v", err)
	}
	s.Tidy(protocol.PhoneUI{})
	if _, err := os.Stat(s.file(bell)); !os.IsNotExist(err) {
		t.Errorf("a file that nothing has: %v", err)
	}
	if ui, ok := s.Load("studio"); !ok || ui.Revision != "2" {
		t.Errorf("after tidying: %+v (%v)", ui, ok)
	}
	s.Drop("studio")
	if _, ok := s.Load("studio"); ok {
		t.Error("the interface is there after it was dropped")
	}
}

func TestRefusesWhatAComputerMustNotSend(t *testing.T) {
	fine := func() protocol.PhoneUI { return iface("1", map[string]string{"index.html": "one"}) }
	outside, large, odd, later, blank := fine(), fine(), fine(), fine(), fine()
	outside.Files = append(outside.Files, iface("", map[string]string{"../evil": "x"}).Files...)
	large.Files[0].Size = protocol.MaxPhoneUIBytes + 1
	odd.Files[0].SHA256 = "../../evil"
	later.Contract++
	blank.Files[0].Path = "other.html"
	for name, ui := range map[string]protocol.PhoneUI{"a path outside": outside, "a large file": large, "a hash that is a path": odd, "a later contract": later, "no page": blank} {
		s := NewStore(t.TempDir())
		err := s.Keep(t.Context(), "studio", ui, func(context.Context, protocol.PhoneUIFile, io.Writer) error { return nil })
		if err == nil {
			t.Errorf("%s was taken", name)
		}
		if name == "a later contract" && !errors.Is(err, ErrTooNew) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestServesThePageToTheAppOnly(t *testing.T) {
	// The computer answers with the first message that it got.
	computer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			typ, data, err := conn.Read(r.Context())
			if err != nil || conn.Write(r.Context(), typ, data) != nil {
				return
			}
		}
	}))
	defer computer.Close()
	store, files := NewStore(t.TempDir()), map[string]string{"index.html": "<p>page</p>", "app.wasm.gzip": "packed"}
	var read []string
	ui := iface("1", files)
	if err := store.Keep(t.Context(), "studio", ui, reader(files, &read)); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(store, func(ctx context.Context) (relay.Transport, string, error) {
		conn, _, err := websocket.Dial(ctx, computer.URL, nil)
		return relay.RawTransport{Conn: conn}, "secret-credential", err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	start := s.Show(ui)
	base := start[:strings.Index(start, "/?")]

	stranger := &http.Client{Timeout: 10 * time.Second}
	for _, path := range []string{"/", "/ws", "/?key=wrong"} {
		if resp, err := stranger.Get(base + path); err != nil || resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("another program gets %v for %s (%v)", resp, path, err)
		}
	}
	jar, _ := cookiejar.New(nil)
	page := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	get := func(url string) (int, string) {
		t.Helper()
		resp, err := page.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data)
	}
	if code, text := get(start); code != 200 || text != "<p>page</p>" {
		t.Errorf("the page is %d %q", code, text)
	}
	if code, text := get(base + "/app.wasm.gzip"); code != 200 || text != "packed" {
		t.Errorf("the app is %d %q", code, text)
	}
	if code, text := get(base + "/session/7"); code != 200 || text != "<p>page</p>" {
		t.Errorf("a place in the app is %d %q", code, text)
	}
	if code, _ := get(base + "/missing.js"); code != 404 {
		t.Errorf("a missing file is %d", code)
	}
	req, _ := http.NewRequest(http.MethodGet, base+"/", nil)
	req.Host = "evil.example"
	if resp, err := page.Do(req); err != nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("a name of somebody else's gets %v (%v)", resp, err)
	}
	if _, _, err := websocket.Dial(t.Context(), base+"/ws", &websocket.DialOptions{HTTPClient: page, HTTPHeader: http.Header{"Origin": {"http://evil.example"}}}); err == nil {
		t.Error("a page of another origin connects to the computer")
	}

	conn, _, err := websocket.Dial(t.Context(), base+"/ws", &websocket.DialOptions{HTTPClient: page})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	say := func(text string) string {
		t.Helper()
		if err := conn.Write(t.Context(), websocket.MessageText, []byte(text)); err != nil {
			t.Fatal(err)
		}
		_, data, err := conn.Read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	var hello map[string]any
	if err := json.Unmarshal([]byte(say(`{"type":"hello","authToken":"of the page","later":1}`)), &hello); err != nil || hello["authToken"] != "secret-credential" || hello["later"] != 1.0 {
		t.Errorf("the computer heard %v (%v)", hello, err)
	}
	if got := say(`{"type":"hello"}`); got != `{"type":"hello"}` {
		t.Errorf("a later message became %s", got)
	}

	// iOS closes the port of a suspended app. The page finds the server again at the same address.
	if err := s.Listen(); err != nil {
		t.Fatal(err)
	}
	if s.Show(ui) != start {
		t.Error("the address changed although the port was free")
	}
	if code, _ := get(base + "/"); code != 200 {
		t.Errorf("after the port was opened again: %d", code)
	}
}
