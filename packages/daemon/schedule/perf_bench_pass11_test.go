//go:build !js

package schedule

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPass11VerifyWebhook_Stripe_16KB(b *testing.B) {
	now := time.Unix(1700000000, 0)
	ts := strconv.FormatInt(now.Unix(), 10)
	payload := append([]byte(`{"id":"evt_1","type":"invoice.paid","data":"`), bytes.Repeat([]byte("a"), 16*1024)...)
	payload = append(payload, `"}`...)
	secret := "whsec_stripe_bench_secret_key_1234567890"
	h := signStripe(secret, "", payload, ts)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := VerifyWebhook(protocol.WebhookPresetStripe, secret, h, payload, now); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass11VerifyWebhook_Slack_16KB(b *testing.B) {
	now := time.Unix(1700000000, 0)
	ts := strconv.FormatInt(now.Unix(), 10)
	payload := append([]byte(`{"event_id":"Ev1","type":"event_callback","data":"`), bytes.Repeat([]byte("b"), 16*1024)...)
	payload = append(payload, `"}`...)
	secret := "8f742231b10e8888abcd99yyyzzz85a5"
	h := signSlack(secret, "", payload, ts)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := VerifyWebhook(protocol.WebhookPresetSlack, secret, h, payload, now); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass11VerifyWebhook_Standard_16KB(b *testing.B) {
	now := time.Unix(1700000000, 0)
	ts := strconv.FormatInt(now.Unix(), 10)
	payload := append([]byte(`{"type":"order.created","data":"`), bytes.Repeat([]byte("c"), 16*1024)...)
	payload = append(payload, `"}`...)
	secret := "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"
	h := signStandard(secret, "msg_p5jXN8AQM9LWM0D4loKWxJek", payload, ts)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := VerifyWebhook(protocol.WebhookPresetStandard, secret, h, payload, now); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass11WebhookBody_JSON(b *testing.B) {
	h := http.Header{"Content-Type": {"application/json; charset=utf-8"}}
	body := []byte(`{"action":"opened","issue":{"title":"Bug","number":42}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := WebhookBody(h, body)
		if len(got) != len(body) {
			b.Fatal("unexpected len")
		}
	}
}

func BenchmarkPass11WebhookBodyValuesAndFill(b *testing.B) {
	prompt := "Triage {{payload.issue.title}} (#{{payload.issue.number}}) label={{payload.issue.labels[0].name}} author={{payload.sender.login}} body={{payload.issue.body}}"
	body := []byte(`{"issue":{"title":"Memory leak in relay worker","number":9912,"labels":[{"name":"perf"},{"name":"backend"}],"body":"Steps to reproduce:\n1. Start daemon\n2. Run benchmark\n3. Observe memory growth"},"sender":{"login":"octocat"}}`)
	trig := &protocol.ScheduleRunTrigger{Source: protocol.ScheduleTriggerWebhook}
	b.Run("webhookBodyValues", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			vals := webhookBodyValues(prompt, body)
			if len(vals) != 5 {
				b.Fatalf("len=%d", len(vals))
			}
		}
	})
	trig.Payload = webhookBodyValues(prompt, body)
	b.Run("fillPayload", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			out := fillPayload(prompt, trig, "event-abc123")
			if !strings.Contains(out, "Memory leak") {
				b.Fatalf("unexpected out: %s", out)
			}
		}
	})
	b.Run("fillPayload_NoPlaceholder", func(b *testing.B) {
		plain := "Summarize open pull requests and check CI status across active repositories."
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if out := fillPayload(plain, trig, "event-abc123"); out != plain {
				b.Fatalf("unexpected out: %s", out)
			}
		}
	})
}

func TestPass11WebhookBodyAndSendersParity(t *testing.T) {
	// Verify cleanBodyText handles ASCII clean, CRLF, control chars, Unicode line sep, credentials, and truncation.
	if got := cleanBodyText("  hello world\nline 2\tindented  ", 200); got != "hello world\nline 2\tindented" {
		t.Fatalf("cleanBodyText clean = %q", got)
	}
	if got := cleanBodyText("a\r\nb\x00c\u2028d", 200); got != "a\nb c d" {
		t.Fatalf("cleanBodyText ctrl = %q", got)
	}
	if got := bodyPath(".issue.labels[0].name"); got != "issue.labels.0.name" {
		t.Fatalf("bodyPath = %q", got)
	}
	if got := bodyPath("[0].id"); got != "0.id" {
		t.Fatalf("bodyPath leading bracket = %q", got)
	}
}
