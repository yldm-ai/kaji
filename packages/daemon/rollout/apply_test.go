//go:build !js && !ios && !android

package rollout

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
)

// TestSoakWaitsForABusyDaemon has a daemon that needs two seconds for an answer, as on a computer that is very busy, and one that answers with an error.
func TestSoakWaitsForABusyDaemon(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		want   string
	}{
		{"busy", http.StatusOK, ""},
		{"broken", http.StatusInternalServerError, "stopped answering health checks"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			mgr, err := config.Open(home)
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				time.Sleep(2 * time.Second)
				w.WriteHeader(tt.status)
				_ = json.NewEncoder(w).Encode(map[string]string{"serverId": mgr.ServerID(), "status": "ok"})
			}))
			defer srv.Close()
			if err := mgr.WritePID(config.PIDRecord{PID: os.Getpid(), ListenAddr: srv.Listener.Addr().String(), ServerID: mgr.ServerID(), Version: "0.2.1.126", StartedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			err = soak(t.Context(), home, control.Instance{}, ApplyOptions{Version: "0.2.1.126", Soak: 2 * time.Second})
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Fatalf("soak = %v, want %q", err, tt.want)
			}
		})
	}
}
