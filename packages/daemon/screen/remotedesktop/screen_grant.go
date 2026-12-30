package remotedesktop

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ScreenGrantUse is the kaji command that prints what macOS says to a new process about recording the screen, a protocol.RemoteDesktopPerm value.
const ScreenGrantUse = "_screen-grant"

const (
	// screenGrantTTL is how long a refusal seen by a new process stands before another one is asked.
	screenGrantTTL = 3 * time.Second
	// screenGrantTimeout bounds one question. A busy Mac checks a program for seconds before it starts.
	screenGrantTimeout = 10 * time.Second
)

// screenGrant is the Screen Recording grant as a new process sees it. macOS answers a process that was refused once with the same refusal until it ends, so a daemon that runs while its user allows the recording never hears of it.
type screenGrant struct {
	// ask runs a new process and reports whether it may record the screen; nil is never.
	ask func() bool

	mu      sync.Mutex
	granted bool
	asked   time.Time
}

// Granted reports whether a new process may record the screen. Like macOS's own answer to a running process, a grant once seen stands until this one ends.
func (g *screenGrant) Granted() bool {
	if g.ask == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.granted && (g.asked.IsZero() || time.Since(g.asked) >= screenGrantTTL) {
		g.granted = g.ask()
		g.asked = time.Now()
	}
	return g.granted
}

// askScreenGrant asks through a new process of kajiCLI.
func askScreenGrant(kajiCLI string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), screenGrantTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, kajiCLI, ScreenGrantUse).Output()
	return err == nil && strings.TrimSpace(string(out)) == protocol.RemoteDesktopPermGranted
}
