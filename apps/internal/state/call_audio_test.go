package state

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTurnDetector(t *testing.T) {
	const step = 20 * time.Millisecond
	// hear feeds a level for a while and returns when speech began and ended, or -1.
	hear := func(d *turnDetector, level float32, long time.Duration, over bool) (began, ended time.Duration) {
		began, ended = -1, -1
		for at := step; at <= long; at += step {
			b, e := d.hear(level, step, over)
			if b {
				began = at
			}
			if e {
				ended = at
			}
		}
		return began, ended
	}
	d := &turnDetector{}
	if b, _ := hear(d, .01, 5*time.Second, false); b >= 0 {
		t.Fatal("a quiet room counts as speech")
	}
	if b, _ := hear(d, .2, 80*time.Millisecond, false); b >= 0 {
		t.Fatal("a click counts as speech")
	}
	hear(d, 0, time.Second, false)
	if b, _ := hear(d, .1, time.Second, false); b != callSpeechAfter {
		t.Fatalf("speech began after %v", b)
	}
	if _, e := hear(d, 0, 500*time.Millisecond, false); e >= 0 {
		t.Fatal("a pause for breath ended the utterance")
	}
	hear(d, .1, 200*time.Millisecond, false)
	if _, e := hear(d, 0, time.Second, false); e != callQuietAfter {
		t.Fatalf("the utterance ended after %v", e)
	}
	hear(d, .1, time.Second, false)
	if _, e := hear(d, .1, 2*time.Minute, false); e < 0 || e > callUtteranceMax {
		t.Fatalf("an endless utterance ended after %v", e)
	}

	// Talking over the agent takes longer, and more voice where the microphone hears the speakers.
	d = &turnDetector{}
	if b, _ := hear(d, .06, time.Second, true); b != callOverAfter {
		t.Fatalf("talking over the agent began after %v", b)
	}
	d = &turnDetector{echo: true}
	if b, _ := hear(d, .06, time.Second, true); b >= 0 {
		t.Fatal("the agent interrupts itself")
	}
	if b, _ := hear(d, .15, time.Second, true); b != callOverAfter {
		t.Fatalf("talking over the speakers began after %v", b)
	}
}

func TestReplyReader(t *testing.T) {
	const reply = "Sure. I will look at `main.go` first. 好的。我来看一下。\n\n```go\nx := 1\n```\n\n**One. Two.**\n\nThat is **all** there is"
	r := &replyReader{}
	var pieces []string
	for i := range reply {
		r.text = reply[:i]
		if s := r.next(false); s != "" {
			pieces = append(pieces, s)
		}
	}
	r.text = reply
	early := strings.Join(pieces, "")
	if !strings.HasPrefix(early, "Sure. I will look at main.go first. 好的。") || strings.Contains(early, "all there") {
		t.Fatalf("read while it was written: %q", pieces)
	}
	if len(pieces) < 4 {
		t.Fatalf("the sentences come together: %q", pieces)
	}
	all := early + r.next(true)
	if want := "Sure. I will look at main.go first. 好的。 我来看一下。 One. Two. That is all there is. "; all != want {
		t.Fatalf("read %q, want %q", all, want)
	}
	if s := r.next(true); s != "" {
		t.Fatalf("read twice: %q", s)
	}
}

func TestReplyReaderSpeaksCompleteChineseBeforeTurnEnd(t *testing.T) {
	r := replyReader{text: "我在查"}
	if got := r.next(false); got != "" {
		t.Fatalf("spoke a partial sentence %q", got)
	}
	r.text = "我在查。"
	if got := r.next(false); got != "我在查。 " {
		t.Fatalf("complete sentence still waiting for the next event: %q", got)
	}
	r.text += "找到了！"
	if got := r.next(false); got != "找到了！ " {
		t.Fatalf("continuation %q", got)
	}
	if got := r.next(true); got != "" {
		t.Fatalf("repeated on completion: %q", got)
	}
}

func TestCallSpeaksFinalRowBeforeTurnEnds(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	v := newCallVoice(nil, nil)
	c := newCallState(cx, &AppState{Scope: cx, ActiveHostID: core.NewSignal(cx, "")})
	c.line = &callLine{session: "active", voice: v}
	row := protocol.TimelineRow{Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "明白", Streaming: true}}
	ev := protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: "active", Row: &row}
	c.follow(ev)
	if !v.idle() {
		t.Fatal("unfinished word was spoken")
	}
	row.Item.Streaming = false
	c.follow(ev)
	if got := strings.TrimSpace(v.waiting); got != "明白。" {
		t.Fatalf("complete message waiting for turn completion: %q", got)
	}
	c.connected.Set(true)
	if c.Phase() != CallPreparing {
		t.Fatal("caller cannot interrupt before the first audio tick")
	}
	if got := c.Caption.GetUntracked(); got != "明白。" {
		t.Fatalf("missing caption before synthesis: %q", got)
	}
	queued := v.waiting
	c.follow(protocol.SessionStreamEvent{SessionID: ev.SessionID, Type: protocol.StreamTurnCompleted})
	if v.waiting != queued {
		t.Fatal("turn completion repeated the reply")
	}

	_, turn, ctx := v.take(t.Context())
	if _, _, phase, _ := v.snapshot(); phase != CallPreparing {
		t.Fatalf("synthesis phase = %v", phase)
	}
	c.Interrupt()
	if ctx.Err() == nil || !v.idle() || v.current(turn) {
		t.Fatal("interrupted synthesis still active")
	}
	c.follow(ev)
	if !v.idle() {
		t.Fatal("interrupted row replayed")
	}
	c.ToggleSpeaker()
	row.Sequence++
	row.Item.Text = "只看字幕。"
	c.follow(ev)
	if got := c.Caption.GetUntracked(); got != row.Item.Text || !v.idle() {
		t.Fatalf("silent reply: %q, idle %v", got, v.idle())
	}
	c.ToggleSpeaker()
	c.follow(ev)
	if !v.idle() {
		t.Fatal("unmuting replayed silent captions")
	}
	row.Sequence++
	row.Item.Text = "下一句。"
	c.follow(ev)
	if v.idle() || c.Caption.GetUntracked() != row.Item.Text {
		t.Fatal("new reply did not resume after unmuting")
	}
}

func TestCallTranscriptBelongsToLatestUtterance(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	c := newCallState(cx, &AppState{Scope: cx, ActiveHostID: core.NewSignal(cx, "")})
	c.connected.Set(true)
	c.utteranceID = 2
	c.pending.Set(CallTranscribing)
	c.transcript(2, "new", false)
	c.transcript(1, "old", true)
	if c.Caption.GetUntracked() != "new" || c.Phase() != CallTranscribing {
		t.Fatal("late final transcript overwrote the current utterance")
	}
	c.transcript(2, "newest", true)
	c.transcript(2, "new", false)
	if c.Caption.GetUntracked() != "newest" || c.Phase() != CallThinking {
		t.Fatal("late partial transcript overwrote the final transcript")
	}
}

func TestCallStartsWithOneSentence(t *testing.T) {
	v := newCallVoice(nil, nil)
	if preview := v.say("好的。 这里是后面的内容。 "); preview != "好的。" {
		t.Fatalf("caption ran ahead of the first audio clip: %q", preview)
	}
	first, _, _ := v.take(t.Context())
	defer v.hush()
	if first != "好的。" {
		t.Fatalf("first synthesis waits for the whole answer: %q", first)
	}
}

func TestCallVoice(t *testing.T) {
	release := make(chan struct{})
	asked := make(chan string, 8)
	failures := make(chan error, 1)
	v := newCallVoice(func(_ context.Context, text string) ([]float32, error) {
		asked <- text
		<-release
		if text == "Broken." {
			return nil, errors.New("no voice")
		}
		return []float32{.5, .5, .5}, nil
	}, func(err error) { failures <- err })
	go v.run(t.Context())
	settle := func() {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			v.mu.Lock()
			ready := !v.busy && v.waiting == ""
			v.mu.Unlock()
			if ready {
				return
			}
			if time.Now().After(end) {
				t.Fatal("the voice does not get done")
			}
		}
	}

	v.say(" \n— ")
	v.say("One. ")
	if got := <-asked; got != "One." {
		t.Fatalf("asked for %q", got)
	}
	// What comes meanwhile is one piece.
	v.say("Two. ")
	v.say("Three. ")
	release <- struct{}{}
	if got := <-asked; got != "Two. Three." {
		t.Fatalf("asked for %q", got)
	}
	release <- struct{}{}
	settle()
	buf := make([]float32, 8)
	if n := v.render(buf, 2); n != 4 || buf[7] != .5 {
		t.Fatalf("rendered %d frames %v", n, buf)
	}
	if words, level, active := v.now(); words != "Two. Three." || !active || math.Abs(float64(level)-.5) > 1e-6 {
		t.Fatalf("now %q %v %v", words, level, active)
	}

	// Speech that is ready only after the voice was silenced is dropped.
	v.say("Four.")
	<-asked
	v.hush()
	release <- struct{}{}
	settle()
	if n := v.render(buf, 1); n != 0 || !v.idle() {
		t.Fatalf("%d frames after silence", n)
	}

	v.say("Broken.")
	<-asked
	release <- struct{}{}
	select {
	case <-failures:
	case <-time.After(5 * time.Second):
		t.Fatal("a failure is not told")
	}
}

func TestResampleMono(t *testing.T) {
	got := resampleMono([]float32{0, 1, 1, 0, 0, 1, 1, 0}, 2, 24000, 48000)
	if len(got) != 8 {
		t.Fatalf("%d samples", len(got))
	}
	for i, v := range got {
		if v != .5 {
			t.Fatalf("sample %d is %v", i, v)
		}
	}
	if n := len(callMono(make([]float32, 9), 2)); n != 4 {
		t.Fatalf("%d mono samples", n)
	}
}

func TestCallInterruptionReleasesNextReply(t *testing.T) {
	asked := make(chan string, 2)
	v := newCallVoice(func(ctx context.Context, words string) ([]float32, error) {
		asked <- words
		<-ctx.Done()
		return nil, ctx.Err()
	}, func(err error) { t.Errorf("interruption reported as failure: %v", err) })
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		v.run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	for _, words := range []string{"原来的话。", "新的回答。"} {
		v.say(words)
		select {
		case got := <-asked:
			if got != words {
				t.Fatalf("got %q, want %q", got, words)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("previous synthesis still blocks speech")
		}
		v.hush()
	}
}

// The connection drops during a call. The replies that the agent wrote meanwhile are read aloud once each after it is back, in their order, and a live reply waits for those before it.
func TestCallReadsWhatItMissedWhileAway(t *testing.T) {
	s := newSessionSplitTestState(t)
	const id = "se-impl"
	row := func(seq int64, kind protocol.TimelineItemType, text string) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: id, Epoch: 1, Sequence: seq, Item: protocol.TimelineItem{Type: kind, Text: text}}
	}
	page := func(rows ...protocol.TimelineRow) protocol.FetchTimelineResponse {
		return protocol.FetchTimelineResponse{SessionID: id, Epoch: 1, Rows: rows, EndCursor: &protocol.TimelineCursor{Epoch: 1, Seq: rows[len(rows)-1].Sequence}}
	}
	live := func(r protocol.TimelineRow) {
		s.applyStreamEvent(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: id, Row: &r})
	}
	v := newCallVoice(nil, nil)
	said := func() string {
		out := strings.TrimSpace(v.waiting)
		v.waiting = ""
		return out
	}

	s.Call = newCallState(s.Scope, s)
	s.Call.line = &callLine{session: id, voice: v}
	// What the conversation held when the call began is not read.
	s.installTimelineTail(nil, id, page(row(1, protocol.TimelineUserMessage, "Hi"), row(2, protocol.TimelineAssistantMessage, "Old answer.")))
	live(row(3, protocol.TimelineAssistantMessage, "First."))
	if got := said(); got != "First." {
		t.Fatalf("live reply = %q", got)
	}

	// Rows 4 to 6 were written while the connection was away, and 7 comes live before the page with them.
	missed := []protocol.TimelineRow{row(4, protocol.TimelineAssistantMessage, "Second."), row(5, protocol.TimelineToolCall, ""), row(6, protocol.TimelineAssistantMessage, "Third.")}
	last := row(7, protocol.TimelineAssistantMessage, "Fourth.")
	live(last)
	if got := said(); got != "" {
		t.Fatalf("read before the replies that came first: %q", got)
	}
	s.applyTimelinePage(id, page(append(missed, last)...))
	if got := said(); got != "Second. Third. Fourth." {
		t.Fatalf("after the connection was back = %q", got)
	}
	// A page may bring rows again that were read.
	s.applyTimelinePage(id, page(append(missed, last)...))
	live(last)
	if got := said(); got != "" {
		t.Fatalf("read again: %q", got)
	}
	// A page that starts the conversation over, after a long absence, does so too.
	s.installTimelineTail(nil, id, page(last, row(8, protocol.TimelineAssistantMessage, "Fifth.")))
	if got := said(); got != "Fifth." {
		t.Fatalf("after a new tail = %q", got)
	}
}
