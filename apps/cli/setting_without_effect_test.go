//go:build !js

package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
)

func TestConfigSetTellsOfASettingWithoutEffect(t *testing.T) {
	home := t.TempDir()
	set := func(path, value string) string {
		t.Helper()
		cmdutil.FlagHost, cmdutil.FlagHome, cmdutil.FlagToken, cmdutil.FlagFormat, cmdutil.FlagJSONOut, cmdutil.FlagQuiet, cmdutil.FlagNoHeaders = "", "", "", cmdutil.FormatTable, false, false, false
		stdoutMu.Lock()
		defer stdoutMu.Unlock()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		old := os.Stderr
		os.Stderr = w
		root := newRootCmd()
		root.SetArgs([]string{"--home", home, "daemon", "config", "set", path, value})
		err = root.Execute()
		os.Stderr = old
		_ = w.Close()
		out, _ := io.ReadAll(r)
		if err != nil {
			t.Fatalf("set %s: %v", path, err)
		}
		return string(out)
	}
	for _, path := range []string{"require_protected_security", "serve_web_ui"} {
		if got := set(path, "false"); !strings.Contains(got, path+" has no effect") {
			t.Errorf("setting %s says %q", path, got)
		}
	}
	if got := set("keep_awake", "off"); strings.Contains(got, "no effect") {
		t.Errorf("setting keep_awake says %q", got)
	}
}
