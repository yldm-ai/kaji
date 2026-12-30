//go:build !js

package session

import "bytes"

// A passage counts as repeated only when it is there word for word, several times in a row and over a long stretch, so thinking that comes back to a point in its own words is never stopped. The numbers are Alma's (MIT).
const (
	// thinkingTail is how much of the thinking is looked at, thinkingEnd the piece of its end that is looked for further back.
	thinkingTail = 32 << 10
	thinkingEnd  = 200
	// thinkingRepeats copies that cover thinkingSpan bytes make a loop.
	thinkingSpan    = 4000
	thinkingRepeats = 4
	// thinkingStep is how much is added between two looks.
	thinkingStep = 512
)

// thinkingGuard finds a turn whose model says one passage over and over while it thinks, which can go on until its output limit where nobody looks.
type thinkingGuard struct {
	off bool
	// tail is the end of the thinking since the last tool call.
	tail []byte
	// added is what came in since the last look.
	added int
}

// add takes the next piece of thinking and reports whether the model is stuck. After that it stays silent.
func (g *thinkingGuard) add(text string) bool {
	if g.off {
		return false
	}
	g.tail = append(g.tail, text...)
	g.added += len(text)
	if g.added < thinkingStep || len(g.tail) < thinkingSpan {
		return false
	}
	g.added = 0
	if len(g.tail) > 2*thinkingTail {
		g.tail = append(g.tail[:0], g.tail[len(g.tail)-thinkingTail:]...)
	}
	if !endsRepeating(g.tail[max(0, len(g.tail)-thinkingTail):]) {
		return false
	}
	g.off, g.tail = true, nil
	return true
}

// calledTool starts over: a model that acts is not stuck in its thoughts.
func (g *thinkingGuard) calledTool() { g.tail, g.added = g.tail[:0], 0 }

// endsRepeating reports whether s ends in one passage repeated byte for byte.
func endsRepeating(s []byte) bool {
	n := len(s)
	if n < thinkingSpan {
		return false
	}
	// The last bytes are found again one passage further back.
	i := bytes.LastIndex(s[:n-1], s[n-thinkingEnd:])
	if i < 0 {
		return false
	}
	period := n - thinkingEnd - i
	start := n - period
	for start > 0 && s[start-1] == s[start-1+period] {
		start--
	}
	return n-start >= max(thinkingSpan, thinkingRepeats*period)
}
