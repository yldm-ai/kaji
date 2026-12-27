//go:build !js

package speech

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The client disconnects as soon as it has the reply, while the program still speaks.
func TestLocalSpeechOutlivesTheRequest(t *testing.T) {
	name := "espeak"
	switch runtime.GOOS {
	case "windows":
		t.Skip("the stand-in is a shell script")
	case "darwin":
		name = "say"
	}
	dir := t.TempDir()
	spoken := filepath.Join(dir, "spoken")
	// Like the real programs, the stand-in takes a text that begins with a dash for an option unless "--" comes first.
	script := "#!/bin/sh\n/bin/sleep 0.3\ncase \"$1\" in --) ;; -*) exit 1;; esac\n[ \"$1\" = -- ] && shift\necho \"$1\" > '" + spoken + "'\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// Only the silent stand-in can be found.
	t.Setenv("PATH", dir)
	for _, env := range []string{"OPENAI_API_KEY", "KAJI_VOICE_TTS_PROVIDER"} {
		t.Setenv(env, "")
	}
	svc := NewService(func() protocol.SpeechConfig { return protocol.SpeechConfig{Enabled: true} })
	ctx, cancel := context.WithCancel(t.Context())
	res, err := svc.Synthesize(ctx, protocol.SpeechSynthesizeRequest{Text: "- hello"})
	cancel()
	if err != nil || !res.SpokenLocal {
		t.Fatalf("synthesize = %+v, %v", res, err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if b, _ := os.ReadFile(spoken); string(b) == "- hello\n" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the speech program was stopped with the request or did not get the text")
		}
	}
}

// A key alone may be there for an agent, so it does not send what is said to a voice service.
func TestSpeakingNeedsAServiceSetUpForSpeech(t *testing.T) {
	// No program of this computer can speak.
	t.Setenv("PATH", t.TempDir())
	voice := func(tts protocol.SpeechEngineConfig) protocol.SpeechConfig {
		return protocol.SpeechConfig{VoiceMode: &protocol.SpeechFeatureConfig{TTS: tts}}
	}
	for name, c := range map[string]struct {
		env  map[string]string
		cfg  protocol.SpeechConfig
		want string
	}{
		"a key":                         {},
		"a key and an address":          {env: map[string]string{"OPENAI_BASE_URL": "http://127.0.0.1:1"}},
		"the provider in the settings":  {cfg: voice(protocol.SpeechEngineConfig{Provider: "openai"}), want: providerOpenAI},
		"the address of voice mode":     {cfg: voice(protocol.SpeechEngineConfig{BaseURL: "http://127.0.0.1:1"}), want: providerOpenAI},
		"the address in the settings":   {cfg: protocol.SpeechConfig{TTSEndpoint: "http://127.0.0.1:1/speech"}, want: providerOpenAI},
		"the provider by a variable":    {env: map[string]string{"KAJI_VOICE_TTS_PROVIDER": "openai"}, want: providerOpenAI},
		"the address by a variable":     {env: map[string]string{"OPENAI_TTS_BASE_URL": "http://127.0.0.1:1"}, want: providerOpenAI},
		"another provider and a server": {env: map[string]string{"KAJI_VOICE_TTS_PROVIDER": "system", "OPENAI_TTS_BASE_URL": "http://127.0.0.1:1"}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, k := range []string{"OPENAI_BASE_URL", "OPENAI_TTS_BASE_URL", "KAJI_VOICE_TTS_PROVIDER"} {
				t.Setenv(k, c.env[k])
			}
			t.Setenv("OPENAI_API_KEY", "for-an-agent")
			svc := NewService(func() protocol.SpeechConfig { return c.cfg })
			st := svc.Status()
			for site, got := range map[string]string{"any": st.TTSProvider, "read aloud": st.ReadAloud.TTSProvider, "voice mode": st.VoiceMode.TTSProvider} {
				if got != c.want {
					t.Errorf("%s speaks by %q, want %q", site, got, c.want)
				}
			}
			if _, err := svc.Synthesize(t.Context(), protocol.SpeechSynthesizeRequest{Text: "hello"}); c.want == "" && err == nil {
				t.Error("something spoke")
			}
		})
	}
}

// The host listens for a device whose own recognition cannot start. Nobody chose that, so the voice must not reach a service that was not set up for speech.
func TestListeningInsteadOfTheDevice(t *testing.T) {
	dir := t.TempDir()
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(filepath.Join(dir, "whisper-cli"), []byte("#!/bin/sh\necho heard here\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	engine := func(e protocol.SpeechEngineConfig) protocol.SpeechConfig {
		return protocol.SpeechConfig{Dictation: &protocol.SpeechFeatureConfig{STT: e}, VoiceMode: &protocol.SpeechFeatureConfig{STT: e}}
	}
	for name, c := range map[string]struct {
		whisper bool
		env     map[string]string
		cfg     protocol.SpeechConfig
		want    string
		chosen  string // what listens where the user chose the host
	}{
		"a key":                       {chosen: providerOpenAI},
		"a key and an address":        {env: map[string]string{"OPENAI_BASE_URL": "http://127.0.0.1:1"}, chosen: providerOpenAI},
		"a key and whisper-cli":       {whisper: true, want: providerWhisperCLI, chosen: providerOpenAI},
		"the provider":                {cfg: engine(protocol.SpeechEngineConfig{Provider: "openai"}), want: providerOpenAI, chosen: providerOpenAI},
		"the address of the site":     {cfg: engine(protocol.SpeechEngineConfig{BaseURL: "http://127.0.0.1:1"}), want: providerOpenAI, chosen: providerOpenAI},
		"the address in the settings": {cfg: protocol.SpeechConfig{STTEndpoint: "http://127.0.0.1:1/listen"}, want: providerOpenAI, chosen: providerOpenAI},
		"the address by a variable":   {env: map[string]string{"OPENAI_STT_BASE_URL": "http://127.0.0.1:1"}, want: providerOpenAI, chosen: providerOpenAI},
		"only the device":             {cfg: engine(protocol.SpeechEngineConfig{Provider: "native"}), chosen: providerNative},
	} {
		t.Run(name, func(t *testing.T) {
			path := t.TempDir()
			if c.whisper {
				if runtime.GOOS == "windows" {
					t.Skip("the stand-in is a shell script")
				}
				path = dir
			}
			t.Setenv("PATH", path)
			t.Setenv("OPENAI_API_KEY", "for-an-agent")
			for _, k := range []string{"OPENAI_BASE_URL", "OPENAI_STT_BASE_URL", "KAJI_DICTATION_STT_PROVIDER", "KAJI_VOICE_STT_PROVIDER", "KAJI_DICTATION_ENABLED", "KAJI_VOICE_MODE_ENABLED"} {
				t.Setenv(k, c.env[k])
			}
			svc := NewService(func() protocol.SpeechConfig { return c.cfg })
			st := svc.Status()
			for site, ss := range map[string]*protocol.SpeechSiteStatus{protocol.SpeechSiteDictationStandIn: st.Dictation, protocol.SpeechSiteVoiceModeStandIn: st.VoiceMode} {
				if ss.StandIn != c.want || ss.STTProvider != c.chosen {
					t.Errorf("%s: %q listens instead of the device, want %q, and %q where the host was chosen, want %q", site, ss.StandIn, c.want, ss.STTProvider, c.chosen)
				}
				if c.want == "" {
					if _, err := svc.StartDictation("me", protocol.DictationStartRequest{DictationID: "d", Site: site}, nil); err == nil {
						t.Errorf("%s: a stream began", site)
					}
				}
				if c.want == providerOpenAI {
					continue
				}
				res, err := svc.Transcribe(t.Context(), protocol.SpeechTranscribeRequest{AudioBase64: "AAAA", Site: site})
				if (err == nil) != (c.want != "") || res.Provider != c.want {
					t.Errorf("%s: transcribed by %q, %v", site, res.Provider, err)
				}
			}
		})
	}
}
