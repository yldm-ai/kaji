//go:build !js

package speech

import (
	"testing"
)

func BenchmarkPass9ParseASRResult_Gzip(b *testing.B) {
	frame := asrReply(0, "open the readme and summarize the architecture", true)
	b.SetBytes(int64(len(frame)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		text, last, err := parseASRResult(frame)
		if err != nil || last || text == "" {
			b.Fatalf("parseASRResult: text=%q last=%v err=%v", text, last, err)
		}
	}
}

func BenchmarkPass9ParseASRResult_Plain(b *testing.B) {
	frame := asrReply(0, "open the readme and summarize the architecture", false)
	b.SetBytes(int64(len(frame)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		text, last, err := parseASRResult(frame)
		if err != nil || last || text == "" {
			b.Fatalf("parseASRResult: text=%q last=%v err=%v", text, last, err)
		}
	}
}

func BenchmarkPass9EncodeASRAudioPacket(b *testing.B) {
	samples := make([]int16, asrFrameSamples)
	for i := range samples {
		samples[i] = int16(i * 17)
	}
	var frame []byte
	b.SetBytes(int64(len(samples) * 2))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		frame = encodeASRAudioFrame(frame, samples, 0)
		if len(frame) != 8+2*len(samples) {
			b.Fatal("unexpected frame len")
		}
	}
}

func TestPass9SpeechFrameAndGzipPoolParity(t *testing.T) {
	samples := []int16{-32768, -1, 0, 1, 1234, 32767}
	got := encodeASRAudioFrame(nil, samples, asrLast)
	raw := make([]byte, 2*len(samples))
	for i, v := range samples {
		raw[2*i] = byte(v)
		raw[2*i+1] = byte(v >> 8)
	}
	want := asrFrame(asrAudio, asrLast, 0, raw)
	if string(got) != string(want) {
		t.Fatalf("encodeASRAudioFrame mismatch: got=%x want=%x", got, want)
	}
	// Verify repeated gzipped parseASRResult calls reuse reader safely without leaking state.
	for _, msg := range []string{"first", "second longer message", "third 日本語"} {
		frame := asrReply(asrLast, msg, true)
		text, last, err := parseASRResult(frame)
		if err != nil || !last || text != msg {
			t.Fatalf("parseASRResult(%q) = %q, %v, %v", msg, text, last, err)
		}
	}
}
