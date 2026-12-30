package chatpicture

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
)

func benchMessages() []Message {
	msgs := make([]Message, 0, 20)
	for range 10 {
		msgs = append(msgs,
			Message{
				User: true,
				Text: "  Can you review `apps/internal/content/chatpicture` & check whether <script> tags or \"quotes\" break layout?\nAlso verify edge cases.  ",
			},
			Message{
				Text: "## Review Notes\n\nHere is a summary of findings:\n\n- **Security**: CSP blocks remote assets & inline scripts.\n- **Tables**:\n\n| File | Role | Status |\n|---|---|---|\n| `page.go` | HTML builder | OK |\n| `trim.go` | PNG crop | Needs tuning |\n\n```go\nfunc check(x, y int) bool {\n\treturn x < y && y > 0\n}\n```\n\n> Keep output deterministic and compact.\n",
			},
		)
	}
	return msgs
}

func makeBenchPNG(b *testing.B, width, height int, content image.Rectangle, useRGBA bool) []byte {
	b.Helper()
	bg := color.NRGBA{R: 16, G: 17, B: 20, A: 255}
	fg := color.NRGBA{R: 90, G: 90, B: 200, A: 255}
	var img draw.Image
	if useRGBA {
		img = image.NewRGBA(image.Rect(0, 0, width, height))
	} else {
		img = image.NewNRGBA(image.Rect(0, 0, width, height))
	}
	draw.Draw(img, img.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)
	if !content.Empty() {
		draw.Draw(img, content, image.NewUniform(fg), image.Point{}, draw.Src)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		b.Fatal(err)
	}
	return out.Bytes()
}

func BenchmarkPage(b *testing.B) {
	msgs := benchMessages()
	theme := Theme{
		Background: "#101114",
		Text:       "#f3f4f6",
		Muted:      "#9ca3af",
		Bubble:     "#2563eb",
		BubbleText: "#ffffff",
		Code:       "#1f2937",
		Line:       "#374151",
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		sink = Page(msgs, theme)
	}
	if len(sink) == 0 {
		b.Fatal("empty page")
	}
}

func BenchmarkTrimShortNRGBA(b *testing.B) {
	data := makeBenchPNG(b, 800, 1000, image.Rect(48, 24, 752, 260), false)
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	var sink []byte
	for range b.N {
		sink = Trim(data)
	}
	if len(sink) == 0 || len(sink) == len(data) {
		b.Fatalf("expected trimmed png, got %d bytes", len(sink))
	}
}

func BenchmarkTrimShortRGBA(b *testing.B) {
	data := makeBenchPNG(b, 800, 1000, image.Rect(48, 24, 752, 260), true)
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	var sink []byte
	for range b.N {
		sink = Trim(data)
	}
	if len(sink) == 0 || len(sink) == len(data) {
		b.Fatalf("expected trimmed png, got %d bytes", len(sink))
	}
}

func BenchmarkTrimFullNRGBA(b *testing.B) {
	data := makeBenchPNG(b, 800, 1000, image.Rect(48, 24, 752, 976), false)
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	var sink []byte
	for range b.N {
		sink = Trim(data)
	}
	if len(sink) != len(data) {
		b.Fatalf("expected untrimmed png, got %d != %d", len(sink), len(data))
	}
}
