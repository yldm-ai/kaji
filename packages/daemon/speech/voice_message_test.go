//go:build !js

package speech

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTranscribeMessage(t *testing.T) {
	for _, name := range []string{"OPENAI_BASE_URL", "OPENAI_STT_BASE_URL", "KAJI_DICTATION_STT_PROVIDER", "KAJI_DICTATION_ENABLED"} {
		t.Setenv(name, "")
	}
	// A key for other work must not send what people say to that service.
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("PATH", t.TempDir())
	voice, err := os.ReadFile("testdata/voice.ogg")
	if err != nil {
		t.Fatal(err)
	}
	cfg := protocol.SpeechConfig{}
	s := NewService(func() protocol.SpeechConfig { return cfg })
	if text, err := s.TranscribeMessage(t.Context(), voice, "audio/ogg"); err == nil {
		t.Fatalf("transcribed without an engine: %q", text)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, _, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		data, _ := io.ReadAll(f)
		if samples, rate, err := DecodeWAVPCM16(data); err != nil || rate != messageRate || len(samples) == 0 {
			t.Errorf("audio = %d samples at %d, %v", len(samples), rate, err)
		}
		_, _ = io.WriteString(w, `{"text":" hello "}`)
	}))
	defer srv.Close()
	cfg.STTEndpoint = srv.URL
	if text, err := s.TranscribeMessage(t.Context(), voice, "audio/ogg"); err != nil || text != "hello" {
		t.Fatalf("text = %q, %v", text, err)
	}
	if _, err := s.TranscribeMessage(t.Context(), []byte("OggS"+strings.Repeat("x", 40)), "audio/ogg"); err == nil {
		t.Error("damaged audio was sent")
	}
}
