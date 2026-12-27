package state

import (
	"context"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// CanFindPlugins reports whether the host reads the plugin directory.
func (s *AppState) CanFindPlugins() bool { return s.ServerInfo.Get().Features.PluginCatalog }

// LoadPluginCatalog lets the host read the plugin directory and hands it to done on the UI thread.
func (s *AppState) LoadPluginCatalog(done func(protocol.PluginCatalog, error)) {
	cl := s.Client()
	if cl == nil {
		done(protocol.PluginCatalog{}, errors.New("not connected"))
		return
	}
	go func() {
		// The host gives GitHub 10 seconds.
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		list, err := cl.PluginCatalog(ctx)
		s.Scope.Post(func() { done(list, err) })
	}()
}
