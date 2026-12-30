//go:build !js

package session

import (
	"strings"
	"testing"
)

func buildLongReply(tail string) string {
	var sb strings.Builder
	sb.Grow(8192)
	for range 6 {
		sb.WriteString("Investigated the package and ran verification:\n")
		sb.WriteString("```go\nfunc example(x int) int {\n\tif x > 0 { return x * 2 }\n\treturn 0\n}\n```\n")
		sb.WriteString("```bash\ngo test -race ./packages/daemon/...\nPASS\n```\n")
	}
	sb.WriteString(tail)
	return sb.String()
}

func BenchmarkParseGoalVerdictFenced(b *testing.B) {
	reply := buildLongReply("All checks pass.\n```json\n{\"goal_status\":\"complete\",\"reason\":\"all tests and benchmarks pass\"}\n```\n")
	b.SetBytes(int64(len(reply)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		v, ok := parseGoalVerdict(reply)
		if !ok || v.status != "complete" {
			b.Fatalf("unexpected verdict: %+v, %v", v, ok)
		}
	}
}

func BenchmarkParseGoalVerdictNoVerdict(b *testing.B) {
	reply := buildLongReply("Still investigating the failure in the test suite.\n")
	b.SetBytes(int64(len(reply)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, ok := parseGoalVerdict(reply); ok {
			b.Fatal("expected no verdict")
		}
	}
}

func BenchmarkParseGoalVerdictBareObject(b *testing.B) {
	reply := buildLongReply("Verdict: {\"goal_status\":\"continue\",\"reason\":\"need one more pass {check}\"}\n")
	b.SetBytes(int64(len(reply)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		v, ok := parseGoalVerdict(reply)
		if !ok || v.status != "continue" {
			b.Fatalf("unexpected verdict: %+v, %v", v, ok)
		}
	}
}

func TestParseGoalVerdictParity(t *testing.T) {
	cases := []struct {
		name   string
		text   string
		ok     bool
		status string
		reason string
	}{
		{
			name:   "mixed case key in fenced block",
			text:   "```json\n{\"GOAL_STATUS\":\"complete\",\"REASON\":\"case fold\"}\n```",
			ok:     true,
			status: "complete",
			reason: "case fold",
		},
		{
			name: "non-string reason rejected",
			text: "```json\n{\"goal_status\":\"complete\",\"reason\":123}\n```",
			ok:   false,
		},
		{
			name:   "null reason accepted as empty",
			text:   "```json\n{\"goal_status\":\"blocked\",\"reason\":null}\n```",
			ok:     true,
			status: "blocked",
			reason: "",
		},
		{
			name:   "multiple code fences before final verdict",
			text:   buildLongReply("```json\n{\"goal_status\":\"continue\",\"reason\":\"step 2\"}\n```"),
			ok:     true,
			status: "continue",
			reason: "step 2",
		},
		{
			name:   "bare object with inner fence and braces",
			text:   "```json\n{\"goal_status\":\"complete\",\"reason\":\"done ``` {ok}\"}\n```",
			ok:     true,
			status: "complete",
			reason: "done ``` {ok}",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, ok := parseGoalVerdict(tc.text)
			if ok != tc.ok || v.status != tc.status || v.reason != tc.reason {
				t.Fatalf("parseGoalVerdict = (%+v, %v), want (%q, %q, %v)", v, ok, tc.status, tc.reason, tc.ok)
			}
		})
	}
}
