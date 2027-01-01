package acceptance

import (
	"strings"
	"testing"
)

const head = "0123456789abcdef0123456789abcdef01234567"

const good = `## Summary

Something.

## Acceptance

- Commit: 0123456789
- Device: iPhone 18 Pro, iOS 27.0
- **Steps**: opened Team, tapped a bot
- Result: PASS
- Evidence: https://example.com/shot.png

## Tests

- Result: FAIL is what a test of another section says
`

func TestCheck(t *testing.T) {
	without := func(line string) string {
		var out []string
		for l := range strings.Lines(good) {
			if !strings.Contains(l, line) {
				out = append(out, l)
			}
		}
		return strings.Join(out, "")
	}
	for _, c := range []struct{ name, body, want string }{
		{"complete", good, ""},
		{"Windows line ends", strings.ReplaceAll(good, "\n", "\r\n"), ""},
		{"a commit as code", strings.Replace(good, "0123456789", "`0123456789`", 1), ""},
		{"a picture", strings.Replace(good, "https://example.com/shot.png", "![Team](https://example.com/shot.png)", 1), ""},
		{"a picture as a tag", strings.Replace(good, "https://example.com/shot.png", `<img width="300" src="https://example.com/shot.png">`, 1), ""},
		{"output in a block", strings.Replace(good, "- Evidence: https://example.com/shot.png", "- Evidence: below\n\n```\n# tasks\n3 in review\n```", 1), ""},
		{"steps as a list", strings.Replace(good, "- **Steps**: opened Team, tapped a bot", "- Steps:\n  1. opened Team\n  2. tapped a bot", 1), ""},
		{"nothing", "", `no section "Acceptance"`},
		{"only in a comment", "<!--\n" + good + "\n-->", `no section "Acceptance"`},
		{"only in a code block", "```\n" + good + "\n```", `no section "Acceptance"`},
		{"the format as it is", Format, "commit is missing"},
		{"no device", without("Device"), "device is missing"},
		{"no steps", without("Steps"), "steps is missing"},
		{"no result", without("Result: PASS"), "result is missing"},
		{"no evidence", without("Evidence"), "evidence is missing"},
		{"only words", strings.Replace(good, "https://example.com/shot.png", "it works", 1), "evidence is the address"},
		{"an empty block", strings.Replace(good, "https://example.com/shot.png", "below\n\n```\n```", 1), "evidence is the address"},
		{"a failure", strings.Replace(good, "Result: PASS", "Result: FAIL", 1), "not PASS"},
		{"a pass with a but", strings.Replace(good, "Result: PASS", "Result: PASS except on iPad", 1), "not PASS"},
		{"an older commit", strings.Replace(good, "0123456789", "fedcba9876", 1), "nobody tried"},
		{"too little of the commit", strings.Replace(good, "0123456789", "0123", 1), "nobody tried"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := Check(c.body, head)
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Errorf("got %v, want %q", err, c.want)
			}
		})
	}
}

func TestPolicy(t *testing.T) {
	p, err := Parse([]byte("acceptance:\n  evidence: true\n  reviewLimit: 20\n"))
	if err != nil || p != (Policy{Evidence: true, ReviewLimit: 20}) {
		t.Errorf("read %+v, %v", p, err)
	}
	if p, err := Parse([]byte("worktree: [")); err != nil || p != (Policy{}) {
		t.Errorf("a file without the section: %+v, %v", p, err)
	}
	for _, bad := range []string{"acceptance: [", "acceptance:\n  reviewLimit: -1\n", "acceptance:\n  evidence: maybe\n"} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
	// A branch that takes the rule out of its kaji.yaml is still merged under it.
	if got := (Policy{}).Stricter(p); got != p {
		t.Errorf("lifted to %+v", got)
	}
	if got := p.Stricter(Policy{ReviewLimit: 5}); got != (Policy{Evidence: true, ReviewLimit: 5}) {
		t.Errorf("combined to %+v", got)
	}
}
