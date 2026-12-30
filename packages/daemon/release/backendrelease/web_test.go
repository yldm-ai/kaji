//go:build !js && !ios && !android

package backendrelease

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSignedWebApp(t *testing.T) {
	dir := t.TempDir()
	key, err := updatekey.Generate(updatekey.Ed25519)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NSGO_UPDATES_KEY", key.String())
	payload := []byte("web app")
	archive := filepath.Join(dir, "kaji-web-1.2.0.3.zip")
	if err := os.WriteFile(archive, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	sign := func(app string) []byte {
		t.Helper()
		out := filepath.Join(dir, app+".yaml")
		cmd := exec.CommandContext(t.Context(), "go", "tool", "nsgo", "sign", "updates", "-o", out, "-app", app, "-version", "1.2.0.3", "linux_x64:binary="+archive)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("sign updates: %v: %s", err, output)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	data := sign(fmt.Sprintf("%s%d", webApp, protocol.ProtocolVersion))
	// The release that carries it can be newer.
	got, err := verifyWeb(data, "v1.2.0.9", key.Public())
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "1.2.0.3" || got.Protocol != protocol.ProtocolVersion || got.SHA256 != devrelease.Hash(payload) || got.Size != int64(len(payload)) {
		t.Fatalf("web app %+v", got)
	}
	for _, other := range []int{protocol.MinProtocolVersion - 1, protocol.ProtocolVersion + 1} {
		if _, err := verifyWeb(sign(fmt.Sprintf("%s%d", webApp, other)), "v1.2.0.9", key.Public()); !errors.Is(err, ErrNoWebApp) {
			t.Errorf("protocol %d: %v", other, err)
		}
	}
	if _, err := verifyWeb(sign(app(protocol.ProtocolVersion)), "v1.2.0.9", key.Public()); err == nil {
		t.Error("accepted the list of the commands")
	}
	if _, err := verifyWeb([]byte(strings.Replace(string(data), "1.2.0.3", "1.2.0.4", 1)), "v1.2.0.9", key.Public()); err == nil {
		t.Error("accepted a changed list")
	}
	other, err := updatekey.Generate(updatekey.Ed25519)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifyWeb(data, "v1.2.0.9", other.Public()); err == nil {
		t.Error("accepted another signer")
	}
}

func TestReleaseWithoutWebApp(t *testing.T) {
	real := releaseHTTP.Transport
	t.Cleanup(func() { releaseHTTP.Transport = real })
	releaseHTTP.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		if want := download + "v1.0.0.0/" + WebIndex; req.URL.String() != want {
			t.Errorf("requested %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if _, err := Web(t.Context(), "1.0.0.0"); !errors.Is(err, ErrNoWebApp) || !strings.Contains(err.Error(), "1.0.0.0") {
		t.Fatalf("got %v", err)
	}
}
