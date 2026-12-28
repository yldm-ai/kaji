//go:build !js

package speech

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func quietSpeechEnv(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, k := range []string{"OPENAI_API_KEY", "OPENAI_BASE_URL", "OPENAI_TTS_BASE_URL", "OPENAI_STT_BASE_URL", "TTS_MODEL", "TTS_VOICE", "KAJI_VOICE_TTS_PROVIDER", "KAJI_VOICE_STT_PROVIDER", "KAJI_DICTATION_STT_PROVIDER", "KAJI_DICTATION_TTS_PROVIDER"} {
		t.Setenv(k, "")
	}
}

// An entered key sets the service up for speech, and goes to no server it was not entered for.
func TestEnteredKey(t *testing.T) {
	quietSpeechEnv(t)
	t.Setenv("OPENAI_API_KEY", "for-an-agent")
	var cfg protocol.SpeechConfig
	svc := NewService(func() protocol.SpeechConfig { return cfg })
	svc.UseKey(&Key{Value: "entered", Servers: svc.Servers()})
	for _, site := range []string{protocol.SpeechSiteDictation, protocol.SpeechSiteVoiceMode, protocol.SpeechSiteDictationStandIn} {
		stt, tts := svc.resolveSTT(site), svc.resolveTTS(site)
		if stt.Provider != providerOpenAI || stt.APIKey != "entered" || tts.Provider != providerOpenAI || tts.APIKey != "entered" {
			t.Fatalf("%s: %+v, %+v", site, stt, tts)
		}
	}
	if !svc.Status().KeySet {
		t.Fatal("the status does not tell of the key")
	}

	cfg.TTSEndpoint, cfg.STTEndpoint = "https://voice.example/v1/audio/speech", "https://voice.example/v1/audio/transcriptions"
	if stt, tts := svc.resolveSTT(""), svc.resolveTTS(""); stt.APIKey == "entered" || tts.APIKey == "entered" || svc.Status().KeySet {
		t.Fatalf("the key follows to another server: %+v, %+v", stt, tts)
	}

	// The key of a chosen service is not one for the usual service, which still speaks here.
	cfg.TTSEndpoint = ""
	if got := svc.Servers(); !slices.Equal(got, []string{"https://voice.example"}) {
		t.Fatalf("servers = %v", got)
	}
	svc.UseKey(&Key{Value: "entered", Servers: svc.Servers()})
	if stt, tts := svc.resolveSTT(""), svc.resolveTTS(""); stt.APIKey != "entered" || tts.APIKey == "entered" || tts.Provider != "" {
		t.Fatalf("%+v, %+v", stt, tts)
	}

	// A variable named for one engine is a choice of its own.
	t.Setenv("MY_SPEECH_KEY", "named")
	cfg.Dictation = &protocol.SpeechFeatureConfig{STT: protocol.SpeechEngineConfig{APIKeyEnv: "MY_SPEECH_KEY"}}
	if got := svc.resolveSTT("").APIKey; got != "named" {
		t.Fatalf("key = %q", got)
	}
}

func TestVoices(t *testing.T) {
	quietSpeechEnv(t)
	var body string
	status := http.StatusOK
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/voices" || r.Header.Get("Authorization") != "Bearer entered" {
			t.Errorf("%s with %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer ts.Close()
	var cfg protocol.SpeechConfig
	svc := NewService(func() protocol.SpeechConfig { return cfg })
	list := func() []protocol.SpeechVoice {
		t.Helper()
		v, err := svc.Voices(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	has := func(id string) bool {
		return slices.ContainsFunc(list(), func(v protocol.SpeechVoice) bool { return v.ID == id })
	}
	if v := list(); len(v) != 0 {
		t.Fatalf("without a service there are voices: %v", v)
	}
	svc.UseKey(&Key{Value: "entered", Servers: svc.Servers()})
	cfg.VoiceMode = &protocol.SpeechFeatureConfig{TTS: protocol.SpeechEngineConfig{Model: "tts-1-hd"}}
	if !has("nova") || has("marin") {
		t.Fatalf("voices of tts-1-hd = %v", list())
	}
	cfg.VoiceMode.TTS.Model = "gpt-4o-mini-tts"
	if !has("nova") || !has("marin") {
		t.Fatalf("voices of gpt-4o-mini-tts = %v", list())
	}

	cfg = protocol.SpeechConfig{TTSEndpoint: ts.URL + "/v1/audio/speech"}
	svc.UseKey(&Key{Value: "entered", Servers: svc.Servers()})
	for in, want := range map[string][]protocol.SpeechVoice{
		`{"voices":["af_heart","af_heart","am_adam"]}`:          {{ID: "af_heart"}, {ID: "am_adam"}},
		`{"voices":[{"id":"v1","name":"Anna"},{"name":"Ben"}]}`: {{ID: "v1", Name: "Anna"}, {ID: "Ben", Name: "Ben"}},
		`[{"voice_id":"x","name":"X"},7]`:                       {{ID: "x", Name: "X"}},
		`{"data":[{"id":"a"}]}`:                                 {{ID: "a"}},
	} {
		if body = in; !slices.Equal(list(), want) {
			t.Errorf("%s: %v, want %v", in, list(), want)
		}
	}
	if status = http.StatusNotFound; len(list()) != 0 {
		t.Error("a service without a list has voices")
	}
	status = http.StatusUnauthorized
	if _, err := svc.Voices(t.Context()); err == nil {
		t.Error("a refused key is no error")
	}
}
