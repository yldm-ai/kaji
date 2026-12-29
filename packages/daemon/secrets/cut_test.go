package secrets

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestRedactCutTexts masks what a cut left of a value, at the start of a kept end and on both sides of a dropped middle.
func TestRedactCutTexts(t *testing.T) {
	r := NewRedactor(map[string]string{"KEY": "sk-0123456789"})
	marker := protocol.RedactedMarker("KEY")
	for in, want := range map[string]string{"456789 then sk-0123456789": " then " + marker, "sk-0123456789 x": marker + " x", "clean text": "clean text", "": ""} {
		if got := r.RedactTail(in); got != want {
			t.Errorf("RedactTail(%q) = %q, want %q", in, got, want)
		}
	}
	const middle = "\n...\n"
	for in, want := range map[string]string{
		"a sk-0123" + middle + "456789 b":                           "a " + middle + " b",
		"sk-0123456789" + middle + "b" + middle + "9 sk-0123456789": marker + middle + "b" + middle + " " + marker,
		"456789 whole sk-0123":                                      "456789 whole sk-0123",
	} {
		if got := r.RedactAround(in, middle); got != want {
			t.Errorf("RedactAround(%q) = %q, want %q", in, got, want)
		}
	}
	var none *Redactor
	if none.RedactTail("x") != "x" || none.RedactAround("a"+middle+"b", middle) != "a"+middle+"b" {
		t.Error("a redactor without secrets changed the text")
	}
}
