package demohost

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/internal/locales"
)

// The demo speaks the language that the app shows for a locale.
func TestDemoSpeaksTheLanguageOfTheApp(t *testing.T) {
	for _, locale := range []string{"en-US", "ja-JP", "zh", "zh-CN", "zh-Hans-SG", "zh-TW", "zh-HK", "zh-Hant", "zh-Hant-TW", "de-DE", ""} {
		if got, want := wordsFor(locale).host, languages[locales.Catalog.Match(locale)].host; got != want {
			t.Errorf("for %q the demo is called %q, and the app shows %s, where it is %q", locale, got, locales.Catalog.Match(locale), want)
		}
	}
}
