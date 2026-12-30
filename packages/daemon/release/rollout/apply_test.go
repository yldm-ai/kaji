//go:build !js && !ios && !android

package rollout

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/system/control"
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

// TestGoBackKeepsTheWebApp has a previous build that only writes down what it is started with.
func TestGoBackKeepsTheWebApp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the previous build is a shell script")
	}
	build, gone := t.TempDir(), filepath.Join(t.TempDir(), "gone")
	if err := os.WriteFile(filepath.Join(build, "index.html"), []byte("<head></head>"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		rec  config.PIDRecord
		want string
		says string
	}{
		{"none", config.PIDRecord{}, "", ""},
		{"built in or fetched", config.PIDRecord{WebUI: true}, " --web-ui", ""},
		{"from a folder", config.PIDRecord{WebUIDir: build}, " --web-ui-dir " + build, ""},
		{"from a folder that is gone", config.PIDRecord{WebUIDir: gone}, "", "the web app is off"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir, home := t.TempDir(), t.TempDir()
			tt.rec.Executable, tt.rec.ListenAddr = filepath.Join(dir, "kaji"), "127.0.0.1:0"
			if err := os.WriteFile(tt.rec.Executable, []byte("#!/bin/sh\necho \"$*\" > \"${0%/*}/args\"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			hangs := errors.New("it hangs")
			err := goBack(t.Context(), home, control.Instance{PIDRecord: tt.rec}, ApplyOptions{Version: "0.2.1.126"}, hangs)
			if !errors.Is(err, hangs) || tt.says != "" && !strings.Contains(err.Error(), tt.says) {
				t.Errorf("goBack = %v, want %q in it", err, tt.says)
			}
			if strings.Contains(err.Error(), gone) {
				t.Errorf("the result names a folder of this computer: %v", err)
			}
			got, rerr := os.ReadFile(filepath.Join(dir, "args"))
			if rerr != nil {
				t.Fatalf("the previous build was not started: %v (%v)", rerr, err)
			}
			if line := strings.TrimSpace(string(got)); !strings.HasSuffix(line, " --listen 127.0.0.1:0"+tt.want) {
				t.Errorf("started with %q, want %q after the address", line, tt.want)
			}
		})
	}
}
