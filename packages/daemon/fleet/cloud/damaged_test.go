//go:build !js

package cloud

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A node whose record cannot be read keeps the others from nothing, and is itself neither forgotten nor taken for one that costs nothing.
func TestDamagedNodeStaysListedUntilItIsForgotten(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		bad := order(t, m, protocol.CloudNodeSpec{Name: "bad", IdleMinutes: protocol.CloudIdleNever}, "")
		pass(2 * time.Minute)
		good := order(t, m, protocol.CloudNodeSpec{Name: "good", IdleMinutes: protocol.CloudIdleNever}, "")
		pass(2 * time.Minute)
		before, err := m.Status()
		if err != nil {
			t.Fatal(err)
		}
		hourly := func(st protocol.CloudStatus) float64 {
			for _, p := range st.Providers {
				if p.ID == "aws" && p.Budget != nil {
					return p.Budget.HourlyUSD
				}
			}
			t.Fatal("no budget")
			return 0
		}
		m.Close()
		w.set(func() { w.records[bad.ID] = store.CloudNodeRecord{Damaged: true, Node: protocol.CloudNode{ID: bad.ID}} })

		again := w.manager(t, m.o.Dir)
		defer again.Close()
		pass(time.Hour)
		st, err := again.Status()
		if err != nil || len(st.Nodes) != 2 {
			t.Fatalf("nodes = %+v, %v", st.Nodes, err)
		}
		var kept protocol.CloudNode
		for _, n := range st.Nodes {
			if n.ID == bad.ID {
				kept = n
			} else if n.ID != good.ID || n.Phase != protocol.CloudNodeReady {
				t.Errorf("the other node = %+v", n)
			}
		}
		if !strings.Contains(kept.Error, "damaged") || !again.OwnsHost(bad.HostID) || again.Placeable(bad.HostID) {
			t.Errorf("the damaged node = %+v", kept)
		}
		if got, want := hourly(st), hourly(before); got < want {
			t.Errorf("the nodes cost %v per hour, before %v", got, want)
		}
		if w.destroys != 0 || len(w.machines) != 2 {
			t.Errorf("%d destroyed, machines = %v", w.destroys, w.machines)
		}
		if err := again.Login(t.Context(), login("me")); err != nil {
			t.Errorf("sign in again: %v", err)
		}
		if err := again.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: good.ID, Force: true}); err != nil {
			t.Fatal(err)
		}
		pass(10 * time.Minute)
		if err := again.Logout(protocol.CloudLogoutRequest{Provider: "aws"}); err == nil {
			t.Error("the credentials of an account with a damaged node were deleted")
		}
		if err := again.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: bad.ID, Force: true}); err == nil || !strings.Contains(err.Error(), "--forget") {
			t.Errorf("destroy = %v", err)
		}
		if rec := w.records[bad.ID]; !rec.Damaged {
			t.Errorf("the damaged record became %+v", rec)
		}
		if err := again.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: bad.ID, Forget: true}); err != nil {
			t.Fatal(err)
		}
		if nodes := nodesOf(t, again); len(nodes) != 0 || len(w.records) != 0 {
			t.Errorf("after forgetting it: %+v, %v", nodes, w.records)
		}
		if spans, err := w.ListCloudSpend(time.Now()); err != nil || len(spans) != 0 {
			t.Errorf("it still costs: %+v, %v", spans, err)
		}
	})
}

// Without a known cost nothing says which account has the machine, so no account's credentials go.
func TestDamagedNodeWithoutACostKeepsEveryAccount(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		if err := m.Login(t.Context(), login("me")); err != nil {
			t.Fatal(err)
		}
		m.Close()
		w.set(func() { w.records["x"] = store.CloudNodeRecord{Damaged: true, Node: protocol.CloudNode{ID: "x"}} })
		again := w.manager(t, m.o.Dir)
		defer again.Close()
		if err := again.Logout(protocol.CloudLogoutRequest{Provider: "aws"}); err == nil || !strings.Contains(err.Error(), "node x") {
			t.Errorf("logout = %v", err)
		}
	})
}
