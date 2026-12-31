//go:build !js

package daemoncmd

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/config"
)

// followedLog runs `kaji daemon logs --follow` on a log with the given text and returns its path and the lines that the command prints.
func followedLog(t *testing.T, text string, args ...string) (string, <-chan string) {
	t.Helper()
	home, stdout := cmdutil.FlagHome, os.Stdout
	cmdutil.FlagHome = t.TempDir()
	if err := os.WriteFile(filepath.Join(cmdutil.FlagHome, "config.yaml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cmdutil.FlagHome, config.DaemonLogName)
	appendTo(t, path, text)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	ctx, cancel := context.WithCancel(t.Context())
	cmd := newDaemonLogsCmd()
	cmd.SetArgs(append([]string{"--follow"}, args...))
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()
	lines := make(chan string, 1000)
	go func() {
		in := bufio.NewScanner(r)
		for in.Scan() {
			lines <- in.Text()
		}
		close(lines)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("following ended with %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("following did not end")
		}
		cmdutil.FlagHome, os.Stdout = home, stdout
		_ = w.Close()
		_, _ = io.Copy(io.Discard, r)
		_ = r.Close()
	})
	return path, lines
}

func appendTo(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func wantLines(t *testing.T, lines <-chan string, want ...string) {
	t.Helper()
	var got []string
	limit := time.After(10 * time.Second)
	for len(got) < len(want) {
		select {
		case l := <-lines:
			got = append(got, l)
		case <-limit:
			t.Fatalf("printed %q, want %q", got, want)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("printed %q, want %q", got, want)
	}
}

func TestFollowingTheLogGoesOnThroughARotation(t *testing.T) {
	path, lines := followedLog(t, "one\ntwo\nthree\n", "--lines", "2")
	wantLines(t, lines, "two", "three")
	appendTo(t, path, "four\n")
	wantLines(t, lines, "four")

	// The daemon's last lines before the rotation, and a new file that is already longer than the old one.
	appendTo(t, path, "five\n")
	if err := config.RotateLogIfLarge(path, 0); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("six", 100)
	appendTo(t, path, long+"\n")
	wantLines(t, lines, "five", long)
	appendTo(t, path, "seven\n")
	wantLines(t, lines, "seven")

	// Somebody emptied the file.
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	appendTo(t, path, "eight\n")
	wantLines(t, lines, "eight")
}

func TestFollowingStartsAtTheLastLines(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, c := range []struct {
		text  string
		lines int
		want  string
	}{
		{"", 3, ""},
		{"a\nb\n\nc\n", 2, "b\n\nc\n"},
		{"a\nb\nhalf", 2, "b\nhalf"},
		{"a\nb\n", 9, "a\nb\n"},
		{"a\nb\n", 0, "a\nb\n"},
		{strings.Repeat("x", logTailBytes) + "\nlast\n", 9, "last\n"},
	} {
		if err := os.WriteFile(f.Name(), []byte(c.text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := seekLastLines(f, c.lines); err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(f); err != nil || string(got) != c.want {
			t.Errorf("the last %d lines of %.20q start at %.20q (%v), want %q", c.lines, c.text, got, err, c.want)
		}
	}
}
