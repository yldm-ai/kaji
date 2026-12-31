//go:build !js

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The voice of the computer itself gives no audio. Asked for a file, it used to speak aloud before the command said so.
func TestSpeechSayDoesNotSpeakWhenItCannotSave(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the voice of the test is a shell script")
	}
	for _, name := range []string{"OPENAI_TTS_BASE_URL", "KAJI_DICTATION_TTS_PROVIDER", "KAJI_VOICE_TTS_PROVIDER"} {
		t.Setenv(name, "")
	}
	bin, spoke := t.TempDir(), filepath.Join(t.TempDir(), "spoke")
	for _, name := range []string{"say", "espeak"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho \"$@\" >>"+spoke+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	d := startCLIDaemon(t)
	file := filepath.Join(t.TempDir(), "hello.wav")
	if err := runCLIError(d.Addr(), "speech", "say", "into a file", "--save", file); err == nil || !strings.Contains(err.Error(), "speech service") {
		t.Errorf("saving the computer's own voice: %v", err)
	}
	// The voice speaks on after the answer, so what it said is read once the second text is heard.
	runCLICapture(t, d.Addr(), "speech", "say", "aloud")
	var said string
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && !strings.Contains(said, "aloud"); time.Sleep(20 * time.Millisecond) {
		b, _ := os.ReadFile(spoke)
		said = string(b)
	}
	if said != "-- aloud\n" {
		t.Errorf("the computer said %q", said)
	}
}
