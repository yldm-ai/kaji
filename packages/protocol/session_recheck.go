package protocol

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// DefaultRecheckNeedsAfter applies while recheck_needs_after is empty.
	DefaultRecheckNeedsAfter = 2 * time.Hour
	// MinRecheckNeedsAfter leaves someone the time to answer.
	MinRecheckNeedsAfter = 10 * time.Minute
	// MaxSessionRechecks is how often a session is asked about the same wait. What it still needs then only a person can give.
	MaxSessionRechecks = 3
)

// SessionRecheck says how often the daemon asked a session, which nobody had answered, whether it still needs what it waits for.
type SessionRecheck struct {
	Times int       `json:"times"`
	At    time.Time `json:"at"`
	// Restarted says that the agent was restarted for the last one, so that it reads its credentials anew.
	Restarted bool `json:"restarted,omitempty"`
}

// Text says in plain words what was done about the wait.
func (r SessionRecheck) Text(now time.Time) string {
	out := "Kaji asked the session once whether it still applies"
	if r.Times > 1 {
		out = fmt.Sprintf("Kaji asked the session %d times whether it still applies", r.Times)
	}
	out += ", last " + PlainAge(max(now.Sub(r.At), 0)) + " ago"
	if r.Restarted {
		out += " with its agent restarted"
	}
	return out + "."
}

// RecheckNeedsDelay is how long a session waits for an answer before the daemon asks it whether it still needs one, 0 for never.
func (c DaemonConfig) RecheckNeedsDelay() (time.Duration, error) {
	switch raw := strings.ToLower(strings.TrimSpace(c.RecheckNeedsAfter)); raw {
	case "":
		return DefaultRecheckNeedsAfter, nil
	case "off", "false", "0":
		return 0, nil
	default:
		d, err := ParseDuration(raw)
		if err != nil {
			return 0, fmt.Errorf("recheck_needs_after: %w", err)
		}
		if d < MinRecheckNeedsAfter {
			return 0, errors.New("recheck_needs_after must be a time of at least 10m, such as 2h, or off")
		}
		return d, nil
	}
}

// Rechecked returns p after the daemon asked the session about its wait at now. What the session needs stays until it says otherwise.
func (p *SessionProgress) Rechecked(restarted bool, now time.Time) *SessionProgress {
	var next SessionProgress
	if p != nil {
		next = *p
	}
	r := SessionRecheck{Times: 1, At: now, Restarted: restarted}
	if next.Recheck != nil {
		r.Times += next.Recheck.Times
	}
	next.Recheck = &r
	return &next
}

// RecheckDue reports whether a wait that began at since is due for the next recheck. The pause doubles each time.
func (p *SessionProgress) RecheckDue(since, now time.Time, delay time.Duration) bool {
	if delay <= 0 {
		return false
	}
	if p != nil && p.Recheck != nil {
		if p.Recheck.Times >= MaxSessionRechecks {
			return false
		}
		delay <<= p.Recheck.Times
		if p.Recheck.At.After(since) {
			since = p.Recheck.At
		}
	}
	return now.Sub(since) >= delay
}

// NeedsCredentials reports whether p needs an account, a key or a sign-in.
func (p *SessionProgress) NeedsCredentials() bool {
	if p != nil {
		for _, n := range p.Needs {
			if n.Kind == NeedCredentials {
				return true
			}
		}
	}
	return false
}

// RecheckPrompt asks a session that nobody answered since then whether it still needs what it waits for. signIn is about a turn that failed for a refused sign-in instead. merged are the pull requests of the session that were merged.
func RecheckPrompt(p *SessionProgress, since, now time.Time, signIn, restarted bool, merged []string) string {
	var b strings.Builder
	age := PlainAge(max(now.Sub(since), 0))
	if signIn {
		fmt.Fprintf(&b, "Your last turn failed %s ago because the sign-in was refused.", age)
	} else {
		fmt.Fprintf(&b, "Nobody has answered for %s what you said you need:", age)
		for _, n := range p.Needs {
			fmt.Fprintf(&b, "\n- %s: %s", cmp.Or(n.Kind, NeedInput), n.Text)
		}
		b.WriteString("\n\nCheck whether that still applies, by looking at the present state of what it is about.")
	}
	if restarted {
		b.WriteString(" Kaji restarted your agent, so it has read its credentials anew: try what was refused once more.")
	}
	if len(merged) > 0 {
		fmt.Fprintf(&b, " Merged by now: %s.", strings.Join(merged, ", "))
	}
	b.WriteString("\n\nThis message is a reminder of Kaji. It is no answer and approves nothing, so do not do what you asked permission for.")
	b.WriteString("\n- When everything you were asked for is finished, call report_progress with the phase done.")
	b.WriteString("\n- When you can go on without an answer, call report_progress with needs [] and go on.")
	b.WriteString("\n- When you still need it, report the same need again and end your turn.")
	return b.String()
}
