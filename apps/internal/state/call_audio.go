package state

import (
	"context"
	"math"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/clipperhouse/uax29/v2/sentences"
	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
)

// Levels are the root mean square of a piece of sound. Speech begins above the first and is over below the second. Without echo cancellation the speakers reach the microphone, so talking over the agent takes a level of its own.
const (
	callSpeechLevel = 0.030
	callQuietLevel  = 0.018
	callOverLevel   = 0.085

	callSpeechAfter = 120 * time.Millisecond
	callOverAfter   = 240 * time.Millisecond
	callQuietAfter  = 560 * time.Millisecond
	// callLeadIn is the sound kept from before speech was noticed, so that its first syllable is not lost.
	callLeadIn = 400 * time.Millisecond
	// callUtteranceMax ends an utterance before EveryAPI's limit of 120 seconds does.
	callUtteranceMax = 110 * time.Second
)

// turnDetector finds where the user begins and stops speaking.
type turnDetector struct {
	// echo means that the microphone hears the speakers.
	echo bool

	speaking bool
	loud     time.Duration
	quiet    time.Duration
	length   time.Duration
}

// hear takes the level of the next piece of sound, which lasts d; over means that the agent is speaking.
func (t *turnDetector) hear(level float32, d time.Duration, over bool) (began, ended bool) {
	if t.speaking {
		t.length += d
		if level < callQuietLevel {
			t.quiet += d
		} else {
			t.quiet = 0
		}
		if t.quiet >= callQuietAfter || t.length >= callUtteranceMax {
			t.reset()
			return false, true
		}
		return false, false
	}
	need, after := float32(callSpeechLevel), callSpeechAfter
	if over {
		after = callOverAfter
		if t.echo {
			need = callOverLevel
		}
	}
	if level >= need {
		t.loud += d
	} else {
		// The gaps between syllables take back a part only.
		t.loud = max(t.loud-d/2, 0)
	}
	if t.loud < after {
		return false, false
	}
	t.speaking, t.loud, t.quiet, t.length = true, 0, 0, 0
	return true, false
}

func (t *turnDetector) reset() { t.speaking, t.loud, t.quiet, t.length = false, 0, 0, 0 }

func soundLevel(samples []int16) float32 {
	if len(samples) == 0 {
		return 0
	}
	var sum float64
	for _, v := range samples {
		f := float64(v) / 32768
		sum += f * f
	}
	return float32(math.Sqrt(sum / float64(len(samples))))
}

// callMono turns captured sound into the 16-bit mono that the daemon takes.
func callMono(samples []float32, channels int) []int16 {
	channels = max(channels, 1)
	out := make([]int16, len(samples)/channels)
	for i := range out {
		var sum float32
		for c := range channels {
			sum += samples[i*channels+c]
		}
		out[i] = int16(max(-1, min(1, sum/float32(channels))) * 32767)
	}
	return out
}

// resampleMono converts decoded speech to the rate and one channel of the call.
func resampleMono(samples []float32, channels, from, to int) []float32 {
	channels = max(channels, 1)
	n := len(samples) / channels
	mono := make([]float32, n)
	for i := range mono {
		for c := range channels {
			mono[i] += samples[i*channels+c] / float32(channels)
		}
	}
	if from == to || from <= 0 || to <= 0 || n == 0 {
		return mono
	}
	out := make([]float32, int(int64(n)*int64(to)/int64(from)))
	step := float64(from) / float64(to)
	for i := range out {
		at := float64(i) * step
		j := min(int(at), n-1)
		k := min(j+1, n-1)
		f := float32(at - float64(j))
		out[i] = mono[j]*(1-f) + mono[k]*f
	}
	return out
}

// replyReader hands out a reply sentence by sentence while it is still being written.
type replyReader struct {
	seq  int64  // the row being read, 0 for none
	text string // its Markdown so far
	read int    // how many of its sentences were handed out
}

var unclosedMarks = strings.NewReplacer("**", "", "`", "")

// next returns the sentences that are complete since the last call; done also takes the last one, which may otherwise still grow.
func (r *replyReader) next(done bool) string {
	said := chatview.SpokenSentences(r.text)
	if !done && len(said) > 0 {
		// SpokenSentences adds a pause even to unfinished text. Only trust an explicit terminator present in both the stream and the spoken sentence. A period can still become a decimal or part of a file name.
		raw := strings.TrimSpace(r.text)
		last := said[len(said)-1]
		end, _ := utf8.DecodeLastRuneInString(last)
		if !strings.HasSuffix(raw, last) || !strings.ContainsRune("。？！?!", end) {
			said = said[:len(said)-1]
		}
	}
	if r.read >= len(said) {
		return ""
	}
	// Emphasis and code that are not closed yet are still plain text to the parser, marks included.
	words := unclosedMarks.Replace(strings.Join(said[r.read:], " ")) + " "
	r.read = len(said)
	return words
}

// callClip is a stretch of synthesized speech and the words it says.
type callClip struct {
	words   string
	samples []float32
}

// callVoice speaks what it is given, in order. Text that arrives while a piece is synthesized is spoken as one piece after it, which keeps the pauses natural and the requests few.
type callVoice struct {
	synthesize func(context.Context, string) ([]float32, error)
	failed     func(error)

	mu      sync.Mutex
	waiting string
	busy    bool
	cancel  context.CancelFunc
	clips   []callClip
	level   float32
	// turn counts the times the voice was silenced: speech that is ready only after that is dropped.
	turn int
	wake chan struct{}
}

// callPieceMax is how many characters are synthesized at once.
const callPieceMax = 240

func newCallVoice(synthesize func(context.Context, string) ([]float32, error), failed func(error)) *callVoice {
	return &callVoice{synthesize: synthesize, failed: failed, wake: make(chan struct{}, 1)}
}

// say returns the first caption when it starts a new queue.
func (v *callVoice) say(words string) (preview string) {
	if !strings.ContainsFunc(words, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) {
		return ""
	}
	v.mu.Lock()
	if !v.busy && v.waiting == "" && len(v.clips) == 0 {
		// Invalidate pending UI ticks even if synthesis finishes before the next tick.
		v.turn++
		if it := sentences.FromString(words); it.Next() {
			preview = strings.TrimSpace(it.Value())
		}
	}
	v.waiting += words
	v.mu.Unlock()
	select {
	case v.wake <- struct{}{}:
	default:
	}
	return preview
}

// hush stops speaking at once.
func (v *callVoice) hush() {
	v.mu.Lock()
	v.waiting, v.clips, v.level = "", nil, 0
	v.turn++
	v.busy = false
	if v.cancel != nil {
		v.cancel()
	}
	v.mu.Unlock()
}

// take removes the next piece from what waits.
func (v *callVoice) take(parent context.Context) (words string, turn int, ctx context.Context) {
	v.mu.Lock()
	defer v.mu.Unlock()
	end := 0
	for it := sentences.FromString(v.waiting); it.Next(); {
		// Start playback with one sentence. Batch the rest while audio is already buffered.
		if end > 0 && (len(v.clips) == 0 || end+len(it.Value()) > callPieceMax) {
			break
		}
		end += len(it.Value())
	}
	words, v.waiting = strings.TrimSpace(v.waiting[:end]), v.waiting[end:]
	v.busy = words != ""
	if v.busy {
		ctx, v.cancel = context.WithCancel(parent)
	}
	return words, v.turn, ctx
}

// run synthesizes until the call ends.
func (v *callVoice) run(parent context.Context) {
	done := parent.Done()
	for {
		select {
		case <-done:
			return
		case <-v.wake:
		}
		for {
			words, turn, ctx := v.take(parent)
			if words == "" {
				break
			}
			samples, err := v.synthesize(ctx, words)
			v.mu.Lock()
			v.cancel()
			v.cancel = nil
			v.busy = false
			current := turn == v.turn
			if current && err == nil && len(samples) > 0 {
				v.clips = append(v.clips, callClip{words, samples})
			}
			v.mu.Unlock()
			select {
			case <-done:
				return
			default:
			}
			if err != nil && current {
				v.failed(err)
			}
		}
	}
}

// render fills buf, whose frames have channels samples each, and returns the frames written. The audio thread calls it.
func (v *callVoice) render(buf []float32, channels int) int {
	channels = max(channels, 1)
	frames := len(buf) / channels
	v.mu.Lock()
	defer v.mu.Unlock()
	n := 0
	var sum float64
	for n < frames && len(v.clips) > 0 {
		clip := &v.clips[0]
		m := min(frames-n, len(clip.samples))
		for i, s := range clip.samples[:m] {
			sum += float64(s) * float64(s)
			for c := range channels {
				buf[(n+i)*channels+c] = s
			}
		}
		n += m
		if clip.samples = clip.samples[m:]; len(clip.samples) == 0 {
			v.clips = v.clips[1:]
		}
	}
	v.level = 0
	if n > 0 {
		v.level = float32(math.Sqrt(sum / float64(n)))
	}
	return n
}

// now tells the words being spoken with their level, and whether more is to come or being spoken.
func (v *callVoice) now() (words string, level float32, active bool) {
	words, level, phase, _ := v.snapshot()
	return words, level, phase == CallSpeaking
}

// snapshot distinguishes queued work from audible speech without raising the microphone threshold during synthesis.
func (v *callVoice) snapshot() (words string, level float32, phase CallPhase, turn int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.clips) > 0 {
		return v.clips[0].words, v.level, CallSpeaking, v.turn
	}
	if v.busy || v.waiting != "" {
		return "", 0, CallPreparing, v.turn
	}
	return "", 0, CallListening, v.turn
}

func (v *callVoice) current(turn int) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return turn == v.turn
}

// idle reports that nothing is spoken, synthesized or waiting.
func (v *callVoice) idle() bool {
	_, _, phase, _ := v.snapshot()
	return phase == CallListening
}
