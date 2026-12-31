//go:build !js

package server

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/repo/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Whoever enters the code on GitHub decides which account the daemon signs in to, so a device that may not start a sign-in only learns that one waits.
func TestTheSignInCodeIsForThoseWhoMaySignIn(t *testing.T) {
	t.Setenv("KAJI_GITHUB_CLIENT_ID", "")
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	h := newImportHost(t, ctx, githubtest.New(t), 0)

	type device struct {
		cl      *client.Client
		changed chan protocol.ProviderAuthStatus
	}
	join := func(perms ...protocol.DaemonPermission) device {
		t.Helper()
		inv, err := h.CreateInvitation(protocol.CreateInvitationRequest{Permissions: perms})
		if err != nil {
			t.Fatal(err)
		}
		changed := make(chan protocol.ProviderAuthStatus, 16)
		return device{dialTestClient(t, ctx, client.Options{URL: h.WSURL(), AuthToken: inv.Offer.AuthToken}, client.EventHandlers{
			OnProviderAuthChanged: func(ev protocol.ProviderAuthChangedEvent) { changed <- ev.Status },
		}), changed}
	}
	devices := []struct {
		name string
		device
		sees bool
	}{
		{"reader", join(protocol.PermDaemonRead, protocol.PermWorkspaceRead), false},
		{"writer", join(protocol.PermDaemonRead, protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite), false},
		{"workspace manager", join(protocol.PermDaemonRead, protocol.PermWorkspaceRead, protocol.PermWorkspaceManage), true},
		{"daemon manager", join(protocol.PermDaemonRead, protocol.PermWorkspaceRead, protocol.PermDaemonManage), true},
	}

	if _, err := h.cl.GitHubConnectStart(ctx, githubtest.ClientID); err != nil {
		t.Fatal(err)
	}
	for _, d := range devices {
		st, err := d.cl.GitHubStatus(ctx)
		if err != nil || (st.Pending != nil) != d.sees {
			t.Errorf("%s: GitHub status %+v, %v", d.name, st, err)
		}
		list, err := d.cl.ProviderAuthList(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range list {
			if st.Provider == protocol.ProviderAuthGitHub && (!st.Pending || (st.Device != nil) != d.sees) {
				t.Errorf("%s: connected accounts %+v", d.name, st)
			}
		}
		select {
		case st := <-d.changed:
			if !st.Pending || (st.Device != nil) != d.sees {
				t.Errorf("%s: event %+v", d.name, st)
			}
		case <-ctx.Done():
			t.Fatalf("%s: the beginning of the sign-in was not reported", d.name)
		}
	}
}
