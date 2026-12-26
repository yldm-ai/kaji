//go:build unix && !js

package providers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A server of type sse names the address for messages itself, which may be on another host.
func TestMCPCredentialsStayWithTheirServer(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]int{}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	note := func(name string, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		seen[name+":"+r.Header.Get("Authorization")+r.Header.Get("X-Api-Key")]++
	}
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		note("other", r)
		cancel()
	}))
	defer other.Close()
	own := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		note("own", r)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "event: endpoint\ndata: %s/messages\n\n", other.URL)
		_ = http.NewResponseController(w).Flush()
		select {
		case <-ctx.Done():
		case <-r.Context().Done():
		}
	}))
	defer own.Close()
	_, _ = ProbeMCPServer(ctx, t.TempDir(), protocol.McpServerConfig{Type: "sse", URL: own.URL, Headers: map[string]string{"Authorization": "Bearer a", "X-Api-Key": "b"}}, nil)
	mu.Lock()
	defer mu.Unlock()
	if seen["own:Bearer ab"] == 0 || seen["other:"] == 0 || len(seen) != 2 {
		t.Errorf("credentials arrived as %v", seen)
	}
}

func TestMCPServerLeavesNoProcessBehind(t *testing.T) {
	dir := t.TempDir()
	// Like a script that starts the real server beside itself, and one that never answers.
	cfg := protocol.McpServerConfig{Type: "stdio", Command: "sh", Args: []string{"-c", "sleep 300 & echo $! > pid; cat > /dev/null"}}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if _, err := ProbeMCPServer(ctx, dir, cfg, nil); err == nil {
		t.Fatal("a server that never answers was tested")
	}
	b, err := os.ReadFile(filepath.Join(dir, "pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("the process of the server goes on after its test")
		}
	}
}
