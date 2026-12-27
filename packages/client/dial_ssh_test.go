//go:build !js && !windows

package client

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// TestSSHDialSaysWhyTheHostCannotBeReached dials with an ssh client that waits as long as its ConnectTimeout, as for a host whose firewall drops the packets.
func TestSSHDialSaysWhyTheHostCannotBeReached(t *testing.T) {
	bin := t.TempDir()
	script := `#!/bin/sh
for a in "$@"; do case "$a" in ConnectTimeout=*) sleep "${a#*=}";; esac; done
echo 'ssh: connect to host box port 22: Connection timed out' >&2
exit 255
`
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	_, err := DialTransport(ctx, "ssh://dev@box")
	var failed *sshtunnel.BootstrapError
	if !errors.As(err, &failed) || failed.Code != sshtunnel.ErrUnreachable {
		t.Fatalf("got %v, want the reason ssh gave", err)
	}
	if !strings.HasPrefix(err.Error(), "dial ssh://dev@box: the host is unreachable") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("the error does not name the host: %v", err)
	}
}
