//go:build !js

package gitbin

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ErrLongAnswer is why an answer that is longer than its Answer takes was not read.
var ErrLongAnswer = errors.New("the answer is too long")

// Answer is the output of a command that is read as a whole, for exec.Cmd's Stdout. One that grows past the limit is dropped, all of it: half a list of changed files looks like a whole one. The command itself runs to its end, since it may be in the middle of writing.
type Answer struct {
	buf  bytes.Buffer
	max  int
	long bool
}

// NewAnswer returns an Answer that takes up to limit bytes.
func NewAnswer(limit int) *Answer { return &Answer{max: limit} }

func (a *Answer) Write(p []byte) (int, error) {
	switch {
	case a.long:
	case a.buf.Len()+len(p) > a.max:
		a.long, a.buf = true, bytes.Buffer{}
	default:
		a.buf.Write(p)
	}
	return len(p), nil
}

// Bytes is the answer, empty when it was too long.
func (a *Answer) Bytes() []byte { return a.buf.Bytes() }

// String is Bytes as text.
func (a *Answer) String() string { return a.buf.String() }

// Err says that the answer was too long, or is err. It comes before the command's own failure, because some commands also say "nothing found" by failing.
func (a *Answer) Err(err error) error {
	if !a.long {
		return err
	}
	return fmt.Errorf("%w: more than %s, which Kaji does not read", ErrLongAnswer, protocol.FormatBytes(uint64(a.max)))
}

// Messages is what a command says to people, for exec.Cmd's Stderr. Of a long one it keeps the beginning and the end, and says how much is missing between them.
type Messages struct {
	// Kept is how many bytes it keeps of the beginning, and again of the end. 0 means messagesKept.
	Kept int

	head, tail []byte
	cut        int
}

const messagesKept = 256 << 10

func (m *Messages) kept() int { return cmp.Or(m.Kept, messagesKept) }

func (m *Messages) Write(p []byte) (int, error) {
	n, kept := len(p), m.kept()
	k := min(n, kept-len(m.head))
	m.head, p = append(m.head, p[:k]...), p[k:]
	if over := len(p) - kept; over > 0 {
		m.cut += over
		p = p[over:]
	}
	m.tail = append(m.tail, p...)
	// The end moves forward in large steps, so that a command that writes line by line does not copy it each time.
	if len(m.tail) > 2*kept {
		m.trim()
	}
	return n, nil
}

func (m *Messages) trim() {
	if over := len(m.tail) - m.kept(); over > 0 {
		m.cut += over
		m.tail = append(m.tail[:0], m.tail[over:]...)
	}
}

func (m *Messages) String() string {
	m.trim()
	if m.cut == 0 {
		return string(m.head) + string(m.tail)
	}
	return fmt.Sprintf("%s\n[%s left out here]\n%s", m.head, protocol.FormatBytes(uint64(m.cut)), m.tail)
}
