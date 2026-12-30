package browserauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"testing"
)

func makeBenchmarkSnapshotJSON(groups, childrenPerGroup int) string {
	type refEntry struct {
		Ref         string      `json:"ref"`
		Fingerprint Fingerprint `json:"fingerprint"`
	}
	root := snapshotNode{
		Kind: "role",
		Role: "document",
		Name: "Kaji Dashboard — Workspace Overview",
	}
	var refs []refEntry
	refID := 0
	for g := 0; g < groups; g++ {
		sec := snapshotNode{
			Kind:       "role",
			Role:       "region",
			Name:       fmt.Sprintf("Section %d", g+1),
			Attributes: []string{"expanded=true"},
		}
		for c := 0; c < childrenPerGroup; c++ {
			refID++
			ref := fmt.Sprintf("@e%d", refID)
			btn := snapshotNode{
				Kind:       "role",
				Role:       "button",
				Name:       fmt.Sprintf("Action %d-%d", g+1, c+1),
				Attributes: []string{"pressed=false"},
				Ref:        ref,
				Children: []snapshotNode{
					{Kind: "text", Text: fmt.Sprintf("Click to open item %d in section %d", c+1, g+1)},
				},
			}
			sec.Children = append(sec.Children, snapshotNode{
				Kind:     "group",
				Children: []snapshotNode{btn},
			})
			refs = append(refs, refEntry{
				Ref: ref,
				Fingerprint: Fingerprint{
					Role:    "button",
					Name:    btn.Name,
					TagName: "button",
				},
			})
		}
		root.Children = append(root.Children, sec)
	}
	payload := map[string]any{
		"marker":    snapshotMarker,
		"url":       "http://localhost:3000/dashboard",
		"title":     "Kaji Dashboard",
		"root":      root,
		"refs":      refs,
		"truncated": false,
		"stats": map[string]int{
			"nodeCount":   1 + groups*(1+childrenPerGroup*3),
			"iframeCount": 0,
			"maxDepth":    5,
		},
	}
	b, _ := json.Marshal(payload)
	return string(b)
}

func makeNoisyPNG(b *testing.B, w, h int, seed uint32) []byte {
	b.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		seed = seed*1664525 + 1013904223
		img.Pix[i] = uint8(seed >> 24)
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		b.Fatal(err)
	}
	return buf.Bytes()
}

func BenchmarkParseSnapshot(b *testing.B) {
	raw := makeBenchmarkSnapshotJSON(25, 8)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap, err := ParseSnapshot(raw)
		if err != nil || snap.RefCount == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkStitchPNG(b *testing.B) {
	segs := make([]Segment, 6)
	for i := range segs {
		segs[i] = Segment{
			PNG:     makeNoisyPNG(b, 320, 200, uint32(i+1)),
			OffsetY: float64(i * 200),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _, err := StitchPNG(segs, 200)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStitchPNGWithin(b *testing.B) {
	segs := make([]Segment, 8)
	for i := range segs {
		segs[i] = Segment{
			PNG:     makeNoisyPNG(b, 200, 150, uint32(i+11)),
			OffsetY: float64(i * 150),
		}
	}
	two, _, _, err := StitchPNG(segs[:2], 150)
	if err != nil {
		b.Fatal(err)
	}
	budget := len(two) + 128
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _, dropped, err := StitchPNGWithin(segs, 150, budget)
		if err != nil || !dropped {
			b.Fatalf("dropped=%v err=%v", dropped, err)
		}
	}
}

func BenchmarkCropPNGWithin(b *testing.B) {
	full := makeNoisyPNG(b, 160, 480, 99)
	budget := len(full) / 3
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _, cropped, err := CropPNGWithin(full, budget)
		if err != nil || !cropped {
			b.Fatalf("cropped=%v err=%v", cropped, err)
		}
	}
}

func TestStitchPNGNRGBAPath(t *testing.T) {
	makeAlphaPNG := func(w, h int, r, g, b, a uint8) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = r, g, b, a
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	segs := []Segment{
		{PNG: makeAlphaPNG(32, 16, 200, 40, 20, 128), OffsetY: 0},
		{PNG: makeAlphaPNG(32, 16, 20, 180, 220, 128), OffsetY: 16},
	}
	out, w, h, err := StitchPNG(segs, 16)
	if err != nil {
		t.Fatal(err)
	}
	if w != 32 || h != 32 {
		t.Fatalf("got %dx%d, want 32x32", w, h)
	}
	decoded, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	top, ok := decoded.(*image.NRGBA)
	if !ok {
		t.Fatalf("expected *image.NRGBA, got %T", decoded)
	}
	if got := top.NRGBAAt(0, 0); got.R != 200 || got.G != 40 || got.B != 20 || got.A != 128 {
		t.Fatalf("top pixel mismatch: %+v", got)
	}
	if got := top.NRGBAAt(0, 20); got.R != 20 || got.G != 180 || got.B != 220 || got.A != 128 {
		t.Fatalf("bottom pixel mismatch: %+v", got)
	}
}

func TestStitchPNGWithinNRGBAPath(t *testing.T) {
	makeAlphaPNG := func(w, h int, seed uint32) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for i := range img.Pix {
			seed = seed*1664525 + 1013904223
			img.Pix[i] = uint8(seed >> 24)
			if i%4 == 3 {
				img.Pix[i] = 180
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	segs := make([]Segment, 4)
	for i := range segs {
		segs[i] = Segment{PNG: makeAlphaPNG(64, 48, uint32(i+1)), OffsetY: float64(i * 48)}
	}
	two, _, _, err := StitchPNG(segs[:2], 48)
	if err != nil {
		t.Fatal(err)
	}
	out, w, h, dropped, err := StitchPNGWithin(segs, 48, len(two)+256)
	if err != nil || !dropped || w != 64 || h != 96 {
		t.Fatalf("got w=%d h=%d dropped=%v err=%v", w, h, dropped, err)
	}
	decoded, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded.(*image.NRGBA); !ok {
		t.Fatalf("expected *image.NRGBA, got %T", decoded)
	}
}

func BenchmarkMarkdownPart(b *testing.B) {
	line := string(bytes.Repeat([]byte("語"), 99)) + "\n"
	md := string(bytes.Repeat([]byte(line), 1000))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		part, length, next := MarkdownPart(md, 0)
		if length != 100_000 || next == 0 || len(part) == 0 {
			b.Fatalf("unexpected part=%d length=%d next=%d", len(part), length, next)
		}
	}
}

func BenchmarkParseDialogs(b *testing.B) {
	raw := `[{"type":"alert","message":"Saved successfully","action":"accepted","timestamp":1767000000000},{"type":"confirm","message":"Delete item 42?","action":"dismissed","timestamp":1767000001000},{"type":"prompt","message":"Enter new name","action":"accepted","defaultValue":"untitled","timestamp":1767000002000}]`
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := ParseDialogs(raw)
		if len(got) != 3 {
			b.Fatalf("got %d dialogs, want 3", len(got))
		}
	}
}

func BenchmarkAnswerDialogScript(b *testing.B) {
	b.ReportAllocs()
	var sink string
	for range b.N {
		sink = AnswerDialogScript(true, `confirm "hello world" value`)
	}
	if sink == "" {
		b.Fatal("empty")
	}
}

func BenchmarkRefStoreResolveExpression(b *testing.B) {
	var store RefStore
	store.Set("tab-1", map[string]Fingerprint{
		"@e12": {
			Role:      "button",
			Name:      `Save "Changes" & Continue`,
			TagName:   "button",
			Type:      "submit",
			AriaLabel: "Save changes",
		},
	})
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		expr, ok := store.ResolveExpression("tab-1", "@e12")
		if !ok {
			b.Fatal("missing ref")
		}
		sink = expr
	}
	if sink == "" {
		b.Fatal("empty")
	}
}

func BenchmarkFillScript(b *testing.B) {
	resolveExpr := `(() => window.__KAJI_BROWSER_AUTOMATION__.resolve("@e12", {}).element)()`
	b.ReportAllocs()
	var sink string
	for range b.N {
		sink = FillScript(resolveExpr, `hello "world" & test`)
	}
	if sink == "" {
		b.Fatal("empty")
	}
}

func BenchmarkParseDialogsEmpty(b *testing.B) {
	b.ReportAllocs()
	for range b.N {
		if got := ParseDialogs("[]"); len(got) != 0 {
			b.Fatalf("got %d dialogs", len(got))
		}
	}
}

func TestSnapshotParseStringEdgeCases(t *testing.T) {
	// Verify JSON string edge cases (escapes, UTF-8, invalid control chars) through ParseSnapshot.
	for _, raw := range []string{
		`{"marker":"__KAJI_ARIA_SNAPSHOT__","title":"bad` + "\x1f" + `ctrl"}`,
	} {
		if _, err := ParseSnapshot(raw); err == nil {
			t.Fatalf("expected error for control byte in %q", raw)
		}
	}
	for raw, want := range map[string]string{
		`"hello \"world\""`:            `hello "world"`,
		`"line1\nline2\t\\end"`:        "line1\nline2\t\\end",
		`"abcdefgh\"ijklmno\\pqrstuv"`: "abcdefgh\"ijklmno\\pqrstuv",
		`"日本語テスト — Kaji"`:              "日本語テスト — Kaji",
	} {
		doc := `{"marker":"__KAJI_ARIA_SNAPSHOT__","title":` + raw + `,"root":{"kind":"role","role":"document","name":` + raw + `}}`
		snap, err := ParseSnapshot(doc)
		if err != nil || snap.Title != want {
			t.Fatalf("ParseSnapshot(%s) = (%q, %v), want %q", raw, snap.Title, err, want)
		}
	}
	if _, err := ParseSnapshot(`{"marker":"__KAJI_ARIA_SNAPSHOT__"} trailing`); err == nil {
		t.Fatal("expected error for trailing JSON garbage in ParseSnapshot")
	}
}

func BenchmarkScriptBuilders(b *testing.B) {
	resolveExpr := `(() => window.__KAJI_BROWSER_AUTOMATION__.resolve("@e12", {}).element)()`
	mods := []string{"Alt", "Shift"}
	b.ReportAllocs()
	var sink int
	for range b.N {
		sink += len(ActionabilityScript(resolveExpr, true, 5000))
		sink += len(SyntheticClickScript(resolveExpr, 120.5, 240.25, "left", false, mods))
		sink += len(HoverScript(resolveExpr, 120.5, 240.25))
		sink += len(ScrollScript(resolveExpr, 0, 320))
		sink += len(ReadScript(resolveExpr, false))
	}
	if sink == 0 {
		b.Fatal("empty")
	}
}
