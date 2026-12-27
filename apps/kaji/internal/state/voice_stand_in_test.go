package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStandInSite(t *testing.T) {
	_, s, _ := startSurfaceApp(t)
	site := func(dictation protocol.SpeechSiteStatus) protocol.SpeechStatus {
		// Voice mode has no engine, so that it cannot be taken for dictation.
		return protocol.SpeechStatus{STTProvider: dictation.STTProvider, Dictation: &dictation, VoiceMode: &protocol.SpeechSiteStatus{STTProvider: "native"}}
	}
	for name, c := range map[string]struct {
		st   protocol.SpeechStatus
		want string
	}{
		"nothing known":                  {},
		"a key alone":                    {site(protocol.SpeechSiteStatus{STTProvider: "openai", Streaming: true}), ""},
		"a service set up for speech":    {site(protocol.SpeechSiteStatus{STTProvider: "openai", Streaming: true, StandIn: "openai"}), protocol.SpeechSiteDictationStandIn},
		"a key and whisper-cli":          {site(protocol.SpeechSiteStatus{STTProvider: "openai", Streaming: true, StandIn: "whisper-cli"}), protocol.SpeechSiteDictationStandIn},
		"an older host with whisper-cli": {site(protocol.SpeechSiteStatus{STTProvider: "whisper-cli", Streaming: true}), protocol.SpeechSiteDictation},
		"whisper-cli is not installed":   {site(protocol.SpeechSiteStatus{STTProvider: "whisper-cli"}), ""},
		"a host without sites":           {protocol.SpeechStatus{STTProvider: "whisper-cli"}, protocol.SpeechSiteDictation},
		"a key on a host without sites":  {protocol.SpeechStatus{STTProvider: "openai"}, ""},
	} {
		s.SpeechStatus.Set(c.st)
		if got := s.standInSite(); got != c.want {
			t.Errorf("%s: dictation asks %q, want %q", name, got, c.want)
		}
	}
	s.VoiceModeEnabled.Set(true)
	s.SpeechStatus.Set(site(protocol.SpeechSiteStatus{StandIn: "openai"}))
	if got := s.standInSite(); got != "" {
		t.Errorf("voice mode asks %q by the settings of dictation", got)
	}
	s.SpeechStatus.Set(protocol.SpeechStatus{VoiceMode: &protocol.SpeechSiteStatus{StandIn: "openai"}})
	if got := s.standInSite(); got != protocol.SpeechSiteVoiceModeStandIn {
		t.Errorf("voice mode asks %q", got)
	}
}

func TestDictationWithoutRecognitionSaysWhatToChoose(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	app.SetEnvironment(core.Environment{Locale: "en", Idiom: core.IdiomDesktop})
	app.Settle()
	s.SpeechStatus.Set(protocol.SpeechStatus{STTProvider: "openai", Dictation: &protocol.SpeechSiteStatus{Enabled: true, STTProvider: "openai", Streaming: true}})
	const sentence = "text:Speech recognition can't start on this device. Choose “Server (Whisper)” or set a speech to text address in Settings > Voice."
	s.ToggleVoiceDictation(s.Scope)
	app.WaitFor(sentence, 5*time.Second)
	if s.VoiceRecording.GetUntracked() || len(app.Query("text:/Listening/")) != 0 {
		t.Error("it looks as if something listens")
	}

	// The service went away, or voice mode was turned on, while the microphone runs.
	u := s.currentUtterance(true)
	u.push(make([]int16, 4*dictationChunkSamples))
	s.endUtterance(true)
	app.Settle()
	app.WaitUntil(5*time.Second, func() bool { return s.Speech.Phase.GetUntracked() == VoicePhaseIdle })
	if n := d.times(protocol.MsgDictationStartReq) + d.times(protocol.MsgSpeechTranscribeReq); n != 0 {
		t.Errorf("the voice left the device %d times", n)
	}

	s.SpeechStatus.Set(protocol.SpeechStatus{Dictation: &protocol.SpeechSiteStatus{STTProvider: "openai", Streaming: true, StandIn: "whisper-cli"}})
	s.currentUtterance(true)
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgDictationStartReq) == 1 })
	s.endUtterance(false)
}

func TestDictationInALanguageTheDeviceDoesNotKnow(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	app.SetEnvironment(core.Environment{Locale: "en", Idiom: core.IdiomDesktop, Speech: true})
	app.Settle()
	s.ToggleVoiceDictation(s.Scope)
	app.Settle()
	if app.Speech == nil {
		t.Fatal("the device does not listen")
	}
	app.EndSpeech(string(core.SpeechLanguageUnsupported))
	app.WaitFor("text:/Speech recognition can't start on this device/", 5*time.Second)
	if s.VoiceRecording.GetUntracked() {
		t.Error("it looks as if something listens")
	}
}
