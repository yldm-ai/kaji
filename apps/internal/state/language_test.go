package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// Every device starts in the system's language until the user picks one.
func TestFirstLanguage(t *testing.T) {
	for name, idiom := range map[string]core.Idiom{"phone": core.IdiomPhone, "tablet": core.IdiomTablet, "desktop": core.IdiomDesktop} {
		t.Run(name, func(t *testing.T) {
			var s *AppState
			nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = NewAppState(cx, BootOptions{SkipFirstRun: true})
				mountTestPages(s)
				return core.View{}
			}, nsgotest.Idiom(idiom), nsgotest.Secrets(map[string]string{}))
			if got := s.LanguagePref.GetUntracked(); got != "" {
				t.Fatalf("the language is %q, want the system's (empty)", got)
			}
		})
	}
}
