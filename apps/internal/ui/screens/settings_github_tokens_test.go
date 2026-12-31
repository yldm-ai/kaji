//go:build !js

package screens

import (
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startTokens shows the page, at once or only when the host has answered, for a session that may change its settings. list gets how many times the host was asked before.
func startTokens(t *testing.T, once bool, list func(before int32) []protocol.GitHubTokenInfo) *fakehost.App {
	t.Helper()
	var asked atomic.Int32
	return fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgGitHubTokenListReq, func(json.RawMessage) (any, string) {
			return protocol.GitHubTokenListResponse{Tokens: list(asked.Add(1) - 1)}, ""
		})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		return core.Show{When: func() bool { return once || s.ConnStatus.Get() == "connected" }, Then: func(cx *core.Scope) core.Node { return settingsGitHubTokens(cx, s) }}
	})
}

// TestGitHubTokensAreReadOnceTheHostAnswers opens the page before the connection stands.
func TestGitHubTokensAreReadOnceTheHostAnswers(t *testing.T) {
	r := startTokens(t, true, func(int32) []protocol.GitHubTokenInfo {
		return []protocol.GitHubTokenInfo{{ID: "first", Label: "Work"}}
	})
	r.WaitFor("id:settings-github-token-first", 5*time.Second)
}

// TestGitHubTokensStayWithTheirComputer goes to a second computer with a token half typed, and to a third while the second has not answered yet.
func TestGitHubTokensStayWithTheirComputer(t *testing.T) {
	late := make(chan struct{})
	r := startTokens(t, false, func(before int32) []protocol.GitHubTokenInfo {
		switch before {
		case 0:
			return []protocol.GitHubTokenInfo{{ID: "first", Label: "Work"}}
		case 1:
			<-late
			return []protocol.GitHubTokenInfo{{ID: "second", Label: "Work"}}
		}
		return nil
	})
	r.Post(func() {
		r.State.ServerInfo.Update(func(info protocol.ServerInfoPayload) protocol.ServerInfoPayload {
			info.Access = &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermDaemonManage}}
			return info
		})
	})
	asked := func(n int) {
		t.Helper()
		r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgGitHubTokenListReq)) == n })
	}
	leave := func(id string) {
		r.Post(func() { r.State.ActiveHostID.Set(id) })
		r.Settle()
	}
	asked(1)
	r.WaitFor("id:settings-github-token-first", 5*time.Second)
	r.Press("id:settings-github-token-add")
	r.WaitFor("id:settings-github-token-value", 3*time.Second)
	r.Type("id:settings-github-token-value", "typed")

	leave("second")
	asked(2)
	if r.Exists("id:settings-github-token-first") {
		t.Error("the second computer shows the tokens of the first")
	}
	if r.Exists("id:settings-github-token-value") {
		t.Error("what was typed for the first computer can be saved on the second")
	}
	leave("third")
	close(late)
	for range 10 {
		time.Sleep(20 * time.Millisecond)
		r.Settle()
		if r.Exists("id:settings-github-token-second") {
			t.Fatal("the third computer shows the tokens of the second")
		}
	}
}

// TestCancelForgetsTheTypedToken types a token, cancels and opens the form again.
func TestCancelForgetsTheTypedToken(t *testing.T) {
	r := startTokens(t, false, func(int32) []protocol.GitHubTokenInfo { return nil })
	r.Post(func() {
		r.State.ServerInfo.Update(func(info protocol.ServerInfoPayload) protocol.ServerInfoPayload {
			info.Access = &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermDaemonManage}}
			return info
		})
	})
	r.WaitFor("id:settings-github-token-add", 5*time.Second)
	r.Press("id:settings-github-token-add")
	r.WaitFor("id:settings-github-token-label", 3*time.Second)
	r.Type("id:settings-github-token-label", "Work")
	r.Press("id:settings-github-token-cancel")
	r.WaitFor("id:settings-github-token-add", 3*time.Second)
	r.Press("id:settings-github-token-add")
	r.WaitFor("id:settings-github-token-label", 3*time.Second)
	if got := r.Find("id:settings-github-token-label").Text; got == "Work" {
		t.Error("a cancelled token is still in the form")
	}
}
