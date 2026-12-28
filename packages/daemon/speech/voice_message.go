//go:build !js

package speech

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/pion/opus"
	"github.com/pion/opus/pkg/oggreader"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	messageRate = 16_000
	// longestMessage bounds the memory of a decoded voice message.
	longestMessage = 15 * 60 * messageRate
	// messageWait is for a message of minutes, where a dictated segment has seconds.
	messageWait = 5 * time.Minute
)

// TranscribeMessage turns a recorded voice message into text, with the engine that is set for dictation. An API key alone that the environment has for other work does not count as one, because nobody chose it for what other people say.
func (s *Service) TranscribeMessage(ctx context.Context, audio []byte, mimeType string) (string, error) {
	plan := s.resolveSTT(protocol.SpeechSiteDictationStandIn)
	if !plan.Streaming() {
		return "", errors.New("no speech-to-text engine is set for the daemon")
	}
	// Messengers record Opus, which whisper-cli and several services do not read.
	if bytes.HasPrefix(audio, []byte("OggS")) {
		samples, err := decodeOggOpus(audio)
		if err != nil {
			return "", fmt.Errorf("read the voice message: %w", err)
		}
		audio, mimeType = encodeWAV16(samples, messageRate), "audio/wav"
	}
	return s.transcribeAudio(ctx, plan, audio, mimeType, messageWait)
}

func decodeOggOpus(data []byte) ([]int16, error) {
	ogg, _, err := oggreader.NewWith(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	decoder, err := opus.NewDecoderWithOutput(messageRate, 1)
	if err != nil {
		return nil, err
	}
	var out []int16
	// The longest packet has 120 ms.
	frame := make([]int16, messageRate*120/1000)
	for {
		packet, _, err := ogg.ParseNextPacket()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if len(packet) == 0 || bytes.HasPrefix(packet, []byte("OpusTags")) {
			continue
		}
		n, err := decoder.DecodeToInt16(packet, frame)
		if err != nil {
			return nil, err
		}
		if out = append(out, frame[:n]...); len(out) > longestMessage {
			return nil, errors.New("it is longer than 15 minutes")
		}
	}
}
