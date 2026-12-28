package state

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

func TestConnLog(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	l := newConnLog(cx)
	start := time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)
	l.add(start, "connected")
	for i := range 3 {
		l.add(start.Add(time.Hour+time.Duration(i)*time.Second), "failed: no route")
	}
	now := start.Add(time.Hour + time.Minute)
	if got, want := l.Text(now, 0), "2026-05-04 09:00:00  connected\n2026-05-04 10:00:00  failed: no route (3 times, last 2026-05-04 10:00:02)\n"; got != want {
		t.Errorf("all:\n%swant:\n%s", got, want)
	}
	if got := l.Text(now, 10*time.Minute); strings.Contains(got, "connected") || !strings.Contains(got, "no route") {
		t.Errorf("last ten minutes:\n%s", got)
	}
	for i := range 2 * connLogLimit {
		l.add(now, fmt.Sprint("event ", i))
	}
	if n := strings.Count(l.Text(now, 0), "\n"); n != connLogLimit {
		t.Errorf("it keeps %d events, want %d", n, connLogLimit)
	}
}
