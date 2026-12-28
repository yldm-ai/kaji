package settings

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// SpeechKeyAndVoices enters the address and key of a speech service, chooses one of the voices it tells, and removes the key.
func SpeechKeyAndVoices(t *testing.T) {
	for _, k := range []string{"OPENAI_API_KEY", "OPENAI_BASE_URL", "OPENAI_TTS_BASE_URL", "TTS_VOICE", "KAJI_VOICE_TTS_PROVIDER"} {
		t.Setenv(k, "")
	}
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-speech" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"voices":[{"id":"v-anna","name":"Anna"},{"id":"v-ben","name":"Ben"}]}`))
	}))
	defer service.Close()
	app, _ := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	fixture.OpenSettingsSection(app, state.SettingsVoice)
	app.WaitFor("id:settings-voice-name", 5*time.Second)
	app.ScrollIntoView("id:settings-voice-save")
	app.Type("id:settings-voice-tts-endpoint", service.URL+"/v1/audio/speech")
	app.Type("id:settings-voice-key", "sk-speech")
	app.Press("id:settings-voice-save")

	app.WaitFor("id:settings-voice-choice", 8*time.Second)
	app.WaitFor("id:settings-voice-key-remove", 3*time.Second)
	if typed := app.Find("id:settings-voice-key").Text; typed != "" {
		t.Fatalf("the field still holds %q", typed)
	}
	fixture.ExpireToasts(app)
	app.ScrollIntoView("id:settings-voice-choice")
	app.Press("id:settings-voice-choice")
	app.WaitFor("id:speech-voice-v-ben", 3*time.Second)
	app.Settle()
	app.Screenshot("settings-speech-key/voices")
	app.Press("id:speech-voice-v-ben")
	app.WaitFor("id:settings-voice-choice >> text:Ben", 3*time.Second)
	app.Press("id:settings-voice-save")
	app.WaitUntil(8*time.Second, func() bool { return !app.Enabled("id:settings-voice-save") })

	app.Press("id:settings-voice-key-remove")
	app.WaitForGone("id:settings-voice-key-remove", 8*time.Second)
	app.WaitFor("id:settings-voice-name", 8*time.Second)
}
