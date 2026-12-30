//go:build unix && !ios && !android

package selfupdate

import (
	"errors"
	"testing"
	"time"
)

// A daemon that hangs while it becomes another build answers nobody and is started again by nobody.
func TestAReplacementThatHangsEndsTheDaemon(t *testing.T) {
	ended, refused := make(chan struct{}), errors.New("refused")
	hangs := func(string, []string, []string) error { <-ended; return refused }
	if err := replaceProgram(hangs, 10*time.Millisecond, func() { close(ended) }, "/build", nil, nil); err != refused {
		t.Fatalf("got %v", err)
	}
	fails := func(string, []string, []string) error { return refused }
	if err := replaceProgram(fails, 50*time.Millisecond, func() { t.Error("ended a daemon that goes on with its old build") }, "/build", nil, nil); err != refused {
		t.Fatalf("got %v", err)
	}
	time.Sleep(100 * time.Millisecond)
}
