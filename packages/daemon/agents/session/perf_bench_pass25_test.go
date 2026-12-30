//go:build !js

package session

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPass25MessageFingerprint(b *testing.B) {
	req := protocol.SendSessionMessageRequest{
		SessionID:       "se-1",
		ClientMessageID: "msg-1",
		Text:            "Please review the diff in packages/daemon/server and check all edge cases <script>&\"ok\"",
		Attachments: []protocol.SessionAttachment{
			{Type: "image", Name: "screenshot.png", MimeType: "image/png", Path: "/tmp/screenshot.png", Data: "iVBORw0KGgoAAAANSUhEUg=="},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		fp := messageFingerprint(req)
		if len(fp) != 64 {
			b.Fatalf("fp len = %d", len(fp))
		}
	}
}

func TestPass25MessageFingerprintParity(t *testing.T) {
	cases := []protocol.SendSessionMessageRequest{
		{Text: "hello"},
		{Text: `special <tag> & "quotes" \n 日本語 🚀`},
		{
			Text: "with attachments",
			Attachments: []protocol.SessionAttachment{
				{Type: "file", Name: "a.go", Path: "/ws/a.go", Data: "package main"},
			},
		},
	}
	for _, req := range cases {
		raw, err := json.Marshal(struct {
			Text        string                       `json:"text"`
			Attachments []protocol.SessionAttachment `json:"attachments,omitempty"`
		}{req.Text, req.Attachments})
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		want := hex.EncodeToString(sum[:])
		if got := messageFingerprint(req); got != want {
			t.Fatalf("messageFingerprint(%q) = %s, want %s", req.Text, got, want)
		}
	}
}
