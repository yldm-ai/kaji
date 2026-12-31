//go:build !js

package cmdutil

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestFittingQR draws a long link only where all of it can be seen.
func TestFittingQR(t *testing.T) {
	link := "https://open.example.com/page/launcher?user_code=ABCD-EFGH&addons=" + strings.Repeat("eyJzY29wZXMi", 20)
	code, width, height, err := FittingQR(link, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(code, "\n"), "\n")
	if len(lines)+3 != height || utf8.RuneCountInString(lines[0]) != width {
		t.Errorf("a code of %d by %d says it needs %d by %d", utf8.RuneCountInString(lines[0]), len(lines), width, height)
	}
	for _, c := range []struct {
		w, h  int
		drawn bool
	}{{width, height, true}, {width - 1, height, false}, {width, height - 1, false}, {80, 24, false}} {
		if code, _, _, err := FittingQR(link, c.w, c.h); err != nil || (code != "") != c.drawn {
			t.Errorf("terminal of %d by %d: drawn = %v, %v", c.w, c.h, code != "", err)
		}
	}
}
