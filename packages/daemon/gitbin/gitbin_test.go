//go:build !js

package gitbin

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestGitIsFoundOnceItIsInstalled(t *testing.T) {
	looks, there := 0, false
	was := look
	look = func() bool { looks++; return there }
	found.Store(false)
	missing.Store(0)
	t.Cleanup(func() { look = was; found.Store(false); missing.Store(0) })

	for range 3 {
		if err := Command(context.Background(), "--version").Run(); !errors.Is(err, ErrMissing) {
			t.Fatalf("a command without git ends with %v", err)
		}
	}
	if looks != 1 {
		t.Fatalf("looked for git %d times in a moment", looks)
	}
	there = true
	missing.Store(time.Now().Add(-lookAgain).UnixNano())
	if Missing() || Missing() || looks != 2 {
		t.Fatalf("git is not found after it was installed, after %d looks", looks)
	}
}
