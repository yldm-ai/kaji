package state

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	DictationSystem = "system"
	DictationServer = "server"
	DictationLocal  = "x-asr"
)

// Speaking is derived from VoiceSpeaking.
const (
	VoicePhasePreparing    = "preparing"
	VoicePhaseIdle         = "idle"
	VoicePhaseListening    = "listening"
	VoicePhaseTranscribing = "transcribing"
	VoicePhaseWaiting      = "waiting"
)

// dictationChunkSamples batches microphone callbacks into ~100 ms chunks before they go over the wire.
const dictationChunkSamples = 1600

// SpeechState holds client-side streaming dictation, voice-mode routing, and the local model list.
type SpeechState struct {
	Phase       *core.Signal[string]
	UseSession  *core.Persisted[bool]
	LocalModels *core.Signal[[]protocol.LocalSpeechModel]
	LocalStatus *core.Signal[string]
	startLocal  func()
	stopLocal   func(commit bool)

	mu             sync.Mutex
	utterance      *utteranceStream
	epoch          int // counts the ends of dictation, so that what a recording hears later is dropped (UI goroutine)
	voiceSessionID string
	polling        *client.Client // the host whose models are being read
}

func newSpeechState(cx *core.Scope) *SpeechState {
	return &SpeechState{
		Phase:       core.NewSignal(cx, VoicePhaseIdle),
		LocalStatus: core.NewSignal(cx, ""),
		UseSession:  core.NewPersisted(cx, "kaji.voiceSession", false, core.PersistOptions{}),
		LocalModels: core.NewSignalFunc(cx, []protocol.LocalSpeechModel(nil), nil),
	}
}

// CancelLocalDictation discards an unfinished recording when its voice overlay closes.
func (sp *SpeechState) CancelLocalDictation() {
	if sp.stopLocal != nil {
		sp.stopLocal(false)
	}
}

// VoiceSessionID returns the hidden voice-mode orchestration session, if one is known.
func (sp *SpeechState) VoiceSessionID() string {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.voiceSessionID
}

// trackVoiceSession records the voice-mode orchestration session and reports whether a snapshot belongs to it, so session lists can hide it.
func (s *AppState) trackVoiceSession(a protocol.SessionSnapshot) bool {
	if a.Labels[protocol.VoiceSessionLabel] == "" {
		return false
	}
	if !a.Archived {
		s.Speech.mu.Lock()
		if s.Speech.voiceSessionID == "" {
			s.Speech.voiceSessionID = a.ID
		}
		s.Speech.mu.Unlock()
	}
	return true
}

// utteranceStream feeds microphone audio for one utterance into a daemon dictation stream. If the daemon cannot stream, it falls back to a one-shot upload of the captured audio when the utterance ends.
type utteranceStream struct {
	chunks chan []int16
	finish chan struct{}
	cancel chan struct{}
	once   sync.Once
	draft  *dictationDraft // where the transcript goes (UI goroutine)

	mu      sync.Mutex
	samples []int16
}

func (u *utteranceStream) push(chunk []int16) {
	u.mu.Lock()
	// Keep at most ~60 s of 16 kHz audio for the one-shot fallback.
	if len(u.samples) < 16000*60 {
		u.samples = append(u.samples, chunk...)
	}
	u.mu.Unlock()
	select {
	case u.chunks <- append([]int16(nil), chunk...):
	default:
		// The sender fell behind; the fallback buffer still has the audio but the live stream will miss it.
	}
}

func (u *utteranceStream) sampleCount() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.samples)
}

func (u *utteranceStream) end(finish bool) {
	u.once.Do(func() {
		if finish {
			close(u.finish)
		} else {
			close(u.cancel)
		}
	})
}

// streamingSite returns the speech site for the current mode and whether the daemon can stream it.
func (s *AppState) streamingSite() (string, bool) {
	site := protocol.SpeechSiteDictation
	if s.VoiceModeEnabled.GetUntracked() {
		site = protocol.SpeechSiteVoiceMode
	}
	st := s.SpeechStatus.GetUntracked()
	ss := st.Dictation
	if site == protocol.SpeechSiteVoiceMode {
		ss = st.VoiceMode
	}
	if ss == nil {
		// Older daemons without per-site status: stream whenever a server STT engine exists.
		return site, st.STTProvider == "openai" || st.STTProvider == "whisper-cli"
	}
	return site, ss.Streaming
}

// standInSite returns the speech site to ask when the host listens because this device's own recognition cannot start, for the current mode. It is empty when that would send the voice to a service that nobody set up for speech, and when the host has nothing that recognizes it.
func (s *AppState) standInSite() string {
	site, standIn := protocol.SpeechSiteDictation, protocol.SpeechSiteDictationStandIn
	st := s.SpeechStatus.GetUntracked()
	ss := st.Dictation
	if s.VoiceModeEnabled.GetUntracked() {
		site, standIn, ss = protocol.SpeechSiteVoiceMode, protocol.SpeechSiteVoiceModeStandIn, st.VoiceMode
	}
	switch {
	case ss != nil && ss.StandIn != "":
		return standIn
	case ss != nil && ss.Streaming && ss.STTProvider == "whisper-cli", ss == nil && st.STTProvider == "whisper-cli":
		// An older host. Its own program keeps the voice there.
		return site
	}
	return ""
}

// beginUtterance starts streaming a new utterance; partial transcripts update the live transcript (and, outside voice mode, the composer draft).
func (s *AppState) beginUtterance(standIn bool) *utteranceStream {
	u := &utteranceStream{
		chunks: make(chan []int16, 512),
		finish: make(chan struct{}),
		cancel: make(chan struct{}),
	}
	cl := s.Client()
	site, streaming := s.streamingSite()
	if standIn {
		site = s.standInSite()
		streaming = site != ""
	}
	// The microphone's goroutine starts utterances.
	s.Scope.Post(func() { u.draft = s.newDictationDraft() })
	go s.runUtterance(u, cl, site, streaming)
	return u
}

func (s *AppState) runUtterance(u *utteranceStream, cl *client.Client, site string, streaming bool) {
	var ds *client.DictationStream
	if cl != nil && streaming {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		var err error
		ds, err = cl.StartDictationStream(ctx, client.DictationStreamOptions{
			Site: site,
			OnPartial: func(text string) {
				s.Scope.Post(func() { s.partialTranscript(u.draft, text) })
			},
		})
		cancel()
		if err != nil {
			ds = nil
		}
	}

	var batch []int16
	flush := func() {
		if ds != nil && len(batch) > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := ds.Send(ctx, batch); err != nil {
				ds.Cancel()
				ds = nil
			}
			cancel()
		}
		batch = batch[:0]
	}
	for {
		select {
		case chunk := <-u.chunks:
			batch = append(batch, chunk...)
			if len(batch) >= dictationChunkSamples {
				flush()
			}
		case <-u.cancel:
			if ds != nil {
				ds.Cancel()
			}
			return
		case <-u.finish:
			for drained := false; !drained; {
				select {
				case chunk := <-u.chunks:
					batch = append(batch, chunk...)
				default:
					drained = true
				}
			}
			flush()
			if ds == nil {
				u.mu.Lock()
				captured := u.samples
				u.mu.Unlock()
				s.Scope.Post(func() { s.submitCapturedAudio(u.draft, site, captured) })
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			text, err := ds.Finish(ctx)
			cancel()
			s.Scope.Post(func() {
				s.finishTranscript(u.draft, text, err)
			})
			return
		}
	}
}

// finishUtteranceUI resets the transcript and phase after an utterance resolves.
func (s *AppState) finishUtteranceUI() {
	s.VoiceLiveTranscript.Set("")
	if s.VoiceRecording.GetUntracked() {
		s.Speech.Phase.Set(VoicePhaseListening)
	} else {
		s.Speech.Phase.Set(VoicePhaseIdle)
	}
}

// partialTranscript shows what a recording has heard so far, outside voice mode in the composer as well.
func (s *AppState) partialTranscript(draft *dictationDraft, text string) {
	if !draft.live() {
		return
	}
	s.VoiceLiveTranscript.Set(text)
	if !draft.voice {
		draft.write(text)
	}
}

// finishTranscript takes the daemon's answer to a finished utterance.
func (s *AppState) finishTranscript(draft *dictationDraft, text string, err error) {
	if err != nil {
		if draft.live() {
			s.NotifyError(err.Error())
		}
		s.finishUtteranceUI()
		draft.end(err)
		return
	}
	s.deliverTranscript(draft, text)
}

// deliverTranscript writes a final transcript into the composer, or in voice mode submits it to the selected session or the voice assistant session.
func (s *AppState) deliverTranscript(draft *dictationDraft, text string) {
	text = strings.TrimSpace(text)
	if text == "" || !draft.live() {
		s.finishUtteranceUI()
		draft.end(nil)
		return
	}
	s.VoiceLiveTranscript.Set("")
	if !draft.voice || !s.VoiceModeEnabled.GetUntracked() {
		draft.write(text)
		s.finishUtteranceUI()
		draft.end(nil)
		return
	}
	s.Speech.Phase.Set(VoicePhaseWaiting)
	if s.Speech.UseSession.GetUntracked() {
		s.SendVoiceUtterance(text)
		return
	}
	draft.write(text)
	s.SendPrompt(s.ComposerDraft.GetUntracked())
}

// voiceTurnEnded leaves the waiting phase once the session a voice utterance went to finishes, fails, or is canceled.
func (s *AppState) voiceTurnEnded(ev protocol.SessionStreamEvent) {
	switch ev.Type {
	case protocol.StreamTurnCompleted, protocol.StreamTurnFailed, protocol.StreamTurnCanceled:
	default:
		return
	}
	if s.Speech.Phase.GetUntracked() != VoicePhaseWaiting {
		return
	}
	if ev.SessionID != s.SelectedSessionID.GetUntracked() && ev.SessionID != s.Speech.VoiceSessionID() {
		return
	}
	s.finishUtteranceUI()
}

// wrapSpokenInput marks a voice-mode message as transcribed speech (Paseo voice-config.ts wrapSpokenInput).
func wrapSpokenInput(text string) string {
	return "<spoken-input>\n" + text + "\n</spoken-input>\n<instruction>This message was spoken by the user. Reply in concise plain language because your reply is read aloud.</instruction>"
}

// SendVoiceUtterance routes a voice-mode utterance to the workspace's hidden voice assistant session, creating it on first use. Words that could not be sent go into the composer on screen when they were spoken.
func (s *AppState) SendVoiceUtterance(text string) {
	cl := s.Client()
	ws := s.SelectedWorkspace()
	draft := s.Chat.ActiveDraftKey()
	failed := func(reason string) {
		s.NotifyError(reason)
		s.Chat.RestoreDraft(draft, text, nil)
		s.finishUtteranceUI()
	}
	if cl == nil || ws == nil {
		failed(locales.DaemonNotConnected(s.Scope))
		return
	}
	req := protocol.VoiceSessionEnsureRequest{WorkspaceID: ws.ID, Cwd: ws.Cwd}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ag, err := cl.EnsureVoiceSession(ctx, req)
		if err == nil {
			s.Speech.mu.Lock()
			s.Speech.voiceSessionID = ag.ID
			s.Speech.mu.Unlock()
			_, err = cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: wrapSpokenInput(text), Queue: true})
		}
		if err != nil {
			s.Scope.Post(func() { failed(err.Error()) })
		}
	}()
}

// currentUtterance returns the live utterance, starting one when there is none. standIn says that the host listens in place of the device's own recognition.
func (s *AppState) currentUtterance(standIn bool) *utteranceStream {
	s.Speech.mu.Lock()
	defer s.Speech.mu.Unlock()
	if s.Speech.utterance == nil {
		s.Speech.utterance = s.beginUtterance(standIn)
	}
	return s.Speech.utterance
}

// endUtterance finishes (or cancels) the live utterance and detaches it.
func (s *AppState) endUtterance(finish bool) bool {
	s.Speech.mu.Lock()
	u := s.Speech.utterance
	s.Speech.utterance = nil
	s.Speech.mu.Unlock()
	if u == nil {
		return false
	}
	u.end(finish)
	return true
}

// RefreshLocalSpeechModels loads the daemon's local model catalog and keeps polling while a download runs.
func (s *AppState) RefreshLocalSpeechModels() {
	cl := s.Client()
	if cl == nil {
		return
	}
	s.Speech.mu.Lock()
	if s.Speech.polling == cl {
		s.Speech.mu.Unlock()
		return
	}
	s.Speech.polling = cl
	s.Speech.mu.Unlock()
	go func() {
		defer func() {
			s.Speech.mu.Lock()
			if s.Speech.polling == cl {
				s.Speech.polling = nil
			}
			s.Speech.mu.Unlock()
		}()
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			list, err := cl.ListLocalSpeechModels(ctx)
			cancel()
			if err != nil || s.Client() != cl {
				return
			}
			s.Scope.Post(func() {
				if s.Client() == cl {
					s.Speech.LocalModels.Set(list)
				}
			})
			downloading := false
			for _, m := range list {
				if m.Status == "downloading" {
					downloading = true
				}
			}
			if !downloading {
				return
			}
			time.Sleep(time.Second)
		}
	}()
}

// DownloadLocalSpeechModel starts a model download on the daemon and tracks its progress.
func (s *AppState) DownloadLocalSpeechModel(id string) {
	s.localModelAction(id, func(ctx context.Context, cl *client.Client) error { return cl.DownloadLocalSpeechModel(ctx, id) })
}

// DeleteLocalSpeechModel removes a downloaded model from the daemon.
func (s *AppState) DeleteLocalSpeechModel(id string) {
	s.localModelAction(id, func(ctx context.Context, cl *client.Client) error { return cl.DeleteLocalSpeechModel(ctx, id) })
}

// SetSpeechKey gives the active host the key of its speech service, or takes it away with an empty one, and then calls done. The app does not keep it.
func (s *AppState) SetSpeechKey(key string, done func()) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		st, err := cl.SetSpeechKey(ctx, key)
		s.Scope.Post(func() {
			switch {
			case err != nil:
				s.NotifyError(err.Error())
			case s.Client() == cl:
				s.SpeechStatus.Set(st)
				done()
			}
		})
	}()
}

// LoadSpeechVoices calls show with the voices of the active host's speech service, none when it does not tell them. That is no error: the name of a voice can be typed.
func (s *AppState) LoadSpeechVoices(show func([]protocol.SpeechVoice)) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		voices, _ := cl.SpeechVoices(ctx)
		s.Scope.Post(func() {
			if s.Client() == cl {
				show(voices)
			}
		})
	}()
}

func (s *AppState) localModelAction(id string, fn func(context.Context, *client.Client) error) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := fn(ctx, cl)
		cancel()
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(fmt.Sprintf("%s: %v", id, err))
			}
			s.RefreshLocalSpeechModels()
			s.RefreshTunnelsAndHub()
		})
	}()
}
