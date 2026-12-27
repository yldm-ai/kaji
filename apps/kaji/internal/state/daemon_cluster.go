package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// clusterRefresh spaces the looks at the daemons while Settings shows them.
const clusterRefresh = 3 * time.Second

// clusterActionTimeout bounds how long a daemon takes to accept an action.
const clusterActionTimeout = 45 * time.Second

// DaemonCluster holds the version of the active host's daemon, as Settings > Daemon shows it.
type DaemonCluster struct {
	// Status is nil until the host answered, and for a daemon that predates it. It stays while the daemon is being replaced.
	Status *core.Signal[*protocol.DaemonVersions]
	// Confirm is the action that waits for the user's yes.
	Confirm *core.Signal[*protocol.DaemonVersionAction]
	// Sending is set while an action is on its way to the daemon.
	Sending *core.Signal[bool]
}

func newDaemonCluster(cx *core.Scope) *DaemonCluster {
	return &DaemonCluster{
		Status:  core.NewSignalFunc(cx, (*protocol.DaemonVersions)(nil), nil),
		Confirm: core.NewSignalFunc(cx, (*protocol.DaemonVersionAction)(nil), nil),
		Sending: core.NewSignal(cx, false),
	}
}

// WatchDaemonCluster keeps what is known of the active host's daemon up to date while cx lives.
func (s *AppState) WatchDaemonCluster(cx *core.Scope) {
	cx.Effect(func() {
		_ = s.ActiveHostID.Get()
		cx.Untrack(func() {
			s.Lifecycle.Cluster.Status.Set(nil)
			s.Lifecycle.Cluster.Confirm.Set(nil)
		})
	})
	cx.Effect(func() {
		_ = s.ConnGen.Get()
		if s.ConnStatus.Get() == "connected" {
			cx.Untrack(s.refreshDaemonCluster)
		}
	})
	ticker := time.NewTicker(clusterRefresh)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-ticker.C:
				cx.Post(s.refreshDaemonCluster)
			case <-done:
				return
			}
		}
	}()
	cx.Cleanup(func() {
		ticker.Stop()
		close(done)
	})
}

func (s *AppState) refreshDaemonCluster() {
	cl := s.Client()
	if cl == nil || !cl.ServerInfo().Features.DaemonVersion {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		st, err := cl.DaemonVersions(ctx)
		if err != nil {
			return
		}
		s.Scope.Post(func() {
			if s.Client() == cl {
				s.Lifecycle.Cluster.Status.Set(&st)
			}
		})
	}()
}

// RunClusterAction sends an action to the active host. The daemon that takes it may be replaced, after which the app reconnects and shows the outcome.
func (s *AppState) RunClusterAction(req protocol.DaemonVersionAction) {
	cl, c := s.Client(), s.Lifecycle.Cluster
	c.Confirm.Set(nil)
	if cl == nil || c.Sending.GetUntracked() {
		return
	}
	c.Sending.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), clusterActionTimeout)
		defer cancel()
		err := cl.DaemonVersionAction(ctx, req.Action)
		s.Scope.Post(func() {
			c.Sending.Set(false)
			if err != nil {
				s.NotifyError(err.Error())
			}
			s.refreshDaemonCluster()
		})
	}()
}
