package state

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/audio/voice"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CallPhase is what a voice call is doing.
type CallPhase uint8

const (
	CallConnecting CallPhase = iota
	CallListening
	// CallHearing is the user speaking.
	CallHearing
	CallTranscribing
	CallThinking
	CallPreparing
	// CallSpeaking is the agent speaking.
	CallSpeaking
)

// callRate is the sample rate asked of the sound device: the one EveryAPI speaks at.
const callRate = 24000

// callTick is how often the panel learns the levels and what is being said.
const callTick = 100 * time.Millisecond

// CallState is a voice call with a session's agent. What the user says becomes messages of the session, and the agent's replies are read aloud sentence by sentence while it writes them. The daemon recognizes and synthesizes the speech with EveryAPI. There is one call at a time, which goes on while the user looks at something else.
type CallState struct {
	app *AppState

	// SessionID is the session on the line, "" without a call.
	SessionID *core.Signal[string]
	StartedAt *core.Signal[time.Time]
	MicOff    *core.Signal[bool]
	// SpeakerOff leaves the replies to the panel and the conversation.
	SpeakerOff *core.Signal[bool]
	// Level is how loud the one who speaks is, from 0 to 1.
	Level *core.Signal[float32]
	// Caption is what is being said, by the user or the agent.
	Caption *core.Signal[string]
	// Problem is why the last words were not understood, sent or spoken.
	Problem *core.Signal[string]
	// Opening is the bot whose conversation is being opened for a call, "" for none.
	Opening *core.Signal[string]
	// Shrunk is a phone's call that shows as a bar over the app instead of covering it.
	Shrunk *core.Signal[bool]

	connected *core.Signal[bool]
	hearing   *core.Signal[bool]
	playback  *core.Signal[CallPhase]
	// Only the latest utterance owns the live transcript. Older requests can finish in the background.
	utteranceID int
	pending     *core.Signal[CallPhase]

	line *callLine
	// reader and read follow the replies: rows up to read are not read aloud (any more).
	reader replyReader
	read   int64
	// heard is the newest row the call was told of, so that a page brings each reply once.
	heard int64
}

func newCallState(cx *core.Scope, app *AppState) *CallState {
	c := &CallState{
		app:        app,
		SessionID:  core.NewSignal(cx, ""),
		StartedAt:  core.NewSignal(cx, time.Time{}),
		MicOff:     core.NewSignal(cx, false),
		SpeakerOff: core.NewSignal(cx, false),
		Level:      core.NewSignal(cx, float32(0)),
		Caption:    core.NewSignal(cx, ""),
		Problem:    core.NewSignal(cx, ""),
		Opening:    core.NewSignal(cx, ""),
		Shrunk:     core.NewSignal(cx, false),
		connected:  core.NewSignal(cx, false),
		hearing:    core.NewSignal(cx, false),
		playback:   core.NewSignal(cx, CallListening),
		pending:    core.NewSignal(cx, CallListening),
	}
	// A call ends with its session, and with its host.
	cx.Effect(func() {
		id, host := c.SessionID.Get(), app.ActiveHostID.Get()
		if id == "" {
			return
		}
		gone := c.line != nil && c.line.host != host
		if app.ConnStatus.Get() == "connected" {
			a := app.Session(id)
			gone = gone || a == nil || a.Archived
		}
		if gone {
			cx.Untrack(c.HangUp)
		}
	})
	cx.Cleanup(c.HangUp)
	return c
}

// Available reports whether the host and this device can hold a call (tracked).
func (c *CallState) Available() bool {
	info := c.app.ServerInfo.Get()
	return c.app.ConnStatus.Get() == "connected" && info.Features.VoiceCall && info.Access.Allows(protocol.PermWorkspaceWrite) && voice.Supported(c.app.Scope)
}

// active reports whether there is a call. The states that some tests build have none.
func (c *CallState) active() bool { return c != nil && c.line != nil }

// Phase is what the call is doing (tracked).
func (c *CallState) Phase() CallPhase {
	switch {
	case !c.connected.Get():
		return CallConnecting
	case c.hearing.Get():
		return CallHearing
	case c.playback.Get() != CallListening:
		return c.playback.Get()
	case c.pending.Get() != CallListening:
		return c.pending.Get()
	}
	if a := c.app.Session(c.SessionID.Get()); a != nil && (a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing) {
		return CallThinking
	}
	return CallListening
}

// CanCallBot reports whether a bot can be called now (tracked). A paused one takes no messages.
func (c *CallState) CanCallBot(b protocol.Bot) bool {
	return b.ID != "" && !b.Paused && c.Available() && c.app.ServerInfo.Get().Features.BotCall
}

// Bot is the bot on the line, the zero one while a session is that is no bot's home (tracked).
func (c *CallState) Bot() protocol.Bot {
	id := c.SessionID.Get()
	if id == "" {
		return protocol.Bot{}
	}
	for _, b := range c.app.Bots.Bots.Get() {
		if b.HomeSessionID == id {
			return b
		}
	}
	return protocol.Bot{}
}

// StartBot calls a bot: the agent of its home conversation, which the host starts if there is none yet.
func (c *CallState) StartBot(botID string) {
	s := c.app
	if botID == "" || c.Opening.GetUntracked() != "" {
		return
	}
	if c.line != nil && core.Untracked(s.Scope, c.Bot).ID == botID {
		c.Shrunk.Set(false)
		return
	}
	cl := s.Client()
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	line := c.line
	c.Opening.Set(botID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := cl.OpenBotCall(ctx, botID)
		s.Scope.Post(func() {
			c.Opening.Set("")
			// Meanwhile the user went to another host, or called or hung up on somebody.
			if s.Client() != cl || c.line != line {
				return
			}
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.Bots.ApplyBotChanged(protocol.BotChangedEvent{BotID: res.Bot.ID, Bot: &res.Bot})
			// A call ends when its session is not among those of the host, which may tell of a new one only later.
			s.upsertSession(res.Session)
			c.Start(res.Session.ID)
		})
	}()
}

// Start calls the agent of a session, ending a call with another one.
func (c *CallState) Start(sessionID string) {
	s := c.app
	cl := s.Client()
	if c.line != nil && c.SessionID.GetUntracked() == sessionID {
		return
	}
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	c.HangUp()
	// Only one of them can have the microphone.
	s.cancelRecording()
	s.StopAudioPlayback()

	l := &callLine{state: c, offline: errors.New(locales.DaemonNotConnected(s.Scope)), host: s.ActiveHostID.GetUntracked(), session: sessionID, mic: make(chan []int16, 256), done: make(chan struct{}), rate: callRate, channels: 1}
	l.ctx, l.cancel = context.WithCancel(context.Background())
	l.voice = newCallVoice(l.synthesize, func(err error) { l.post(func() { c.Problem.Set(s.UserError(err)) }) })
	c.line = l
	c.reader = replyReader{}
	c.read = 0
	if rows := s.TimelineSignal(sessionID).GetUntracked(); len(rows) > 0 {
		c.read = rows[len(rows)-1].Sequence
	}
	c.heard = c.read
	s.Scope.Batch(func() {
		c.MicOff.Set(false)
		c.SpeakerOff.Set(false)
		c.Problem.Set("")
		c.Caption.Set("")
		c.Level.Set(0)
		c.pending.Set(CallListening)
		c.connected.Set(false)
		c.Shrunk.Set(false)
		c.SessionID.Set(sessionID)
	})
	// The replies arrive only for a conversation that was opened.
	s.openTimeline(sessionID)
	go l.connect(cl)
}

// HangUp ends the call. What the agent is working on goes on.
func (c *CallState) HangUp() {
	l := c.line
	if l == nil {
		return
	}
	c.line = nil
	l.close()
	c.app.Scope.Batch(func() {
		c.SessionID.Set("")
		c.connected.Set(false)
		c.hearing.Set(false)
		c.playback.Set(CallListening)
		c.pending.Set(CallListening)
		c.Level.Set(0)
		c.Caption.Set("")
	})
}

// ToggleMic turns the microphone off or on.
func (c *CallState) ToggleMic() {
	if l := c.line; l != nil {
		off := !c.MicOff.GetUntracked()
		c.MicOff.Set(off)
		l.setMuted(off)
	}
}

// ToggleSpeaker silences the agent or lets it speak again, from its next sentence on.
func (c *CallState) ToggleSpeaker() {
	if l := c.line; l != nil {
		off := !c.SpeakerOff.GetUntracked()
		c.SpeakerOff.Set(off)
		if off {
			l.voice.hush()
			c.playback.Set(CallListening)
		}
	}
}

// Interrupt silences what the agent is saying, as speaking does, for a place that is too loud to talk over it. What it says next is read aloud again.
func (c *CallState) Interrupt() {
	if l := c.line; l != nil {
		l.voice.hush()
		c.interrupted()
	}
}

// follow reads the replies of the session on the line aloud.
func (c *CallState) follow(ev protocol.SessionStreamEvent) {
	if !c.active() || ev.SessionID != c.line.session {
		return
	}
	if row := ev.Row; row != nil && !row.Retired && row.Sequence > c.read && !c.app.timelineBehind(ev.SessionID, row.Sequence) {
		c.heard = max(c.heard, row.Sequence)
		reply := row.Item.Type == protocol.TimelineAssistantMessage && row.Item.Limit == nil
		if row.Sequence > c.reader.seq {
			// Whatever comes after a message ends it.
			c.say(true)
			c.reader = replyReader{}
		}
		if reply && (c.reader.seq == 0 || c.reader.seq == row.Sequence) {
			c.reader.seq, c.reader.text = row.Sequence, row.Item.Text
			c.say(!row.Item.Streaming)
		}
	}
	switch ev.Type {
	case protocol.StreamTurnCompleted, protocol.StreamTurnFailed, protocol.StreamTurnCanceled:
		c.say(true)
	}
}

// missed reads what a page brings that the stream did not, because the connection was away.
func (c *CallState) missed(sessionID string, rows []protocol.TimelineRow) {
	if !c.active() || sessionID != c.line.session {
		return
	}
	for i := range rows {
		if seq := rows[i].Sequence; seq > c.heard || seq == c.reader.seq {
			c.follow(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: sessionID, Row: &rows[i]})
		}
	}
}

// known tells the call on sessionID that its conversation was read for the first time, up to end: those replies are older than the call.
func (c *CallState) known(sessionID string, end int64) {
	if c.active() && sessionID == c.line.session {
		c.heard = max(c.heard, end)
	}
}

func (c *CallState) say(done bool) {
	if c.reader.seq == 0 {
		return
	}
	words := c.reader.next(done)
	if words == "" || c.hearing.GetUntracked() || c.pending.GetUntracked() == CallTranscribing {
		return
	}
	if c.SpeakerOff.GetUntracked() {
		c.Caption.Set(strings.TrimSpace(words))
		return
	}
	if preview := c.line.voice.say(words); preview != "" {
		c.Caption.Set(preview)
		c.playback.Set(CallPreparing)
	}
}

// interrupted stops reading the replies written so far, because the user speaks.
func (c *CallState) interrupted() {
	c.playback.Set(CallListening)
	c.read = max(c.read, c.reader.seq)
	c.reader = replyReader{}
}

// CallSound is the microphone and the speakers of a call: a voice.Session.
type CallSound interface {
	Start() error
	Close()
	SetMuted(bool)
	Format() voice.Format
}

func (c *CallState) openSound(cfg voice.Config) (CallSound, error) {
	// iOS voice chat defaults to the receiver even when the call's speaker button is on.
	if c.app.Scope.Env().OS() == core.OSIOS {
		cfg.Route = voice.RouteSpeaker
	}
	if open := c.app.opts.OpenCallSound; open != nil {
		return open(cfg)
	}
	return voice.Open(c.app.Scope, cfg)
}

// callLine holds what one call uses. Its fields do not change once it is connected.
type callLine struct {
	state   *CallState
	host    string
	session string
	voice   *callVoice
	offline error // what a request without a connection fails with
	ctx     context.Context
	cancel  context.CancelFunc

	mic      chan []int16
	rate     int
	channels int
	echo     bool
	muted    atomic.Bool

	sound CallSound // used on the UI goroutine
	once  sync.Once
	done  chan struct{}
}

// post runs fn on the UI goroutine unless the call has ended by then.
func (l *callLine) post(fn func()) {
	l.state.app.Scope.Post(func() {
		if l.state.line == l {
			fn()
		}
	})
}

func (l *callLine) fail(err error) {
	l.post(func() {
		l.state.HangUp()
		l.state.app.NotifyError(err.Error())
	})
}

func (l *callLine) format() string {
	return "audio/pcm;rate=" + strconv.Itoa(l.rate) + ";bits=16"
}

func (l *callLine) connect(cl *client.Client) {
	// Opening a stream is how the daemon says that nobody is signed in to EveryAPI, before the microphone is on.
	ctx, cancel := context.WithTimeout(l.ctx, 20*time.Second)
	probe, err := cl.StartDictationStream(ctx, client.DictationStreamOptions{Site: protocol.SpeechSiteCall, Format: l.format()})
	cancel()
	if err != nil {
		l.fail(err)
		return
	}
	probe.Cancel()
	l.post(func() {
		// Asked before opening, which would hold the app up while the system's prompt is on screen. Opening tells a refusal.
		l.state.app.Scope.RequestPermission(core.PermissionMicrophone, func(core.PermissionStatus) {
			if l.state.line == l {
				l.open()
			}
		})
	})
}

// open turns the microphone and the speakers on. The sound session belongs to the app's scope, so it opens on the UI goroutine.
func (l *callLine) open() {
	sound, err := l.state.openSound(voice.Config{
		SampleRate:  callRate,
		Channels:    1,
		OnCapture:   l.capture,
		OnRender:    func(buf []float32) int { return l.voice.render(buf, l.channels) },
		OnInterrupt: l.fail,
	})
	if err != nil {
		l.fail(err)
		return
	}
	f := sound.Format()
	l.sound, l.rate, l.channels, l.echo = sound, f.SampleRate, f.Channels, !f.Processing.EchoCancellation
	go l.voice.run(l.ctx)
	go l.listen()
	if err := sound.Start(); err != nil {
		l.fail(err)
		return
	}
	sound.SetMuted(l.muted.Load())
	l.state.app.Scope.Batch(func() {
		l.state.StartedAt.Set(l.state.app.Scope.WallTime())
		l.state.connected.Set(true)
	})
}

func (l *callLine) close() {
	l.once.Do(func() {
		l.cancel()
		close(l.done)
		l.voice.hush()
		if l.sound != nil {
			l.sound.Close()
		}
	})
}

func (l *callLine) setMuted(off bool) {
	l.muted.Store(off)
	if l.sound != nil {
		l.sound.SetMuted(off)
	}
}

// capture runs on the audio thread.
func (l *callLine) capture(samples []float32) {
	select {
	case l.mic <- callMono(samples, l.channels):
	default:
	}
}

// listen cuts what the microphone hears into utterances and keeps the panel informed.
func (l *callLine) listen() {
	c := l.state
	turns := turnDetector{echo: l.echo}
	var lead []int16
	leadMax := int(callLeadIn.Seconds() * float64(l.rate))
	var utterance chan []int16
	var serial int
	push := func(samples []int16) {
		select {
		case utterance <- samples:
		default:
			// The daemon fell far behind.
		}
	}
	end := func() {
		if utterance != nil {
			close(utterance)
			utterance = nil
			l.post(func() { c.hearing.Set(false) })
		}
	}
	defer end()
	var peak float32
	var shown string
	var loud float32
	playback, previousTurn := CallListening, 0
	tick := time.NewTicker(callTick)
	defer tick.Stop()
	for {
		select {
		case <-l.done:
			return
		case samples := <-l.mic:
			if l.muted.Load() {
				continue
			}
			level := soundLevel(samples)
			peak = max(peak, level)
			_, _, over := l.voice.now()
			began, ended := turns.hear(level, time.Duration(len(samples))*time.Second/time.Duration(l.rate), over)
			if began {
				l.voice.hush()
				utterance = make(chan []int16, 8192)
				push(lead)
				lead = nil
				serial++
				id := serial
				l.post(func() {
					c.utteranceID = id
					c.pending.Set(CallTranscribing)
					c.interrupted()
					c.hearing.Set(true)
					c.Problem.Set("")
					c.Caption.Set("")
				})
				go l.transcribe(utterance, id)
			}
			if utterance != nil {
				push(samples)
			} else if lead = append(lead, samples...); len(lead) > leadMax {
				lead = append([]int16(nil), lead[len(lead)-leadMax:]...)
			}
			if ended {
				end()
			}
		case <-tick.C:
			if l.muted.Load() && utterance != nil {
				// What was said until then counts.
				turns.reset()
				end()
			}
			words, level, next, turn := l.voice.snapshot()
			hearing := utterance != nil
			if hearing || next != CallSpeaking {
				level = peak
			}
			peak = 0
			// Between two sentences the agent is still speaking.
			if next == CallPreparing && playback == CallSpeaking && turn == previousTurn {
				next = CallSpeaking
			}
			changed := next != playback || turn != previousTurn
			playback, previousTurn = next, turn
			caption := ""
			if words != "" && words != shown {
				shown, caption = words, words
			} else if next == CallListening {
				shown = ""
			}
			level = min(level*4, 1)
			if level < .02 {
				level = 0
			}
			// Nothing wakes the app up while it is quiet.
			if level == loud && !changed && caption == "" {
				continue
			}
			loud = level
			l.post(func() {
				if !l.voice.current(turn) {
					return
				}
				c.Level.Set(level)
				if changed {
					c.playback.Set(next)
				}
				if caption != "" && !hearing {
					c.Caption.Set(caption)
				}
			})
		}
	}
}

// transcribe streams one utterance to the daemon and sends its words to the agent.
func (l *callLine) transcribe(utterance <-chan []int16, id int) {
	c := l.state
	err := l.converse(utterance, id)
	l.post(func() {
		if c.utteranceID != id {
			return
		}
		c.pending.Set(CallListening)
		if err != nil {
			c.Problem.Set(c.app.UserError(err))
		}
	})
}

func (c *CallState) transcript(id int, text string, final bool) {
	if id != c.utteranceID || c.pending.GetUntracked() != CallTranscribing {
		return
	}
	c.Caption.Set(text)
	if final {
		c.pending.Set(CallThinking)
	}
}

func (l *callLine) converse(utterance <-chan []int16, id int) error {
	c := l.state
	cl := c.app.Client()
	if cl == nil {
		return l.offline
	}
	ctx, cancel := context.WithTimeout(l.ctx, callUtteranceMax+time.Minute)
	defer cancel()
	stream, err := cl.StartDictationStream(ctx, client.DictationStreamOptions{Site: protocol.SpeechSiteCall, Format: l.format(), OnPartial: func(text string) {
		l.post(func() { c.transcript(id, text, false) })
	}})
	if err != nil {
		return err
	}
	var batch []int16
	for open := true; open; {
		var samples []int16
		select {
		case samples, open = <-utterance:
		case <-ctx.Done():
			stream.Cancel()
			return nil
		}
		batch = append(batch, samples...)
		if len(batch) >= l.rate/10 || !open && len(batch) > 0 {
			if err := stream.Send(ctx, batch); err != nil {
				stream.Cancel()
				return err
			}
			batch = batch[:0]
		}
	}
	text, err := stream.Finish(ctx)
	if l.ctx.Err() != nil {
		return nil
	}
	if text = strings.TrimSpace(text); err != nil || text == "" {
		return err
	}
	l.post(func() { c.transcript(id, text, true) })
	// The user talks to the agent as it works, so the words join its turn instead of waiting for the end of it.
	_, err = cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: l.session, Text: text, ClientMessageID: newClientMessageID(), ActiveTurnBehavior: protocol.ActiveTurnSteer, Spoken: true})
	return err
}

func (l *callLine) synthesize(parent context.Context, text string) ([]float32, error) {
	cl := l.state.app.Client()
	if cl == nil {
		return nil, l.offline
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	res, err := cl.SpeechSynthesize(ctx, protocol.SpeechSynthesizeRequest{Text: text, Site: protocol.SpeechSiteCall})
	if err != nil {
		return nil, err
	}
	wav, err := base64.StdEncoding.DecodeString(res.AudioBase64)
	if err != nil {
		return nil, err
	}
	samples, rate, channels, err := decodeWAVFloat32(wav)
	if err != nil {
		return nil, err
	}
	return resampleMono(samples, channels, rate, l.rate), nil
}
