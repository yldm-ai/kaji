//go:build !js

package placement

import (
	"errors"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPlacementHistoryWithoutPage(t *testing.T) {
	c := &clock{time.Unix(100000, 0)}
	f, p := newFake(c, "", "a")
	cpu := 91.25
	f.answer("a", protocol.HostLoad{Reason: protocol.PlacementCPU, CPUPercent: &cpu, Caps: protocol.PlacementConfig{MaxCPUPercent: 80}}, nil)
	watch(t, p, c, time.Minute)
	cpu = 45
	f.answer("a", protocol.HostLoad{}, nil)
	watch(t, p, c, time.Minute)
	f.hosts[1].Online = false
	watch(t, p, c, time.Minute)
	f.hosts[1].Online = true
	f.answer("a", protocol.HostLoad{}, errors.New("timeout"))
	watch(t, p, c, time.Minute)
	spans := p.PlacementHistory("a")
	if len(spans) != 4 || spans[0].Reason != "cpu" || spans[1].Reason != "" || spans[2].Reason != "offline" || spans[3].Reason != "no_answer" {
		t.Fatalf("observations %+v", spans)
	}
	if spans[0].End != 100060 || spans[1].Start != spans[0].End || *spans[0].Value != 91.3 || spans[0].Limit != 80 {
		t.Fatalf("first change %+v", spans[0])
	}
	*spans[0].Value = 0
	spans[3].Reason = "bad"
	if s := p.PlacementHistory("a"); *s[0].Value != 91.3 || s[3].Reason != "no_answer" {
		t.Fatal("shared history")
	}
	f.hosts = f.hosts[:1]
	p.Refresh(t.Context())
	if p.PlacementHistory("a") != nil {
		t.Error("removed host retained")
	}
}

func TestPlacementHistoryGapsAndBounds(t *testing.T) {
	c := &clock{time.Unix(100000, 0)}
	_, p := newFake(c, "")
	p.Refresh(t.Context())
	c.t = c.t.Add(time.Hour)
	p.Refresh(t.Context())
	if spans := p.PlacementHistory(""); len(spans) != 2 || spans[0].End != 100000 {
		t.Fatalf("gap counted as observed: %+v", spans)
	}
	c.t = c.t.Add(24 * time.Hour)
	if s := p.PlacementHistory(""); len(s) != 0 {
		t.Fatal(s)
	}
	var spans placementHistory
	load := &protocol.HostLoad{}
	for i := 0; i < 300; i++ {
		spans.observe(int64(i), []string{"", "memory"}[i%2], load)
	}
	if len(spans) != spanCount || spans[0].Start != 300-spanCount || spans[len(spans)-1].End != 299 {
		t.Fatal("wrong retention")
	}
	spans.observe(10, "disk", &protocol.HostLoad{DiskFree: ptr(uint64(1 << 29))})
	if len(spans) != 1 || *spans[0].Value != 0.5 {
		t.Fatal("clock rollback", spans)
	}
}
