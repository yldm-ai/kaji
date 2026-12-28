//go:build !js

package scripts

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestALargeMakefileIsReadQuickly reads makefiles of the largest size that is looked at, in which every name is another one.
func TestALargeMakefileIsReadQuickly(t *testing.T) {
	var names strings.Builder
	for i := 0; names.Len() < maxDeclaringFile/2-64; i++ {
		fmt.Fprintf(&names, " t%x", i)
	}
	for name, makefile := range map[string]string{
		"targets":          names.String()[1:] + ":\n",
		"targets in vain":  names.String()[1:] + ":\n.PHONY:" + strings.ReplaceAll(names.String(), " t", " p") + "\n",
		"targets by PHONY": names.String()[1:] + ":\n.PHONY:" + names.String() + "\n",
	} {
		if len(makefile) > maxDeclaringFile {
			t.Fatalf("%s: %d bytes are not looked at", name, len(makefile))
		}
		start := time.Now()
		got := makeTargets([]byte(makefile))
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s: %d bytes took %s", name, len(makefile), d)
		}
		if want := strings.Fields(names.String())[:maxDeclared]; !slices.Equal(got, want) {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}
