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

// A key alone may be there for an agent, so it does not send replies that are read aloud to a voice service.
func TestReadAloudNeedsAServiceSetUpForSpeech(t *testing.T) {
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
			if got := svc.Status().ReadAloud.TTSProvider; got != c.want {
				t.Errorf("the status names %q, want %q", got, c.want)
			}
			if got := svc.resolveTTS(protocol.SpeechSiteReadAloud).Provider; got != c.want {
				t.Errorf("a reply is read by %q, want %q", got, c.want)
			}
		})
	}
	// Voice mode still takes the key.
	t.Setenv("OPENAI_API_KEY", "for-an-agent")
	t.Setenv("KAJI_VOICE_TTS_PROVIDER", "")
	svc := NewService(func() protocol.SpeechConfig { return protocol.SpeechConfig{} })
	if got := svc.Status().VoiceMode.TTSProvider; got != providerOpenAI {
		t.Errorf("voice mode speaks by %q", got)
	}
}
