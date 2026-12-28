//go:build !js

package gitbin

import (
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
)

func TestAnswerIsWholeOrNotThere(t *testing.T) {
	a, failed := NewAnswer(8), errors.New("exit status 1")
	for _, s := range []string{"four", "more"} {
		if n, err := io.WriteString(a, s); n != 4 || err != nil {
			t.Fatalf("wrote %d, %v", n, err)
		}
	}
	if a.String() != "fourmore" || a.Err(nil) != nil || a.Err(failed) != failed {
		t.Fatalf("an answer at the limit is %q, %v", a, a.Err(nil))
	}
	for range 2 {
		if n, err := io.WriteString(a, "x"); n != 1 || err != nil {
			t.Fatalf("the command is stopped: %d, %v", n, err)
		}
		if a.String() != "" || len(a.Bytes()) != 0 || !errors.Is(a.Err(nil), ErrLongAnswer) || !errors.Is(a.Err(failed), ErrLongAnswer) {
			t.Fatalf("a long answer is %q, %v", a, a.Err(failed))
		}
	}
	if got := a.Err(nil).Error(); got != "the answer is too long: more than 8 B, which Kaji does not read" {
		t.Errorf("it says %q", got)
	}
}

func TestMessagesKeepBeginningAndEnd(t *testing.T) {
	short := &Messages{}
	_, _ = io.WriteString(short, "fatal: ")
	_, _ = io.WriteString(short, "no such branch\n")
	if short.String() != "fatal: no such branch\n" {
		t.Errorf("short messages are %q", short)
	}
	for name, step := range map[string]int{"in lines": 100, "at once": 5 << 20} {
		all := "first" + strings.Repeat("x", 5<<20-9) + "last"
		m := &Messages{}
		for rest := all; rest != ""; {
			n := min(step, len(rest))
			if got, err := io.WriteString(m, rest[:n]); got != n || err != nil {
				t.Fatalf("%s: wrote %d, %v", name, got, err)
			}
			rest = rest[n:]
		}
		got := m.String()
		if !strings.HasPrefix(got, "firstx") || !strings.HasSuffix(got, "xlast") || strings.Count(got, "\n[4.5 MB left out here]\n") != 1 || len(got) > 2*messagesKept+100 {
			t.Errorf("%s: %d bytes are kept, from %q to %q", name, len(got), got[:20], got[len(got)-20:])
		}
	}
}

func TestMessagesKeepAsMuchAsTold(t *testing.T) {
	m := &Messages{Kept: 5}
	for range 100 {
		_, _ = io.WriteString(m, "0123456789")
	}
	if got := m.String(); got != "01234\n[990 B left out here]\n56789" {
		t.Errorf("it keeps %q", got)
	}
}

// exec.Cmd takes one writer for both streams.
func TestCommandFinishesPastTheLimit(t *testing.T) {
	a := NewAnswer(10)
	cmd := exec.CommandContext(t.Context(), "git", "help", "-a")
	cmd.Stdout, cmd.Stderr = a, a
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(a.Err(nil), ErrLongAnswer) {
		t.Errorf("the answer of git help is %q", a)
	}
}
