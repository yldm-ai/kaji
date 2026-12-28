//go:build !js

package state

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
)

func TestTerminalLookApply(t *testing.T) {
	st := workspace.Settings{FontSize: 13}
	TerminalLook{}.apply(&st)
	if st.FontSize != 13 || st.FontFamily != "" || st.Cursor != workspace.CursorBlock || st.SteadyCursor || st.MinimumContrast != 0 || *st.DarkColors != *terminal.DarkTheme() || *st.LightColors != *terminal.LightTheme() {
		t.Fatalf("Kaji's own look: %+v", st)
	}
	dracula, err := terminal.BundledTheme("Dracula")
	if err != nil {
		t.Fatal(err)
	}
	TerminalLook{Font: "Menlo", Size: 15, DarkTheme: "Dracula", LightTheme: "no such theme", Cursor: TerminalCursorBar, SteadyCursor: true, Contrast: 4.5}.apply(&st)
	if st.FontSize != 15 || st.FontFamily != "Menlo" || st.Cursor != workspace.CursorBar || !st.SteadyCursor || st.MinimumContrast != 4.5 || *st.DarkColors != *dracula || *st.LightColors != *terminal.LightTheme() {
		t.Fatalf("a chosen look: %+v", st)
	}
}

// Terminals have the colors of the app's schemes until the user picks some for them.
func TestTerminalFollowsTheScheme(t *testing.T) {
	for scheme, name := range schemeTerminals {
		if _, err := terminal.BundledTheme(name); err != nil {
			t.Errorf("%s: %v", scheme, err)
		}
	}
	cx := core.NewRoot(core.RootOptions{Storage: core.NewStore(mapBackend{}), Post: func(func()) {}})
	s := &AppState{Scope: cx, TerminalLook: core.NewPersisted(cx, "kaji.terminalLook", TerminalLook{}, core.PersistOptions{}), PluginTheme: core.NewPersisted(cx, "kaji.pluginTheme", "", core.PersistOptions{})}
	s.Shell = &ShellUIState{app: s, ThemeVariant: core.NewPersisted(cx, "kaji.themeVariant", "", core.PersistOptions{}), LightVariant: core.NewPersisted(cx, "kaji.lightVariant", "", core.PersistOptions{})}
	look := func() (got TerminalLook) {
		s.Scope.Untrack(func() { got = s.TerminalLook.Get().inScheme(s) })
		return got
	}
	if got := look(); got != (TerminalLook{}) {
		t.Fatalf("Kaji's own colors: %+v", got)
	}
	_ = s.Shell.ThemeVariant.Set("nord")
	_ = s.Shell.LightVariant.Set("solarized-light")
	if got := look(); got != (TerminalLook{DarkTheme: "Nord", LightTheme: "iTerm2 Solarized Light"}) {
		t.Fatalf("the schemes' colors: %+v", got)
	}
	s.UpdateTerminalLook(func(l *TerminalLook) { l.DarkTheme = "Dracula" })
	if got := look(); got != (TerminalLook{DarkTheme: "Dracula", LightTheme: "iTerm2 Solarized Light"}) {
		t.Fatalf("a color theme of the terminal's own: %+v", got)
	}
	_ = s.PluginTheme.Set("plugin/theme")
	if got := look(); got != (TerminalLook{DarkTheme: "Dracula"}) {
		t.Fatalf("beside a plugin's theme: %+v", got)
	}
}

func TestTerminalLookTakesConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	if apps := TerminalApps(); len(apps) != 0 {
		t.Fatalf("apps without a config: %v", apps)
	}
	dir := filepath.Join(home, "config", "ghostty")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte("font-family = Menlo\nfont-size = 14.5\ntheme = dark:Dracula,light:gone\ncursor-style-blink = false\nminimum-contrast = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if apps := TerminalApps(); len(apps) != 1 || apps[0].ID != "ghostty" {
		t.Fatalf("apps with a config: %v", apps)
	}
	cx := core.NewRoot(core.RootOptions{Storage: core.NewStore(mapBackend{}), Post: func(func()) {}})
	s := &AppState{Scope: cx, TerminalLook: core.NewPersisted(cx, "kaji.terminalLook", TerminalLook{}, core.PersistOptions{})}
	s.UpdateTerminalLook(func(l *TerminalLook) { l.Cursor, l.LightTheme = TerminalCursorUnderline, "GitHub Light Default" })
	if err := s.ImportTerminalLook("ghostty"); err != nil {
		t.Fatal(err)
	}
	if got, want := s.TerminalLook.GetUntracked(), (TerminalLook{Font: "Menlo", Size: 14.5, DarkTheme: "Dracula", LightTheme: "GitHub Light Default", Cursor: TerminalCursorUnderline, SteadyCursor: true, Contrast: 3}); got != want {
		t.Fatalf("imported %+v, want %+v", got, want)
	}
	if err := s.ImportTerminalLook("kitty"); err == nil {
		t.Fatal("a missing config imported")
	}
}

func TestTerminalLookTakesAlacrittyConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	if err := os.Mkdir(filepath.Join(home, "alacritty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "alacritty", "alacritty.toml"), []byte("[font]\nsize = 14.5 # comfortable\nnormal = { family = \"Menlo\" }\n[cursor]\nstyle = { shape = \"Beam\", blinking = \"Off\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cx := core.NewRoot(core.RootOptions{Storage: core.NewStore(mapBackend{}), Post: func(func()) {}})
	s := &AppState{Scope: cx, TerminalLook: core.NewPersisted(cx, "kaji.terminalLook", TerminalLook{}, core.PersistOptions{})}
	if err := s.ImportTerminalLook("alacritty"); err != nil {
		t.Fatal(err)
	}
	if got, want := s.TerminalLook.GetUntracked(), (TerminalLook{Font: "Menlo", Size: 14.5, Cursor: TerminalCursorBar, SteadyCursor: true}); got != want {
		t.Fatalf("imported %+v, want %+v", got, want)
	}
}
