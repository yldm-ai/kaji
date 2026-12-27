package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// A phone and a tablet have no wizard that asks for the language, so they start in the system's.
func TestFirstLanguage(t *testing.T) {
	for name, c := range map[string]struct {
		idiom core.Idiom
		want  string
	}{
		"phone":   {core.IdiomPhone, ""},
		"tablet":  {core.IdiomTablet, ""},
		"desktop": {core.IdiomDesktop, "zh-Hans"},
	} {
		t.Run(name, func(t *testing.T) {
			var s *AppState
			nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = NewAppState(cx, BootOptions{SkipFirstRun: true})
				MountTestPages(s)
				return core.View{}
			}, nsgotest.Idiom(c.idiom), nsgotest.Secrets(map[string]string{}))
			if got := s.LanguagePref.GetUntracked(); got != c.want {
				t.Fatalf("the language is %q, want %q", got, c.want)
			}
		})
	}
}
