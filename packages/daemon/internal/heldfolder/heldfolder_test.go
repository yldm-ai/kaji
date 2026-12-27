//go:build !js

package heldfolder

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestCheck(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	for name, d := range map[string]string{"a folder": dir, "no folder": "", "one that does not exist": filepath.Join(dir, "gone")} {
		if err := Check(ctx, d, time.Minute); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	held := t.TempDir()
	release := Hold(held)
	defer release()
	var silent *Error
	if err := Check(ctx, held, 30*time.Millisecond); !errors.As(err, &silent) || silent.Dir != held {
		t.Fatalf("a held folder: %v", err)
	}
	// Whoever comes later knows it at once.
	start := time.Now()
	if err := Check(ctx, held, 30*time.Millisecond); !errors.As(err, &silent) || time.Since(start) > 20*time.Millisecond {
		t.Fatalf("the second question took %v: %v", time.Since(start), err)
	}
	if err := Check(ctx, dir, time.Minute); err != nil {
		t.Fatalf("another folder beside a held one: %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := Check(canceled, held, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("a question that was withdrawn: %v", err)
	}

	release()
	if err := Check(ctx, held, time.Minute); err != nil {
		t.Fatalf("a folder that answers again: %v", err)
	}
}
