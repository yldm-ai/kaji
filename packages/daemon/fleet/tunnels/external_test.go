//go:build !js

package tunnels

import (
	"context"
	"sync/atomic"
	"testing"
)

type stubTunnel struct {
	opened, closed int
	target         string
}

func (s *stubTunnel) ID() string { return "Demo-Tunnel" }
func (s *stubTunnel) Open(ctx context.Context, target string) (string, error) {
	s.opened++
	s.target = target
	return "https://demo.example.test", nil
}
func (s *stubTunnel) Close() error {
	s.closed++
	return nil
}

func TestExternalTunnelProviders(t *testing.T) {
	m := NewManager()
	stub := &stubTunnel{}
	m.SetExternalProviders(func() []ExternalProvider { return []ExternalProvider{stub} })

	st, err := m.Start("demo-tunnel", "127.0.0.1:3000")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if !st.Running || st.PublicURL != "https://demo.example.test" || stub.target != "http://127.0.0.1:3000" {
		t.Fatalf("unexpected status %+v target %q", st, stub.target)
	}
	found := false
	for _, s := range m.Status() {
		if s.Provider == "Demo-Tunnel" && s.Running {
			found = true
		}
	}
	if !found {
		t.Fatalf("plugin tunnel missing from status: %+v", m.Status())
	}
	if err := m.Stop("demo-tunnel"); err != nil || stub.closed != 1 {
		t.Fatalf("stop: %v closed=%d", err, stub.closed)
	}
	if _, err := m.Start("unknown-provider", "127.0.0.1:1"); err == nil {
		t.Fatal("expected unknown provider to fail")
	}
}

// slowTunnel is open once goOn is closed, whatever becomes of its context.
type slowTunnel struct {
	begun, goOn chan struct{}
	running     atomic.Int32
}

func (s *slowTunnel) ID() string { return "slow" }
func (s *slowTunnel) Open(context.Context, string) (string, error) {
	s.begun <- struct{}{}
	<-s.goOn
	s.running.Add(1)
	return "https://demo.example.test", nil
}
func (s *slowTunnel) Close() error {
	s.running.Add(-1)
	return nil
}

// A tunnel that is stopped while it opens, by the user or because the daemon stops, must not stay open.
func TestExternalTunnelStoppedWhileItOpens(t *testing.T) {
	for name, stop := range map[string]func(*Manager){
		"stop":      func(m *Manager) { _ = m.Stop("slow") },
		"close all": (*Manager).CloseAll,
	} {
		m := NewManager()
		s := &slowTunnel{begun: make(chan struct{}, 1), goOn: make(chan struct{})}
		m.SetExternalProviders(func() []ExternalProvider { return []ExternalProvider{s} })
		started := make(chan error, 1)
		go func() {
			_, err := m.Start("slow", "127.0.0.1:3000")
			started <- err
		}()
		<-s.begun
		stop(m)
		close(s.goOn)
		if err := <-started; err == nil || s.running.Load() != 0 {
			t.Errorf("%s: start = %v, %d tunnels are open", name, err, s.running.Load())
		}
	}
}
