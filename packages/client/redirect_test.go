//go:build !js

package client

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPasswordStaysWithTheSavedServer(t *testing.T) {
	var reached, greeted atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		if _, b, err := conn.Read(r.Context()); err == nil && strings.Contains(string(b), "the password") {
			greeted.Add(1)
		}
	}))
	defer other.Close()
	saved := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer saved.Close()
	cl := New(Options{URL: "ws" + strings.TrimPrefix(saved.URL, "http"), AuthToken: "the password", ClientType: protocol.ClientCLI}, EventHandlers{})
	defer cl.Close()
	if err := cl.Connect(t.Context()); err == nil {
		t.Error("connected to a server nobody saved")
	}
	if reached.Load() != 0 || greeted.Load() != 0 {
		t.Errorf("the other server was asked %d times and got the password %d times", reached.Load(), greeted.Load())
	}
}

func TestSameServerIsFollowed(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/kaji/" {
			http.Redirect(w, r, "/kaji/", http.StatusPermanentRedirect)
			return
		}
		if conn, err := websocket.Accept(w, r, nil); err == nil {
			_ = conn.Close(websocket.StatusNormalClosure, "")
		}
	}))
	defer s.Close()
	conn, err := DialTransport(t.Context(), "ws"+strings.TrimPrefix(s.URL, "http")+"/kaji")
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")
}
