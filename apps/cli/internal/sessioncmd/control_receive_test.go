//go:build !js

package sessioncmd

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestControlReceive(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret")
	if err := os.WriteFile(secret, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		f    receiveFlags
		want string
	}{
		{receiveFlags{listen: "127.0.0.1:1"}, "--file"},
		{receiveFlags{listen: "0.0.0.0:1", file: "e"}, "--secret-file"},
		{receiveFlags{listen: ":1", file: "e"}, "--secret-file"},
		{receiveFlags{listen: "nas.local:1", file: "e"}, "--secret-file"},
		{receiveFlags{listen: "9000", file: "e"}, "--listen"},
		{receiveFlags{listen: "0.0.0.0:1", file: "e", secretFile: secret}, ""},
		{receiveFlags{listen: "[::1]:1", file: "e"}, ""},
	} {
		if _, err := tc.f.check(); (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v, want %q", tc.f, err, tc.want)
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := receiveFlags{listen: ln.Addr().String(), file: filepath.Join(dir, "events.jsonl")}
	_ = ln.Close()
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- f.serve(ctx, slog.New(slog.DiscardHandler)) }()
	if err := awaitReceiver(t.Context(), f.listen); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post("http://"+f.listen+"/any/path", "application/json", strings.NewReader(`{"id":"one","type":"control.test"}`))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("%+v, %v", resp, err)
	}
	_ = resp.Body.Close()
	// A client that only connected must not make the end of the receiver an error.
	silent, err := net.Dial("tcp", f.listen)
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the receiver does not stop")
	}
	if b, err := os.ReadFile(f.file); err != nil || !strings.Contains(string(b), `\"id\":\"one\"`) {
		t.Errorf("file = %s, %v", b, err)
	}
}
