//go:build !js

package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/daemon/repo/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestGitHubConnectsWithACodeOfTheHost(t *testing.T) {
	gh := githubtest.New(t)
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", GitHub: &server.GitHubOptions{WebURL: gh.URL, APIURL: gh.APIURL()}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return core.View{}
	})
	app.WaitUntil(30*time.Second, func() bool { return s.Client() != nil && s.ServerInfo.GetUntracked().Features.ProviderOAuth })
	status := func() protocol.ProviderAuthStatus {
		for _, st := range s.ProviderAuth.Providers.GetUntracked() {
			if st.Provider == protocol.ProviderAuthGitHub {
				return st
			}
		}
		return protocol.ProviderAuthStatus{}
	}
	connect := func(id string) {
		app.Post(func() { s.ProviderAuth.StartOAuth(protocol.ProviderAuthGitHub, id, nil) })
	}

	connect("mistyped")
	app.WaitUntil(10*time.Second, func() bool { return s.ProviderAuth.Errors.GetUntracked()[protocol.ProviderAuthGitHub] != "" })
	if st := status(); st.OAuthReady || st.Device != nil {
		t.Fatalf("a client ID GitHub refuses was kept: %+v", st)
	}

	connect(githubtest.ClientID)
	app.WaitUntil(10*time.Second, func() bool { return status().Device != nil })
	if st := status(); st.Device.UserCode != githubtest.UserCode || !st.Pending || s.ProviderAuth.Errors.GetUntracked()[protocol.ProviderAuthGitHub] != "" {
		t.Fatalf("while the code waits: %+v", st)
	}
	app.Post(func() { s.ProviderAuth.CancelOAuth(protocol.ProviderAuthGitHub) })
	app.WaitUntil(10*time.Second, func() bool { return status().Device == nil && status().OAuthReady })

	connect("")
	app.WaitUntil(10*time.Second, func() bool { return status().Device != nil })
	gh.Approve()
	app.WaitUntil(20*time.Second, func() bool { return status().Connected })
	if st := status(); st.Account != "@"+githubtest.Login || st.Device != nil || st.Pending {
		t.Fatalf("after the sign-in: %+v", st)
	}
}
