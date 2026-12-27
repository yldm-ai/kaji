//go:build !js && !ios && !android

package applog

import (
	"errors"
	"log"
	"log/slog"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

func TestLogOfTheApp(t *testing.T) {
	home := t.TempDir()
	f, err := open(home)
	if err != nil {
		t.Fatal(err)
	}
	before := slog.Default()
	t.Cleanup(func() { slog.SetDefault(before) })
	slog.SetDefault(logger(f))
	slog.Error("The local daemon did not start", "err", errors.New("exec format error"))
	log.Print("from the log package")
	lines, err := config.TailFile(home+"/"+name, 10, maxBytes)
	if err != nil || len(lines) != 2 || !strings.Contains(lines[0], `err="exec format error"`) || !strings.Contains(lines[1], "from the log package") {
		t.Fatalf("app.log: %q %v", lines, err)
	}
}
