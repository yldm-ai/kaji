//go:build !js

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKilnSaveKeepsOnlyModels(t *testing.T) {
	d := startCLIDaemon(t)
	dir := t.TempDir()
	model, note, copied := filepath.Join(dir, "robot.glb"), filepath.Join(dir, "note.txt"), filepath.Join(dir, "copy.glb")
	for path, data := range map[string]string{model: "glTF model", note: "a note"} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := runCLIError(d.Addr(), "kiln", "save", note, copied); err == nil || !strings.Contains(err.Error(), "note.txt is not a GLB model") {
		t.Errorf("saving a note as a model: %v", err)
	}
	if _, err := os.Stat(copied); err == nil {
		t.Error("a note was saved as a model")
	}
	runCLICapture(t, d.Addr(), "kiln", "save", model, copied)
	if b, err := os.ReadFile(copied); err != nil || string(b) != "glTF model" {
		t.Errorf("the saved model is %q, %v", b, err)
	}
}
