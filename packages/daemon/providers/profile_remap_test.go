//go:build !js

package providers

import (
	"context"
	"fmt"
	"runtime"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// relisting is a provider that lists its one model anew, under another name, each time it is asked.
type relisting struct {
	Provider
	asked int
}

func (p *relisting) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	p.asked++
	return protocol.ProviderSnapshotEntry{Provider: "claude", Models: []protocol.AgentModelDefinition{{Provider: "claude", ID: fmt.Sprintf("model-%d", p.asked)}}}
}

// A list that is gone gives its memory to the next one of its size, so a profile that knew the list it had copied by the address alone went on showing the old models.
func TestProfileShowsTheModelsOfItsProvider(t *testing.T) {
	base := &relisting{Provider: NewMockProvider()}
	p := newProfileProvider("mine", "claude", base, protocol.ProviderUserConf{})
	for range 300 {
		snap := p.Snapshot(t.Context())
		if want := fmt.Sprintf("model-%d", base.asked); len(snap.Models) != 1 || snap.Models[0].ID != want || snap.Models[0].Provider != "mine" {
			t.Fatalf("the profile lists %+v, want %s of mine", snap.Models, want)
		}
		runtime.GC()
	}
}
