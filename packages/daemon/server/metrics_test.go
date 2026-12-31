//go:build !js

package server

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func scrape(t *testing.T, d *Daemon) string {
	t.Helper()
	code, body := pageGet(t, "http://"+d.Addr()+metricsPath, "")
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	return body
}

// hasSamples reports the lines of want that body does not have.
func hasSamples(body string, want ...string) (missing []string) {
	lines := "\n" + body
	for _, w := range want {
		if !strings.Contains(lines, "\n"+w+"\n") {
			missing = append(missing, w)
		}
	}
	return missing
}

func TestMetricsTellWhatTheDaemonDoes(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	if missing := hasSamples(scrape(t, d),
		`kaji_connected_clients{transport="local"} 0`,
		`kaji_linked_hosts{state="online"} 0`,
		`kaji_queue_length{queue="prompts"} 0`,
		`kaji_schedule_runs_total{outcome="failed"} 0`,
		`kaji_terminals 0`,
	); len(missing) != 0 {
		t.Errorf("an idle daemon does not say %q", missing)
	}

	dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	runTurn(t, d, "hello")
	busy := runTurn(t, d, "hang forever")
	waitFor(t, 20*time.Second, "the second session to be at work", func() bool { return d.runningSessionCount() == 1 })
	if _, err := d.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: busy, Text: "and then this", Queue: true}); err != nil {
		t.Fatal(err)
	}
	var missing []string
	waitFor(t, 20*time.Second, "the numbers", func() bool {
		missing = hasSamples(scrape(t, d),
			`kaji_connected_clients{transport="local"} 1`,
			`kaji_queue_length{queue="prompts"} 1`,
			`kaji_sessions{provider="demo",state="done"} 1`,
			`kaji_sessions{provider="demo",state="running"} 1`,
			`kaji_sessions{provider="demo",state="failed"} 0`,
			`kaji_turns_total{outcome="completed",provider="demo"} 1`,
			`kaji_turn_duration_seconds_count{provider="demo"} 1`,
		)
		return len(missing) == 0
	})
	body := scrape(t, d)
	for _, want := range []string{`kaji_build_info{`, `go_goroutines `, `kaji_tokens_total{kind="output",provider="demo"} `} {
		if !strings.Contains(body, "\n"+want) {
			t.Errorf("no %s", want)
		}
	}
	if err := d.sessions.Stop(busy); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "the stopped turn to count", func() bool {
		return len(hasSamples(scrape(t, d), `kaji_turns_total{outcome="canceled",provider="demo"} 1`)) == 0
	})
}

// A label must not carry a word that a user chose, as whoever watches the numbers may not read the projects.
func TestMetricsNameNothingOfTheUser(t *testing.T) {
	home, project := t.TempDir(), filepath.Join(t.TempDir(), "hushproject")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("providers:\n  hushagent:\n    extends: acp\n    label: Hush\n    command: [/usr/bin/false]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := startMockDaemon(t, home, "127.0.0.1:0")
	if _, err := d.hub.AddHost(protocol.ConnectedHost{ID: "h1", Name: "hushhost", URL: "ws://127.0.0.1:1/ws"}); err != nil {
		t.Fatal(err)
	}
	for _, provider := range []string{"demo", "hushagent"} {
		if _, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: project, Config: protocol.SessionConfig{Provider: provider, Title: "hushtitle"}, Prompt: "hushprompt"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.schedules.Create(protocol.Schedule{Name: "hushschedule", Prompt: "hushprompt", Provider: "demo", Cwd: project, Cron: "0 0 1 1 *"}); err != nil {
		t.Fatal(err)
	}
	var body string
	waitFor(t, 20*time.Second, "both turns to end", func() bool {
		body = scrape(t, d)
		return len(hasSamples(body, `kaji_turn_duration_seconds_count{provider="demo"} 1`, `kaji_turns_total{outcome="failed",provider="custom"} 1`)) == 0
	})
	if found := regexp.MustCompile(`(?i).*(hush|127\.0\.0\.1).*`).FindString(body); found != "" {
		t.Errorf("told %q", found)
	}
	if strings.Contains(body, d.ServerID()) || strings.Contains(body, home) {
		t.Error("told the ID or the folder of the daemon")
	}
}

func TestMetricsCountWebhooks(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	for _, path := range []string{protocol.WebhookPathPrefix + "wh-unknown", botWebhookPathPrefix + "bot/connector"} {
		resp, err := http.Post("http://"+d.Addr()+path, "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if missing := hasSamples(scrape(t, d),
		`kaji_webhooks_received_total{code="404",target="automation"} 1`,
		`kaji_webhooks_received_total{code="404",target="bot"} 1`,
	); len(missing) != 0 {
		t.Errorf("not counted: %q", missing)
	}
}
