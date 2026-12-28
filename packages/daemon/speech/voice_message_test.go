//go:build !js

package speech

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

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

// Services tell the kind of a recording by the name of its file.
func TestRecordingIsNamedByItsKind(t *testing.T) {
	for _, name := range []string{"OPENAI_BASE_URL", "OPENAI_STT_BASE_URL", "KAJI_DICTATION_STT_PROVIDER", "KAJI_DICTATION_ENABLED"} {
		t.Setenv(name, "")
	}
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, head, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		got = head.Filename
		_, _ = io.WriteString(w, `{"text":"hello"}`)
	}))
	defer srv.Close()
	s := NewService(func() protocol.SpeechConfig { return protocol.SpeechConfig{STTEndpoint: srv.URL} })
	mp4 := "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom"
	for _, c := range []struct{ mimeType, data, want string }{
		{"audio/mp4", "x", "audio.m4a"},
		{"audio/mpeg", "x", "audio.mp3"},
		{"video/mp4", "x", "audio.mp4"},
		{"audio/webm;codecs=opus", "x", "audio.webm"},
		{"audio/wav", "RIFF\x00\x00\x00\x00WAVE", "audio.wav"},
		{"", "ID3\x04", "audio.mp3"},
		{"application/octet-stream", mp4, "audio.mp4"},
	} {
		if _, err := s.TranscribeMessage(t.Context(), []byte(c.data), c.mimeType); err != nil || got != c.want {
			t.Errorf("%q is sent as %s, want %s, %v", c.mimeType, got, c.want, err)
		}
	}
}

// A voice message may last minutes, and so may its transcription. A dictated segment has seconds.
func TestVoiceMessageGetsMoreTimeThanASegment(t *testing.T) {
	for _, name := range []string{"OPENAI_BASE_URL", "OPENAI_STT_BASE_URL", "KAJI_DICTATION_STT_PROVIDER", "KAJI_DICTATION_ENABLED"} {
		t.Setenv(name, "")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		time.Sleep(600 * time.Millisecond)
		_, _ = io.WriteString(w, `{"text":"hello"}`)
	}))
	defer srv.Close()
	s := NewService(func() protocol.SpeechConfig { return protocol.SpeechConfig{STTEndpoint: srv.URL} })
	s.httpCli.Timeout = 100 * time.Millisecond
	if _, err := s.transcribeSegment(t.Context(), []byte("RIFF"), protocol.SpeechSiteDictation, ""); err == nil {
		t.Error("a segment waited longer than its limit")
	}
	if text, err := s.TranscribeMessage(t.Context(), []byte("ID3"), "audio/mpeg"); err != nil || text != "hello" {
		t.Errorf("text = %q, %v", text, err)
	}
}
