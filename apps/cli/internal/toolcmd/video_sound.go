//go:build !js

package toolcmd

import (
	"context"
	"encoding/base64"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/media/speech"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	soundRate = 16_000
	// A tenth of a second is quiet when nothing in it is louder than quietPeak, as dictation has it.
	soundStep = soundRate / 10
	quietPeak = 300
	// A line ends at a pause of quietSteps once it has shortestLine, and at the quietest place of its last lookBack steps when it reaches longestLine. Speech engines take up to 30 seconds at once.
	quietSteps   = 6
	shortestLine = 40
	longestLine  = 280
	lookBack     = 50
)

// cutter cuts sound into lines at the pauses between words, which gives the transcript of any speech engine its times.
type cutter struct {
	from time.Duration
	emit func(at time.Duration, samples []int16) error

	// line is the sound since step start, with the peak of each of its full steps.
	line  []int16
	peaks []int
	start int
}

func (c *cutter) add(samples []int16) error {
	c.line = append(c.line, samples...)
	for len(c.line) >= (len(c.peaks)+1)*soundStep {
		n := len(c.peaks) * soundStep
		c.peaks = append(c.peaks, loudest(c.line[n:n+soundStep]))
		if err := c.step(); err != nil {
			return err
		}
	}
	return nil
}

func (c *cutter) step() error {
	n := len(c.peaks)
	if n == quietSteps && c.quietFrom(0) {
		// A line begins a little before its first word.
		c.drop(n - 2)
		return nil
	}
	if n >= shortestLine && c.quietFrom(n-quietSteps) {
		return c.give(n - quietSteps/2)
	}
	if n < longestLine {
		return nil
	}
	at := n - 1
	for i := n - 1; i >= n-lookBack; i-- {
		if c.peaks[i] < c.peaks[at] {
			at = i
		}
	}
	return c.give(at)
}

func (c *cutter) quietFrom(i int) bool {
	for _, p := range c.peaks[i:] {
		if p >= quietPeak {
			return false
		}
	}
	return true
}

// give emits the first steps of the line and goes on after them.
func (c *cutter) give(steps int) error {
	spoken := !quiet(c.peaks[:steps])
	at, samples := c.at(), append([]int16(nil), c.line[:steps*soundStep]...)
	c.drop(steps)
	if !spoken {
		return nil
	}
	return c.emit(at, samples)
}

func (c *cutter) drop(steps int) {
	c.line = append(c.line[:0], c.line[steps*soundStep:]...)
	c.peaks = append(c.peaks[:0], c.peaks[steps:]...)
	c.start += steps
}

func (c *cutter) at() time.Duration {
	return c.from + time.Duration(c.start)*100*time.Millisecond
}

// heard is how much sound there was.
func (c *cutter) heard() time.Duration {
	return time.Duration(c.start)*100*time.Millisecond + time.Duration(len(c.line))*time.Second/soundRate
}

// finish emits what is left.
func (c *cutter) finish() error {
	if quiet(append(c.peaks, loudest(c.line[len(c.peaks)*soundStep:]))) {
		return nil
	}
	return c.emit(c.at(), c.line)
}

// quiet reports whether nothing is said: a single loud step is a click.
func quiet(peaks []int) bool {
	loud := 0
	for _, p := range peaks {
		if p >= quietPeak {
			loud++
		}
	}
	return loud < 2
}

func loudest(samples []int16) int {
	peak := 0
	for _, s := range samples {
		peak = max(peak, int(s), -int(s))
	}
	return peak
}

// transcribePart has the daemon write down one line, with an engine that was set up for speech.
func transcribePart(ctx context.Context, cl *client.Client, samples []int16, language string) (text, engine string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	res, err := cl.SpeechTranscribe(ctx, protocol.SpeechTranscribeRequest{
		AudioBase64: base64.StdEncoding.EncodeToString(speech.EncodeWAV16(samples, soundRate)),
		MimeType:    "audio/wav", Language: language, Site: protocol.SpeechSiteDictationStandIn,
	})
	return res.Text, res.Provider, err
}
