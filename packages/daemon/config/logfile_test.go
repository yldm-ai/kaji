//go:build !js

package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogFileKeepsWritingWhenItCannotRotate(t *testing.T) {
	path := filepath.Join(t.TempDir(), DaemonLogName)
	// A folder with something in it takes the place of the backup, so the rename fails.
	if err := os.MkdirAll(filepath.Join(path+".1", "kept"), 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLogFile(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"first..\n", "second.\n", "third..\n"} {
		if _, err := l.Write([]byte(line)); err != nil {
			t.Fatalf("write %q: %v", line, err)
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "first..\nsecond.\nthird..\n" {
		t.Fatalf("log: %q, %v", b, err)
	}
	// Once the backup can be replaced, the log rotates again.
	if err := os.RemoveAll(path + ".1"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Write([]byte("fourth.\n")); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(path + ".1")
	if err != nil || !strings.HasSuffix(string(backup), "third..\n") {
		t.Fatalf("backup: %q, %v", backup, err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Write([]byte("late\n")); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("write after close: %v", err)
	}
}
