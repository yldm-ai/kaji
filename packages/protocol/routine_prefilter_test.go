package protocol

import (
	"math/rand/v2"
	"regexp"
	"regexp/syntax"
	"strings"
	"testing"
)

// matching writes a text that re matches, up to what stands around it.
func matching(d *rand.Rand, re *syntax.Regexp, b *strings.Builder) {
	times := func(from, more int) {
		for range from + d.IntN(more+1) {
			matching(d, re.Sub[0], b)
		}
	}
	switch re.Op {
	case syntax.OpLiteral:
		b.WriteString(string(re.Rune))
	case syntax.OpCharClass:
		at := 2 * d.IntN(len(re.Rune)/2)
		b.WriteRune(re.Rune[at] + d.Int32N(re.Rune[at+1]-re.Rune[at]+1))
	case syntax.OpCapture:
		matching(d, re.Sub[0], b)
	case syntax.OpConcat:
		for _, sub := range re.Sub {
			matching(d, sub, b)
		}
	case syntax.OpAlternate:
		matching(d, re.Sub[d.IntN(len(re.Sub))], b)
	case syntax.OpQuest:
		times(0, 1)
	case syntax.OpStar:
		times(0, 3)
	case syntax.OpPlus:
		times(1, 3)
	case syntax.OpRepeat:
		hi := re.Max
		if hi < 0 || hi > re.Min+3 {
			hi = re.Min + 3
		}
		for range re.Min + d.IntN(hi-re.Min+1) {
			matching(d, re.Sub[0], b)
		}
	case syntax.OpAnyCharNotNL, syntax.OpAnyChar:
		b.WriteByte('a')
	}
}

// A word that is in an expression but not in its prefilter would let an ask through that is for a person.
func TestPrefiltersFindWhatTheirExpressionsFind(t *testing.T) {
	for _, c := range []struct {
		re        *regexp.Regexp
		prefilter func(string) bool
		prefix    string
		suffix    string
		lower     bool
	}{
		{riskyContext, maybeRiskyContext, "then ", " it", true},
		{askPhrase, maybeAskPhrase, "then ", " it", true},
		{highRiskCommand, maybeHighRiskCommand, " ", " ", false},
		{keyShapes, containsKeyAnchor, "", "", false},
		{privateKeys, containsKeyAnchor, "", "", false},
		{keyBegins, containsKeyAnchor, "", "", false},
		{privateKeyBegins, containsKeyAnchor, "", "", false},
	} {
		tree, err := syntax.Parse(c.re.String(), syntax.Perl)
		if err != nil {
			t.Fatal(err)
		}
		d := rand.New(rand.NewPCG(1, 2))
		matched := 0
		for range 20000 {
			var b strings.Builder
			b.WriteString(c.prefix)
			matching(d, tree, &b)
			b.WriteString(c.suffix)
			s := b.String()
			if c.lower {
				s = strings.ToLower(s)
			}
			if !c.re.MatchString(s) {
				continue
			}
			matched++
			if !c.prefilter(s) {
				t.Fatalf("the prefilter leaves out %q, which %s matches", s, c.re)
			}
		}
		if matched < 5000 {
			t.Errorf("only %d of the texts match %s", matched, c.re)
		}
	}
}
