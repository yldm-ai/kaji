package studio

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestPreparingSaysWhatTheUserWaitsFor checks that the line over the plan is there only while the first picture is on its way.
func TestPreparingSaysWhatTheUserWaitsFor(t *testing.T) {
	var late *core.Signal[bool]
	a := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		late = core.NewSignal(cx, false)
		return core.View{Style: core.Style{Width: core.Pt(800), Height: core.Pt(500)}, Children: []core.Node{preparing("campus", late.Get)}}
	}, nsgotest.Size(800, 500))
	if len(a.Query("id:campus-preparing")) > 0 {
		t.Fatal("the line is there before anyone waits")
	}
	a.Post(func() { late.Set(true) })
	a.WaitFor("Preparing the 3D view…", 5*time.Second)
	a.Post(func() { late.Set(false) })
	a.WaitForGone("id:campus-preparing", 5*time.Second)
}
