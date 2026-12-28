//go:build !js

package server

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
)

// The key of the speech service reaches that service and nothing else: no client, no file in the clear, and it is there again after a restart.
func TestSpeechKeyStaysOnTheHost(t *testing.T) {
	for _, k := range []string{"OPENAI_API_KEY", "OPENAI_BASE_URL", "OPENAI_TTS_BASE_URL", "KAJI_VOICE_TTS_PROVIDER"} {
		t.Setenv(k, "")
	}
	const key = "sk-entered-for-speech"
	var got string
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"voices":["anna"]}`))
	}))
	defer service.Close()
	home := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	connect := func(d *Daemon) *client.Client {
		t.Helper()
		cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
		if err := cl.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cl.Close() })
		return cl
	}
	speaks := func(cl *client.Client, want string) {
		t.Helper()
		got = "nothing"
		voices, err := cl.SpeechVoices(ctx)
		if err != nil || len(voices) != 1 || voices[0].ID != "anna" || got != want {
			t.Fatalf("voices = %v, %v; the service got %q, want %q", voices, err, got, want)
		}
	}

	d := startTestDaemon(t, home)
	cl := connect(d)
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Speech.TTSEndpoint = service.URL + "/audio/speech"
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	speaks(cl, "")
	if _, err := cl.SetSpeechKey(ctx, "two words"); err == nil {
		t.Fatal("a key with a space was taken")
	}
	st, err := cl.SetSpeechKey(ctx, " "+key+"\n")
	if err != nil || !st.KeySet {
		t.Fatalf("status = %+v, %v", st, err)
	}
	speaks(cl, "Bearer "+key)
	if shown := d.secretRedactor("").Redact("it says " + key); strings.Contains(shown, key) {
		t.Fatalf("an output shows the key: %q", shown)
	}
	d.Close()
	err = filepath.WalkDir(home, func(path string, e fs.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		if strings.Contains(string(raw), key) {
			t.Errorf("%s holds the key", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	cl = connect(startTestDaemon(t, home))
	speaks(cl, "Bearer "+key)
	if st, err := cl.SetSpeechKey(ctx, ""); err != nil || st.KeySet {
		t.Fatalf("status = %+v, %v", st, err)
	}
	speaks(cl, "")
	if st, err := cl.SpeechStatus(ctx); err != nil || st.VoiceMode == nil || st.VoiceMode.TTSProvider != "openai" || !cl.ServerInfo().Features.SpeechKey {
		t.Fatalf("status = %+v, %v", st, err)
	}
}
