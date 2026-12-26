//go:build !js

package fixture

import (
	"slices"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/audio/voice"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CallSound is the microphone and the speakers of the calls in a test: nsgotest's own headless, and its stand-in on a platform, where nsgotest would open the real ones.
type CallSound struct {
	app *nsgotest.App

	mu     sync.Mutex
	cfg    voice.Config
	opened bool
	open   bool
	muted  bool
}

// StartCallTestApp is StartApprovalsTestApp with the sound of its calls in the test's hands.
func StartCallTestApp(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *CallSound, *client.Client, protocol.SessionSnapshot) {
	t.Helper()
	s := &CallSound{}
	var boot state.BootOptions
	if !Headless() {
		boot.OpenCallSound = func(cfg voice.Config) (state.CallSound, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.cfg, s.opened = cfg, true
			return callSoundSession{s}, nil
		}
	}
	app, cl, session := StartApprovalsTestAppWith(t, boot, opts...)
	s.app = app
	return app, s, cl, session
}

type callSoundSession struct{ s *CallSound }

func (c callSoundSession) Start() error { c.set(func() { c.s.open = true }); return nil }
func (c callSoundSession) Close()       { c.set(func() { c.s.open = false }) }
func (c callSoundSession) SetMuted(muted bool) {
	c.set(func() { c.s.muted = muted })
}
func (c callSoundSession) Format() voice.Format {
	return voice.Format{SampleRate: c.s.cfg.SampleRate, Channels: c.s.cfg.Channels, Processing: voice.Full3A()}
}

func (c callSoundSession) set(change func()) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	change()
}

// Hear has the microphone hear samples.
func (s *CallSound) Hear(samples []float32) {
	if Headless() {
		s.app.EmitVoiceCapture(samples)
		return
	}
	s.mu.Lock()
	open, muted, capture := s.open, s.muted, s.cfg.OnCapture
	s.mu.Unlock()
	if open {
		samples = slices.Clone(samples)
		if muted {
			clear(samples)
		}
		capture(samples)
	}
}

// Play returns the next frames of what the speakers play.
func (s *CallSound) Play(frames int) []float32 {
	if Headless() {
		return s.app.PullVoiceRender(frames)
	}
	s.mu.Lock()
	open, render := s.open, s.cfg.OnRender
	s.mu.Unlock()
	if !open {
		return nil
	}
	buf := make([]float32, frames)
	return buf[:render(buf)]
}

// Open reports whether the microphone and the speakers are on.
func (s *CallSound) Open() bool {
	if Headless() {
		return s.app.VoiceActive()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open
}

// Opened reports whether they were ever opened.
func (s *CallSound) Opened() bool {
	if Headless() {
		_, opened := s.app.VoiceConfig()
		return opened
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.opened
}

// Muted reports whether the microphone is muted.
func (s *CallSound) Muted() bool {
	if Headless() {
		return s.app.VoiceMuted()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.muted
}
