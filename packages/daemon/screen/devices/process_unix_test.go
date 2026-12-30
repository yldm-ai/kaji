//go:build !windows && !js

package devices

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestProcessAliveOfAnotherUser(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may signal every process")
	}
	if !processAlive(1) {
		t.Fatal("process 1 is said to have ended")
	}
	if processAlive(0) || processAlive(-1) {
		t.Fatal("no process has such an ID")
	}
}

// A device that took too long to start is killed with the programs it started, which would keep the next one from starting.
func TestKillTinydroidWithItsPrograms(t *testing.T) {
	dir := t.TempDir()
	bin, started := filepath.Join(dir, "tinydroid"), filepath.Join(dir, "started")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nsleep 60 &\necho $! > \"$1.new\" && mv \"$1.new\" \"$1\"\nwait\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, ended, kill, err := logsIn(dir).launchTinydroid(bin, []string{started})
	if err != nil {
		t.Fatal(err)
	}
	child := 0
	for end := time.Now().Add(10 * time.Second); child == 0 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		b, _ := os.ReadFile(started)
		child, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	kill()
	<-ended
	if child == 0 {
		t.Fatal("the program did not start")
	}
	defer func() { _ = terminateProcess(child) }()
	for end := time.Now().Add(5 * time.Second); processAlive(child); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("a program of the device goes on running")
		}
	}
}
