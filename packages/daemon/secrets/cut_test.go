package secrets

import (
	"math/rand/v2"
	"slices"
	"strings"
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

// A value that ends with what it begins with looks like the rest of itself. Taking that off would leave the other part of a whole value in the text.
func TestCutTailKeepsAWholeValueTogether(t *testing.T) {
	r := NewRedactor(map[string]string{"KEY": "abcdefgha", "OTHER": "xyz-0123-sk-", "THIRD": "sk-4567-9999"})
	for in, want := range map[string]string{
		"abcdefgha rest":    protocol.RedactedMarker("KEY") + " rest",
		"sk-4567-9999 rest": protocol.RedactedMarker("THIRD") + " rest",
		"haabcdefgha rest":  protocol.RedactedMarker("KEY") + " rest",
		"a rest":            " rest",
	} {
		if got := r.RedactTail(in); got != want {
			t.Errorf("RedactTail(%q) = %q, want %q", in, got, want)
		}
		if got := r.RedactAround("Q\n...\n"+in, "\n...\n"); got != "Q\n...\n"+want {
			t.Errorf("RedactAround(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestCutTailAtEveryPlace cuts generated texts at every place. Of a value that the cut went through nothing stays, and every whole value behind the cut is masked. Few letters make the values overlap each other and themselves.
func TestCutTailAtEveryPlace(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1654, 1))
	word := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = "abc"[rnd.IntN(3)]
		}
		return string(b)
	}
	for range 3000 {
		values := map[string]string{}
		for _, name := range []string{"A", "B", "C"}[:1+rnd.IntN(3)] {
			values[name] = word(protocol.MinSecretValueLen + rnd.IntN(4))
		}
		r := NewRedactor(values)
		var text string
		for range 4 {
			text += []string{"", " ", word(1 + rnd.IntN(3))}[rnd.IntN(3)] + values[[]string{"A", "B", "C"}[rnd.IntN(len(values))]]
		}
		for at := range text {
			s := text[at:]
			n := r.CutTail(s)
			// masked[i] tells whether byte i is dropped or hidden, leftmost and longest first.
			masked := make([]bool, len(s))
			for i := range n {
				masked[i] = true
			}
			for i := n; i < len(s); {
				size := 0
				for _, p := range r.patterns {
					if strings.HasPrefix(s[i:], p) {
						size = max(size, len(p))
					}
				}
				for j := range size {
					masked[i+j] = true
				}
				i += max(size, 1)
			}
			for _, p := range r.patterns {
				for i := 0; i < n; i++ {
					if strings.HasPrefix(s[i:], p) && i+len(p) > n {
						t.Fatalf("values %v: the cut of %q at %d goes through the whole value %q at %d", values, s, n, p, i)
					}
				}
				for k := 1; k < min(len(p), len(s)+1); k++ {
					if strings.HasPrefix(s, p[len(p)-k:]) && slices.Contains(masked[:k], false) {
						t.Fatalf("values %v: %q still shows a part of the last %d bytes of %q after a cut at %d", values, s, k, p, n)
					}
				}
			}
		}
	}
}
