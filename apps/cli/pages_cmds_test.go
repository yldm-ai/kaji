//go:build !js

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A person shares a visual from a terminal, sees it in the list and stops it; from within a session nothing of that works.
func TestPagesCommands(t *testing.T) {
	t.Setenv("KAJI_SESSION_ID", "")
	var sent []string
	var page map[string]any
	pages := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if len(body) > 0 {
			sent = append(sent, r.Method+" "+string(body))
		}
		switch {
		case r.Header.Get("Authorization") != "Bearer kjp_test":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"code":"unauthorized","message":"no"}}`)
		case r.Method == http.MethodDelete:
			page = nil
			_, _ = io.WriteString(w, `{"deleted":true}`)
		case r.Method == http.MethodGet:
			list := []any{}
			if page != nil {
				list = append(list, page)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"pages": list, "limits": map[string]any{"days": 90}})
		default:
			page = map[string]any{"id": "page-1", "address": "https://pages.example/p/page-1", "views": 3, "createdAt": time.Now(), "expiresAt": time.Now().Add(time.Hour)}
			_ = json.NewEncoder(w).Encode(page)
		}
	}))
	defer pages.Close()

	d := startCLIDaemonWith(t, server.Options{})
	res, err := d.cl.CreateWorkspace(d.ctx, protocol.CreateWorkspaceRequest{
		Cwd: t.TempDir(), Title: "Private project",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Secret plans"},
		InitialPrompt:  "Show a chart of test time by package",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.cl.WaitForFinish(d.ctx, res.Session.ID, 60_000); err != nil {
		t.Fatal(err)
	}
	addr := d.Addr()

	cliFails(t, addr, "no pages server", "pages", "share", res.Session.ID, "--yes")
	withStdin(t, "kjp_test\n", func() {
		if done := cliJSON[map[string]string](t, addr, "pages", "server", pages.URL); done["action"] != "set" || done["id"] != pages.URL {
			t.Errorf("setting the server printed %v", done)
		}
	})
	if got := cliJSON[map[string]string](t, addr, "pages", "server"); got["server"] != pages.URL {
		t.Errorf("server = %v", got)
	}

	var shared protocol.SharedPage
	withStdin(t, "correct horse\n", func() {
		shared = cliJSON[protocol.SharedPage](t, addr, "pages", "share", res.Session.ID, "--yes", "--passcode", "--days", "30")
	})
	if shared.Address != "https://pages.example/p/page-1" || shared.Title != "Test time by package" {
		t.Errorf("shared = %+v", shared)
	}
	if len(sent) != 1 || !strings.Contains(sent[0], `"days":30,"passcode":"correct horse"`) {
		t.Errorf("sent %.300s", sent)
	}
	for _, private := range []string{"Private project", "Secret plans", res.Session.ID, res.Workspace.ID, res.Workspace.Cwd, shared.VisualID} {
		if private == "" || strings.Contains(sent[0], private) {
			t.Errorf("the server got %q", private)
		}
	}
	// A page that shows a visual anew keeps the time it has, unless the person names another.
	runCLICapture(t, addr, "pages", "share", res.Session.ID, "--yes", "--update", "page-1")
	if last := sent[len(sent)-1]; !strings.HasPrefix(last, "PATCH ") || strings.Contains(last, `"days"`) {
		t.Errorf("sent %.300s", last)
	}
	runCLICapture(t, addr, "pages", "share", res.Session.ID, "--yes", "--update", "page-1", "--days", "1")
	if last := sent[len(sent)-1]; !strings.HasPrefix(last, "PATCH ") || !strings.Contains(last, `"days":1`) {
		t.Errorf("sent %.300s", last)
	}
	if list := cliJSON[protocol.SharedPageList](t, addr, "pages", "ls"); len(list.Pages) != 1 || list.Pages[0].Views != 3 || list.Pages[0].SessionID != res.Session.ID {
		t.Errorf("list = %+v", list)
	}

	file := filepath.Join(res.Workspace.Cwd, filepath.FromSlash(protocol.VisualPath(shared.VisualID)))
	if err := os.WriteFile(file, []byte("<p>ghp_"+strings.Repeat("a1B2", 9)+"</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	cliFails(t, addr, "ACCESS_KEY", "pages", "share", res.Session.ID, shared.VisualID, "--yes")

	t.Setenv("KAJI_SESSION_ID", res.Session.ID)
	for _, args := range [][]string{{"share", res.Session.ID, "--yes"}, {"set", "page-1", "--days", "90"}, {"stop", "page-1"}, {"server", pages.URL}, {"server", "--remove"}} {
		cliFails(t, addr, "a person has to decide", append([]string{"pages"}, args...)...)
	}
	t.Setenv("KAJI_SESSION_ID", "")
	runCLICapture(t, addr, "pages", "set", "page-1", "--no-passcode")
	if last := sent[len(sent)-1]; last != `PATCH {"passcode":null}` {
		t.Errorf("sent %s", last)
	}
	runCLICapture(t, addr, "pages", "stop", "page-1")
	if list := cliJSON[protocol.SharedPageList](t, addr, "pages", "ls"); len(list.Pages) != 0 {
		t.Errorf("list = %+v", list)
	}
}
