//go:build !js && !ios && !android

package state

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newNodesSyncTestState(t *testing.T, features protocol.ServerFeatures) (*AppState, *promptDaemon, *postQueue) {
	t.Helper()
	s, d, q := newPromptTestStateOn(t, features)
	s.Hosts.Set([]HostEntry{{ID: "entry", Name: "Entry"}})
	s.ActiveHostID.Set("entry")
	s.ConnStatus = core.NewSignal(s.Scope, "connected")
	s.regaining = core.NewSignal(s.Scope, false)
	s.silent = core.NewSignal(s.Scope, false)
	s.LostAt = core.NewSignal(s.Scope, time.Time{})
	s.entryLinks = core.NewSignalFunc(s.Scope, []protocol.ConnectedHost(nil), nil)
	s.carried = core.NewSignalFunc(s.Scope, []linkedHost(nil), nil)
	s.dialed = core.NewSignal(s.Scope, HostEntry{ID: "entry", Name: "Entry"})
	s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "kaji-entry", Features: features})
	s.Nodes = newNodesState(s.Scope, s)
	s.mu.Lock()
	s.clientHostID = "entry"
	s.mu.Unlock()
	return s, d, q
}

func hasNodeServer(nodes []Node, serverID string) bool {
	return slices.ContainsFunc(nodes, func(n Node) bool { return n.ServerID == serverID })
}

// Pulling to refresh the Hosts/Cluster view reloads HubHosts (and entryLinks when routed via an entry) so a new cloud node appears even if a push was missed.
func TestNodesRefreshFetchesNewCloudNode(t *testing.T) {
	s, d, q := newNodesSyncTestState(t, protocol.ServerFeatures{})
	s.HubHosts.Set([]protocol.ConnectedHost{{ID: "host-1", Name: "Worker", ServerID: "kaji-worker", Status: "online"}})

	s.Nodes.Refresh()
	for deadline := time.Now().Add(5 * time.Second); ; {
		select {
		case req := <-d.requests:
			switch req.Type {
			case protocol.MsgHubHostsReq:
				d.answerWith(req, []protocol.ConnectedHost{
					{ID: "host-1", Name: "Worker", ServerID: "kaji-worker", Status: "online"},
					{ID: "cloud-azure-1", Name: "Azure node", ServerID: "kaji-azure-1", Status: "online"},
				})
				goto done
			case protocol.MsgDaemonStatusReq:
				d.answerWith(req, protocol.DaemonStatus{ServerID: "kaji-entry"})
			default:
				d.answerWith(req, struct{}{})
			}
		case <-time.After(time.Until(deadline)):
			t.Fatal("Nodes.Refresh did not request hub.hosts")
		}
	}
done:
	q.drainUntil(t, "the Azure cloud node in Nodes.List", func() bool {
		return hasNodeServer(core.Untracked(s.Scope, s.Nodes.List), "kaji-azure-1")
	})
}

// When PlacementStatus reports a new cloud node missing from Nodes.List, Nodes automatically refreshes HubHosts so the node appears without waiting for a manual refresh.
func TestNodesPlacementMismatchRefreshesHubHosts(t *testing.T) {
	s, d, q := newNodesSyncTestState(t, protocol.ServerFeatures{Placement: true})
	s.HubHosts.Set([]protocol.ConnectedHost{{ID: "host-1", Name: "Worker", ServerID: "kaji-worker", Status: "online"}})

	// Periodic tick (withHosts=false) does not fetch HubHosts until PlacementStatus reveals a missing cloud node.
	s.Nodes.refresh(false)
	sawPlacement, sawHubHosts := false, false
	deadline := time.Now().Add(5 * time.Second)
	for !sawHubHosts {
		q.drain()
		select {
		case req := <-d.requests:
			switch req.Type {
			case protocol.MsgPlacementStatusReq:
				sawPlacement = true
				d.answerWith(req, protocol.PlacementStatus{
					Control: &protocol.PlacementControl{ServerID: "kaji-entry"},
					Hosts: []protocol.PlacementHost{
						{ServerID: "kaji-entry", Name: "Entry"},
						{ServerID: "kaji-worker", Name: "Worker"},
						{ServerID: "kaji-azure-1", Name: "Azure node"},
					},
				})
			case protocol.MsgHubHostsReq:
				if !sawPlacement {
					t.Fatal("periodic tick requested hub.hosts before placement revealed a missing node")
				}
				sawHubHosts = true
				d.answerWith(req, []protocol.ConnectedHost{
					{ID: "host-1", Name: "Worker", ServerID: "kaji-worker", Status: "online"},
					{ID: "cloud-azure-1", Name: "Azure node", ServerID: "kaji-azure-1", Status: "online"},
				})
			case protocol.MsgDaemonStatusReq:
				d.answerWith(req, protocol.DaemonStatus{ServerID: "kaji-entry"})
			default:
				d.answerWith(req, struct{}{})
			}
		case <-time.After(10 * time.Millisecond):
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for placement-triggered hub.hosts refresh (sawPlacement=%v)", sawPlacement)
			}
		}
	}
	q.drainUntil(t, "the Azure cloud node after placement mismatch", func() bool {
		return hasNodeServer(core.Untracked(s.Scope, s.Nodes.List), "kaji-azure-1")
	})
}

// A queued MsgHubHostsChanged from a previous client must not overwrite the active client's host list or bump hubHostPushes.
func TestStaleClientHubHostsPushIgnored(t *testing.T) {
	s, _, q := newNodesSyncTestState(t, protocol.ServerFeatures{})
	oldClient := s.Client()
	_ = connectPromptDaemon(t, s, protocol.ServerFeatures{})
	s.HubHosts.Set([]protocol.ConnectedHost{{ID: "cloud-azure-1", Name: "Azure node", ServerID: "kaji-azure-1", Status: "online"}})
	pushesBefore := s.hubHostPushes

	s.handleHostExtEventFrom(oldClient, protocol.SessionMessage{
		Type: protocol.MsgHubHostsChanged,
		Data: []byte(`[{"id":"old","name":"Old","serverId":"kaji-old","status":"online"}]`),
	})
	q.drain()

	if s.hubHostPushes != pushesBefore {
		t.Fatalf("stale push bumped hubHostPushes from %d to %d", pushesBefore, s.hubHostPushes)
	}
	if hosts := s.HubHosts.GetUntracked(); len(hosts) != 1 || hosts[0].ServerID != "kaji-azure-1" {
		t.Fatalf("stale push overwrote HubHosts: %+v", hosts)
	}
}

// A push arriving while refreshHubHosts is in flight must not be overwritten by the older ListHubHosts response.
func TestRefreshHubHostsKeepsNewerPush(t *testing.T) {
	s, d, q := newNodesSyncTestState(t, protocol.ServerFeatures{})
	s.refreshHubHosts()

	var req protocol.SessionMessage
	select {
	case req = <-d.requests:
	case <-time.After(5 * time.Second):
		t.Fatal("refreshHubHosts did not send hub.hosts")
	}
	if req.Type != protocol.MsgHubHostsReq {
		t.Fatalf("expected %s, got %s", protocol.MsgHubHostsReq, req.Type)
	}

	// Push arrives with the new Azure node before the in-flight RPC answers.
	s.handleHostExtEventFrom(s.Client(), protocol.SessionMessage{
		Type: protocol.MsgHubHostsChanged,
		Data: []byte(`[{"id":"cloud-azure-1","name":"Azure node","serverId":"kaji-azure-1","status":"online"}]`),
	})
	q.drainUntil(t, "pushed Azure node", func() bool {
		return len(s.HubHosts.GetUntracked()) == 1 && s.HubHosts.GetUntracked()[0].ServerID == "kaji-azure-1"
	})

	// Older RPC answers without the Azure node.
	d.answerWith(req, []protocol.ConnectedHost{{ID: "host-1", Name: "Worker", ServerID: "kaji-worker", Status: "online"}})
	q.drainUntil(t, "refreshHubHosts completion", func() bool { return s.hubHostsRefreshed > 0 })

	if hosts := s.HubHosts.GetUntracked(); len(hosts) != 1 || hosts[0].ServerID != "kaji-azure-1" {
		t.Fatalf("older refreshHubHosts overwrote pushed HubHosts: %+v", hosts)
	}
}
