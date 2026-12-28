package shortcuts

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func BenchmarkScopeActionScan(b *testing.B) {
	scopes := []state.ShortcutScope{state.ScopeComposer, state.ScopeList, state.ScopeReview, state.ScopeDispatch}
	byScope := actionsByScope()
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for range b.N {
		for _, sc := range scopes {
			for _, a := range byScope[sc] {
				sink += len(a.ID)
			}
		}
	}
	if sink == 0 {
		b.Fatal("unexpected zero")
	}
}
