//go:build !js && !ios && !android

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-onegit/gitview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAnotherRepositoryHasAViewOfItsOwn goes to the repository of another workspace, whose view takes over nothing of the last one's.
func TestAnotherRepositoryHasAViewOfItsOwn(t *testing.T) {
	var show func(id string)
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
		p := newRepositoryPane(cx, s)
		show = func(id string) {
			p.open.Set(&openRepository{workspace: protocol.Workspace{ID: id}, view: gitview.New(gitview.Options{Dispatch: s.Scope.Post})})
		}
		show("a")
		return p.node(cx)
	})
	r.WaitFor("id:pane-repository >> role:button >> nth=0", 3*time.Second)
	r.Settle()
	first := map[any]bool{}
	for _, v := range r.Query("id:pane-repository >> role:button") {
		first[v.ID] = true
	}
	if len(first) == 0 {
		t.Fatal("the view has no buttons")
	}
	r.Post(func() { show("b") })
	r.Settle()
	for _, v := range r.Query("id:pane-repository >> role:button") {
		if first[v.ID] {
			t.Errorf("the button at %v is the last repository's", v.Frame)
		}
	}
}
