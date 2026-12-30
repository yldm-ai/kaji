//go:build !js

package tunnels

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ExternalProvider is a tunnel provider contributed outside this package, such as by a plugin process.
type ExternalProvider interface {
	ID() string
	Open(ctx context.Context, target string) (string, error)
	Close() error
}

type externalState struct {
	mu        sync.Mutex
	list      func() []ExternalProvider
	running   map[string]ExternalProvider
	statusMap map[string]protocol.TunnelStatus
	// opening has what cancels a tunnel that is not open yet, and starts the lock that makes the starts of one provider wait for each other.
	opening map[string]context.CancelFunc
	starts  map[string]*sync.Mutex
	closed  bool
}

func (m *Manager) ext() *externalState {
	if st := m.external.Load(); st != nil {
		return st
	}
	st := &externalState{running: map[string]ExternalProvider{}, statusMap: map[string]protocol.TunnelStatus{}, opening: map[string]context.CancelFunc{}, starts: map[string]*sync.Mutex{}}
	if m.external.CompareAndSwap(nil, st) {
		return st
	}
	return m.external.Load()
}

// SetExternalProviders installs the source of plugin-contributed tunnel providers.
func (m *Manager) SetExternalProviders(list func() []ExternalProvider) {
	st := m.ext()
	st.mu.Lock()
	st.list = list
	st.mu.Unlock()
}

func (m *Manager) findExternal(id string) ExternalProvider {
	st := m.external.Load()
	if st == nil {
		return nil
	}
	st.mu.Lock()
	list := st.list
	st.mu.Unlock()
	if list == nil {
		return nil
	}
	for _, p := range list() {
		if strings.EqualFold(p.ID(), id) {
			return p
		}
	}
	return nil
}

func (m *Manager) startExternal(p ExternalProvider, localAddr string) (protocol.TunnelStatus, error) {
	st, key := m.ext(), strings.ToLower(p.ID())
	st.mu.Lock()
	start := st.starts[key]
	if start == nil {
		start = new(sync.Mutex)
		st.starts[key] = start
	}
	st.mu.Unlock()
	start.Lock()
	defer start.Unlock()
	_ = m.stopExternal(key)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	st.mu.Lock()
	if st.closed {
		st.mu.Unlock()
		return protocol.TunnelStatus{Provider: p.ID(), Installed: true}, errClosing
	}
	st.opening[key] = cancel
	st.mu.Unlock()
	url, err := p.Open(ctx, localAddr)
	now := time.Now().UTC()
	status := protocol.TunnelStatus{Provider: p.ID(), Installed: true, Running: true, PublicURL: url, LocalAddr: localAddr, StartedAt: &now}
	st.mu.Lock()
	_, wanted := st.opening[key]
	delete(st.opening, key)
	if wanted && err == nil {
		st.running[key] = p
		st.statusMap[key] = status
	}
	st.mu.Unlock()
	switch {
	case !wanted:
		if err == nil {
			_ = p.Close()
		}
		return protocol.TunnelStatus{Provider: p.ID(), Installed: true}, errors.New("the tunnel was stopped before it was open")
	case err != nil:
		return protocol.TunnelStatus{Provider: p.ID(), Installed: true, Error: err.Error()}, err
	}
	return status, nil
}

// stopExternal closes a plugin tunnel that runs or is being opened; it reports false when provider is not one.
func (m *Manager) stopExternal(provider string) bool {
	st := m.external.Load()
	if st == nil {
		return false
	}
	st.mu.Lock()
	p, cancel := st.running[provider], st.opening[provider]
	delete(st.running, provider)
	delete(st.statusMap, provider)
	delete(st.opening, provider)
	st.mu.Unlock()
	if cancel != nil {
		cancel()
		return true
	}
	if p == nil {
		return false
	}
	_ = p.Close()
	return true
}

func lowerASCIIFast(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' || s[i] >= 0x80 {
			return strings.ToLower(s)
		}
	}
	return s
}

func (m *Manager) externalProviders() []ExternalProvider {
	st := m.external.Load()
	if st == nil {
		return nil
	}
	st.mu.Lock()
	list := st.list
	st.mu.Unlock()
	if list == nil {
		return nil
	}
	return list()
}

func (m *Manager) appendExternalStatus(out []protocol.TunnelStatus, providers []ExternalProvider) []protocol.TunnelStatus {
	st := m.external.Load()
	if st == nil || len(providers) == 0 {
		return out
	}
	st.mu.Lock()
	for _, p := range providers {
		id := p.ID()
		s, ok := st.statusMap[lowerASCIIFast(id)]
		if !ok {
			s = protocol.TunnelStatus{Provider: id, Installed: true}
		}
		out = append(out, s)
	}
	st.mu.Unlock()
	return out
}

// externalStatus lists every plugin tunnel provider, running or not.
func (m *Manager) externalStatus() []protocol.TunnelStatus {
	providers := m.externalProviders()
	if len(providers) == 0 {
		return nil
	}
	return m.appendExternalStatus(make([]protocol.TunnelStatus, 0, len(providers)), providers)
}

func (m *Manager) closeExternals() {
	st := m.ext()
	st.mu.Lock()
	st.closed = true
	ids := slices.AppendSeq(slices.Collect(maps.Keys(st.running)), maps.Keys(st.opening))
	st.mu.Unlock()
	for _, id := range ids {
		m.stopExternal(id)
	}
}
