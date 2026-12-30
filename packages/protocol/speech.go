package protocol

const (
	MsgSpeechStatusReq      = "speech.status.request"
	MsgSpeechStatusResp     = "speech.status.response"
	MsgSpeechTranscribeReq  = "speech.transcribe.request"
	MsgSpeechTranscribeResp = "speech.transcribe.response"
	MsgSpeechSynthesizeReq  = "speech.synthesize.request"
	MsgSpeechSynthesizeResp = "speech.synthesize.response"
	MsgSpeechKeySetReq      = "speech.key.set.request"
	MsgSpeechKeySetResp     = "speech.key.set.response"
	MsgSpeechVoicesReq      = "speech.voices.request"
	MsgSpeechVoicesResp     = "speech.voices.response"
)

type SpeechStatus struct {
	Enabled     bool   `json:"enabled"`
	STTReady    bool   `json:"sttReady"`
	TTSReady    bool   `json:"ttsReady"`
	STTProvider string `json:"sttProvider"` // "openai" | "whisper-cli" | "native"
	TTSProvider string `json:"ttsProvider"` // "openai" | "macos-say" | "none"
	Model       string `json:"model,omitempty"`
	Voice       string `json:"voice,omitempty"`
	// Per-site resolution (dictation / voiceMode) and the local model directory.
	Dictation *SpeechSiteStatus `json:"dictation,omitempty"`
	VoiceMode *SpeechSiteStatus `json:"voiceMode,omitempty"`
	// ReadAloud has the voice only. Hosts that do not know SpeechSiteReadAloud leave it out.
	ReadAloud      *SpeechSiteStatus `json:"readAloud,omitempty"`
	LocalModelsDir string            `json:"localModelsDir,omitempty"`
	// KeySet means that the host keeps a key that was entered for the speech service of its settings.
	KeySet bool `json:"keySet,omitempty"`
}

// SpeechKeySetRequest gives the host the key of the speech service, for the addresses of its settings only. An empty one removes it. No answer ever holds it.
type SpeechKeySetRequest struct {
	Key string `json:"key"`
}

// SpeechVoice is one of the voices of the speech service. Name is empty when it has no other than ID.
type SpeechVoice struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

type SpeechTranscribeRequest struct {
	AudioBase64 string `json:"audioBase64"`
	MimeType    string `json:"mimeType,omitempty"` // "audio/wav" | "audio/webm"
	Language    string `json:"language,omitempty"`
	Site        string `json:"site,omitempty"` // "dictation" (default) | "voiceMode" | "dictationStandIn" | "voiceModeStandIn"
}

type SpeechTranscribeResponse struct {
	Text     string `json:"text"`
	Provider string `json:"provider,omitempty"`
}

type SpeechSynthesizeRequest struct {
	Text  string `json:"text"`
	Voice string `json:"voice,omitempty"`
	Site  string `json:"site,omitempty"` // "voiceMode" (default) | "readAloud" | "dictation" | "call"
}

type SpeechSynthesizeResponse struct {
	AudioBase64 string `json:"audioBase64,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
	Provider    string `json:"provider,omitempty"`
	SpokenLocal bool   `json:"spokenLocal,omitempty"`
}
