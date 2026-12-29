//go:build !js

package usage

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeNotesItsOwnUsage(t *testing.T) {
	work := t.TempDir()
	later := time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339)
	noted := time.Now().Add(-time.Minute).UTC().Truncate(time.Millisecond)
	note := func(login, reset string) {
		write(t, filepath.Join(work, ".claude.json"), fmt.Sprintf(`{%s"cachedUsageUtilization":{"fetchedAtMs":%d,"utilization":{"five_hour":{"utilization":7,"resets_at":%q},"seven_day":null,"seven_day_sonnet":{"utilization":12,"resets_at":%q},"spent":[1]}}}`, login, noted.UnixMilli(), reset, reset), 0o600)
	}
	const login = `"oauthAccount":{"accountUuid":"a"},`

	// The sign-in of this account is out of Kaji's reach.
	svc := NewService(nil)
	svc.keychainBlocked[claudeKeychainService(work)] = true
	for _, c := range []struct{ name, login, reset, status string }{
		{"a note", login, later, "ok"},
		{"a note from before the reset", login, time.Now().Add(-time.Minute).UTC().Format(time.RFC3339), "unavailable"},
		{"a note of an account that signed out", "", later, "unavailable"},
	} {
		note(c.login, c.reset)
		got := svc.probeClaude(context.Background(), Account{Provider: "claude-work", Label: "Work", Dir: work}, localAgg{}, false)
		if got.Status != c.status || (c.status == "ok") != (got.UsedPercent == 7 && got.FetchedAt.Equal(noted) && got.Error == "" && len(got.Metrics) == 2 && got.Metrics[1].Model == "sonnet") {
			t.Errorf("%s: %+v", c.name, got)
		}
	}

	noted = noted.Add(-time.Hour)
	note(login, later)
	if got := svc.probeClaude(context.Background(), Account{Provider: "claude-work", Label: "Work", Dir: work}, localAgg{}, false); got.Status != "error" || got.ErrorCode != protocol.UsageErrorUnreachable || got.UsedPercent != 7 || !got.FetchedAt.Equal(noted) {
		t.Errorf("an old note is shown as a new one: %+v", got)
	}
	noted = noted.Add(time.Hour)

	// The provider refused to say. The newer one of the note and Kaji's own last reading counts.
	note(login, later)
	failed := baseSnap("claude-work", "Work", localAgg{})
	failed.account = "account"
	failed.fail(localAgg{}, protocol.UsageErrorRateLimited, "limited")
	for _, c := range []struct {
		age  time.Duration
		want float64
	}{{time.Hour, 7}, {time.Second, 33}} {
		prev := protocol.UsageSnapshot{Status: "ok", UsedPercent: 33, FetchedAt: time.Now().Add(-c.age), Metrics: []protocol.UsageMetric{{ID: "five_hour", UsedPercent: 33, ResetAt: later}}}
		got := failed.noteOfClaude(work, time.Now()).keepWindows(prev, "account", time.Now())
		if got.UsedPercent != c.want || got.ErrorCode != protocol.UsageErrorRateLimited {
			t.Errorf("own reading %v old: %+v", c.age, got)
		}
	}
}

func TestCodexIsAskedWhereItsSignInIsOutOfReach(t *testing.T) {
	a := newCodexAccount(t, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "expired", http.StatusUnauthorized) })
	t.Setenv("OPENAI_API_KEY", "")
	asked, used := 0, 41.0
	var fail error
	a.SetCodexUsage(func(_ context.Context, provider string) (Observation, error) {
		if asked++; provider != "codex" {
			t.Errorf("asked for %q", provider)
		}
		return Observation{Plan: "pro", Windows: []protocol.UsageMetric{{ID: "five_hour", UsedPercent: used, ResetAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}}, Balances: []protocol.UsageMetric{{ID: "credits", Used: 3, Unit: "credits"}}}, fail
	})
	expect := func(when string, times int, percent float64) {
		t.Helper()
		if s := a.read(false); s.Status != "ok" || s.UsedPercent != percent || s.Plan != "pro" || len(s.Metrics) != 2 || asked != times {
			t.Errorf("%s: asked %d times, %+v", when, asked, s)
		}
		a.cachedAt = time.Time{}
	}
	expect("an expired sign-in", 1, 41)
	if err := os.Remove(filepath.Join(a.home, "auth.json")); err != nil {
		t.Fatal(err)
	}
	used = 50
	expect("a reading soon after", 1, 41)
	a.askedAt["codex"] = time.Now().Add(-agentEvery)
	expect("a sign-in that is no file", 2, 50)
	if used = 60; a.read(true).UsedPercent != 60 {
		t.Error("a refresh by the user did not ask Codex")
	}
	fail = errors.New("not signed in")
	if s := a.read(true); s.Status == "ok" || s.ErrorCode != protocol.UsageErrorNoCredentials {
		t.Errorf("Codex is signed out: %+v", s)
	}
}

func TestAntigravityIsReadAfterItWasUsed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for agy is a shell script")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	calls, answer, bin := filepath.Join(home, "calls"), filepath.Join(home, "answer"), filepath.Join(home, "agy")
	write(t, bin, "#!/bin/sh\necho \"$AGY_CLI_DISABLE_AUTO_UPDATE $*\" >> '"+calls+"'\ncat '"+answer+"'\n", 0o755)
	write(t, answer, fmt.Sprintf(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini models","buckets":[{"name":"5h","window":"5h","remaining_fraction":0.75,"reset_time":%q}]}]}}}`, time.Now().Add(time.Hour).UTC().Format(time.RFC3339)), 0o600)
	svc := NewService(nil)
	svc.SetBinaryLookup(func(string) string { return bin })
	svc.SetPluginFilter(func(id string) bool { return id == "antigravity-provider" })
	expect := func(when string, times int, status string) {
		t.Helper()
		s := svc.Snapshot(context.Background(), false)[0]
		b, _ := os.ReadFile(calls)
		if got := strings.Count(string(b), "true -p /usage --output-format json\n"); got != times || s.Status != status {
			t.Errorf("%s: started %d times, want %d: %+v", when, got, times, s)
		}
		svc.cachedAt = time.Time{}
	}
	talk := filepath.Join(home, ".gemini", "antigravity-cli", "conversations", "one.db")
	used := func(at time.Time) {
		t.Helper()
		write(t, talk, "x", 0o600)
		if err := os.Chtimes(talk, at, at); err != nil {
			t.Fatal(err)
		}
	}
	expect("never used", 0, "unavailable")
	used(time.Now().Add(-3 * agentInUse))
	expect("used days ago", 0, "unavailable")
	used(time.Now().Add(-time.Hour))
	expect("used today", 1, "ok")
	used(time.Now().Add(time.Second))
	expect("used again at once", 1, "ok")
	svc.askedAt["antigravity"] = time.Now().Add(-agentEvery)
	expect("used again later", 2, "ok")
	svc.askedAt["antigravity"] = time.Now().Add(-agentEvery)
	write(t, answer, `{"status":"ERROR","error":"no"}`, 0o600)
	expect("a reading by itself that fails keeps the last one", 3, "ok")
}

// Claude can change one of its windows without the others becoming unreadable, both in its answer and in the note it keeps of it.
func TestAClaudeWindowThatCannotBeReadLeavesTheOthers(t *testing.T) {
	later := time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339)
	for name, odd := range map[string]string{
		"a list": `[1]`, "text": `"none"`, "used as text": `{"utilization":"12%","resets_at":"` + later + `"}`, "reset as a number": `{"utilization":12,"resets_at":1800000000}`,
	} {
		t.Run(name, func(t *testing.T) {
			windows := fmt.Sprintf(`{"five_hour":{"utilization":7,"resets_at":%q},"seven_day":%s,"seven_day_sonnet":{"utilization":12,"resets_at":%q}}`, later, odd, later)
			check := func(from string, got []protocol.UsageMetric) {
				t.Helper()
				if len(got) != 2 || got[0].ID != "five_hour" || got[0].UsedPercent != 7 || got[1].Model != "sonnet" || got[1].UsedPercent != 12 {
					t.Errorf("%s: %+v", from, got)
				}
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(windows)) }))
			defer srv.Close()
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			var snap reading
			var answer claudeUsagePayload
			if !NewService(nil).request(req, &snap, localAgg{}, &answer) {
				t.Errorf("the answer was not read: %+v", snap)
			}
			check("the answer", claudeMetrics(answer))

			note := filepath.Join(t.TempDir(), ".claude.json")
			write(t, note, fmt.Sprintf(`{"oauthAccount":{"accountUuid":"a"},"cachedUsageUtilization":{"fetchedAtMs":%d,"utilization":%s}}`, time.Now().UnixMilli(), windows), 0o600)
			_, metrics, _ := readClaudeNoteCached(note)
			check("the note", metrics)
		})
	}
}
