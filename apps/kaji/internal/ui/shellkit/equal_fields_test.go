package shellkit

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fieldcheck"
)

func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, EqualProjectSuggestion)
}
