package secrets

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A secret that is an address shares its beginning with every other address of a log, and a value may stand in every line. Neither may make the time grow with the square of the text: both texts took seconds when it did, and take milliseconds.
func TestRedactGoesThroughATextOnce(t *testing.T) {
	const hook = "https://hooks.example.com/services/T000/B000/abcdefabcdef"
	r := NewRedactor(map[string]string{"HOOK": hook})
	filler := strings.Repeat("x", 1000) + "\n"
	for name, text := range map[string]string{
		"other addresses": strings.Repeat("GET https://registry.example.org/some/package/file-1.2.3.tgz 200 in 12ms\n", 20000) + hook,
		"many values":     strings.Repeat(hook+filler, 4000),
	} {
		began := time.Now()
		got := r.Redact(text)
		took := time.Since(began)
		if want := strings.ReplaceAll(text, hook, protocol.RedactedMarker("HOOK")); got != want {
			if strings.Contains(got, hook) {
				t.Errorf("%s: the value is left in the text", name)
			} else {
				t.Errorf("%s: the text differs: %q", name, got[max(0, len(got)-80):])
			}
		}
		if took > 2*time.Second {
			t.Errorf("%s: took %v", name, took)
		}
	}
}
