//go:build !js

package providers

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var (
	red  = color.NRGBA{R: 220, A: 255}
	blue = color.NRGBA{B: 220, A: 255}
)

// halves is a w by h picture, its top half red and its bottom half blue; on its side the red half is the left one.
func halves(w, h int, onSide bool) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := red
			if !onSide && y >= h/2 || onSide && x >= w/2 {
				c = blue
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func pngPicture(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, halves(w, h, false)); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// phonePhoto is a w by h JPEG as a phone held upright writes it: the sensor's rows, on their side, and an EXIF note to turn them a quarter clockwise.
func phonePhoto(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, halves(w, h, true), nil); err != nil {
		t.Fatal(err)
	}
	exif := []byte("Exif\x00\x00MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")
	out := append([]byte{}, b.Bytes()[:2]...)
	out = append(out, 0xff, 0xe1)
	out = binary.BigEndian.AppendUint16(out, uint16(len(exif)+2))
	return append(append(out, exif...), b.Bytes()[2:]...)
}

// checkUpright reports a picture that is not w by h with its red half on top.
func checkUpright(t *testing.T, agent string, data []byte, w, h int) {
	t.Helper()
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Errorf("%s: %v", agent, err)
		return
	}
	if b := img.Bounds(); b.Dx() != w || b.Dy() != h {
		t.Errorf("%s gets %d by %d, want %d by %d", agent, b.Dx(), b.Dy(), w, h)
		return
	}
	for y, want := range map[int]string{h / 8: "red", h - h/8: "blue"} {
		r, _, b, _ := img.At(w-w/8, y).RGBA()
		if got := map[bool]string{true: "red", false: "blue"}[r > b]; got != want {
			t.Errorf("%s: the picture is %s at %d, want %s", agent, got, y, want)
		}
	}
}

func decode64(t *testing.T, s any) []byte {
	t.Helper()
	text, _ := s.(string)
	b, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestAgentsGetAnUploadedPhotoUpright sends a photo named the way the composer does, below the session's directory, through each agent's own request.
func TestAgentsGetAnUploadedPhotoUpright(t *testing.T) {
	t.Parallel()
	cwd := t.TempDir()
	rel := protocol.AttachmentUploadPath("photo.jpg")
	file := filepath.Join(cwd, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, phonePhoto(t, 2400, 1800), 0o600); err != nil {
		t.Fatal(err)
	}
	req := TurnRequest{Cwd: cwd, Attachments: []protocol.SessionAttachment{{Type: "image", Name: "photo.jpg", Path: rel, MimeType: "image/jpeg"}}}
	const w, h = 1500, 2000

	t.Run("kaji", func(t *testing.T) {
		t.Parallel()
		if p := kajiPrompt(cwd, "", req.Attachments); len(p.Images) != 1 {
			t.Errorf("kaji gets %d pictures and the text %q", len(p.Images), p.Text)
		} else {
			checkUpright(t, "kaji", decode64(t, p.Images[0].Data), w, h)
		}
	})
	t.Run("acp", func(t *testing.T) {
		t.Parallel()
		if blocks := buildACPPromptBlocks(req); len(blocks) != 1 || blocks[0]["type"] != "image" {
			t.Errorf("acp gets %v", blocks)
		} else {
			checkUpright(t, "acp", decode64(t, blocks[0]["data"]), w, h)
		}
	})
	t.Run("pi", func(t *testing.T) {
		t.Parallel()
		if _, images := buildPiPromptAndImages(cwd, "", req.Attachments); len(images) != 1 {
			t.Errorf("pi gets %d pictures", len(images))
		} else {
			checkUpright(t, "pi", decode64(t, images[0]["data"]), w, h)
		}
	})
	t.Run("muse", func(t *testing.T) {
		t.Parallel()
		if input := (&museTurn{req: req}).turnInput(t.Context(), "", req.Attachments, true); len(input) != 1 || input[0]["type"] != "image" {
			t.Errorf("muse gets %v", input)
		} else {
			checkUpright(t, "muse", decode64(t, input[0]["base64Data"]), w, h)
		}
	})
	t.Run("codex", func(t *testing.T) {
		t.Parallel()
		input, remove := codexTurnInput(req)
		if len(input) != 1 || input[0]["type"] != "localImage" {
			t.Fatalf("codex gets %v", input)
		}
		sent := input[0]["path"].(string)
		data, err := os.ReadFile(sent)
		if err != nil {
			t.Fatal(err)
		}
		checkUpright(t, "codex", data, w, h)
		remove()
		if _, err := os.Stat(sent); !os.IsNotExist(err) {
			t.Errorf("the turned copy is still there after the turn: %v", err)
		}
		if _, err := os.Stat(file); err != nil {
			t.Errorf("the attached file is gone: %v", err)
		}
	})
}

func TestReadyPicture(t *testing.T) {
	small := pngPicture(t, 40, 30)
	if p, err := readyPicture(small); err != nil || p.Data != nil || p.MimeType != "image/png" {
		t.Errorf("a small picture is written again: %v %s %d bytes", err, p.MimeType, len(p.Data))
	}
	wide, err := readyPicture(pngPicture(t, 3000, 1000))
	if err != nil || wide.MimeType != "image/png" {
		t.Fatalf("%v %s", err, wide.MimeType)
	}
	checkUpright(t, "wide", wide.Data, 2000, 666)
	if p, err := readyPicture([]byte("<svg/>")); err == nil {
		t.Errorf("a drawing without pixels is a %s", p.MimeType)
	}
	// A header that promises more pixels than a picture may have is not decoded.
	huge := bytes.Clone(small)
	binary.BigEndian.PutUint32(huge[16:], 1<<30)
	if _, err := readyPicture(huge); err == nil {
		t.Error("a picture of a billion columns is opened")
	}
}

// TestPicturesAreNamedByWhatTheyAre covers a file whose name says another format than its bytes, which models refuse.
func TestPicturesAreNamedByWhatTheyAre(t *testing.T) {
	a := protocol.SessionAttachment{Type: "image", Name: "a.jpg", MimeType: "image/jpeg", Data: base64.StdEncoding.EncodeToString(pngPicture(t, 4, 3))}
	if p, ok := openPictures("", a); !ok || p[0].MimeType != "image/png" {
		t.Errorf("got %v %v", p, ok)
	}
}

func TestPictureParts(t *testing.T) {
	for _, c := range []struct{ w, h, parts int }{
		{1920, 1080, 0},  // a screen
		{4032, 3024, 0},  // a photo
		{390, 2000, 0},   // long, but it goes whole without a loss
		{1280, 3000, 0},  // not long for its width
		{1280, 12000, 7}, // a whole page
		{3000, 1000, 2},  // on its side
		{800, 100_000, partsMax},
	} {
		parts := pictureParts(c.w, c.h)
		if len(parts) != c.parts {
			t.Errorf("%dx%d: %d parts, want %d", c.w, c.h, len(parts), c.parts)
			continue
		}
		for i, r := range parts {
			switch {
			case i == 0 && r.Min != (image.Point{}), i == len(parts)-1 && r.Max != image.Pt(c.w, c.h):
				t.Errorf("%dx%d: part %d is %v", c.w, c.h, i, r)
			case i > 0 && c.h > c.w && parts[i-1].Max.Y <= r.Min.Y, i > 0 && c.h <= c.w && parts[i-1].Max.X <= r.Min.X:
				t.Errorf("%dx%d: nothing of part %d is in part %d", c.w, c.h, i-1, i)
			}
		}
	}
}

// TestLongPicturesComeInParts covers a screenshot of a whole page, which used to reach a model as a strip 213 pixels wide.
func TestLongPicturesComeInParts(t *testing.T) {
	t.Parallel()
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "page.png"), pngPicture(t, 1280, 12000), 0o600); err != nil {
		t.Fatal(err)
	}
	page := protocol.SessionAttachment{Type: "image", Name: "page.png", Path: "page.png", MimeType: "image/png"}
	req := TurnRequest{Cwd: cwd, Prompt: "Look", Attachments: []protocol.SessionAttachment{page}}
	parts, ok := openPictures(cwd, page)
	if !ok || len(parts) != 7 {
		t.Fatalf("%d parts, %v", len(parts), ok)
	}
	for i, p := range parts {
		if cfg, format, err := image.DecodeConfig(bytes.NewReader(p.Data)); err != nil || format != "png" || cfg.Height != partLong || cfg.Width < 1000 {
			t.Errorf("part %d is a %s of %dx%d, %v", i, format, cfg.Width, cfg.Height, err)
		}
	}

	const note = "page.png is a long picture. It is shown as 7 pictures"
	t.Run("claude", func(t *testing.T) {
		t.Parallel()
		if blocks, _ := claudeContent(req).([]map[string]any); len(blocks) != 8 || !strings.Contains(blocks[7]["text"].(string), note) || !strings.Contains(blocks[7]["text"].(string), `path="page.png"`) {
			t.Errorf("claude gets %d blocks", len(blocks))
		}
	})
	t.Run("acp", func(t *testing.T) {
		t.Parallel()
		if blocks := buildACPPromptBlocks(req); len(blocks) != 9 || !strings.Contains(blocks[1]["text"].(string), note) {
			t.Errorf("acp gets %d blocks", len(blocks))
		}
	})
	t.Run("kaji", func(t *testing.T) {
		t.Parallel()
		if p := kajiPrompt(cwd, "Look", req.Attachments); len(p.Images) != 7 || !strings.Contains(p.Text, note) {
			t.Errorf("kaji gets %d pictures and %q", len(p.Images), p.Text)
		}
	})
	t.Run("pi", func(t *testing.T) {
		t.Parallel()
		if text, images := buildPiPromptAndImages(cwd, "Look", req.Attachments); len(images) != 7 || !strings.Contains(text, note) {
			t.Errorf("pi gets %d pictures and %q", len(images), text)
		}
	})
	t.Run("muse", func(t *testing.T) {
		t.Parallel()
		if input := (&museTurn{req: req}).turnInput(t.Context(), "Look", req.Attachments, false); len(input) != 8 || !strings.Contains(input[7]["text"].(string), note) {
			t.Errorf("muse gets %d parts", len(input))
		}
	})
	t.Run("codex", func(t *testing.T) {
		t.Parallel()
		input, remove := codexTurnInput(req)
		defer remove()
		if len(input) != 8 || !strings.Contains(input[0]["text"].(string), note) {
			t.Errorf("codex gets %d parts", len(input))
		}
	})
}

func TestFilesNoModelReadsStayFiles(t *testing.T) {
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "a photo.heic"), []byte("\x00\x00\x00\x18ftypheic"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := TurnRequest{Cwd: cwd, Prompt: "Look", Attachments: []protocol.SessionAttachment{{Type: "image", Name: "a photo.heic", Path: "a photo.heic", MimeType: "image/heic"}}}
	blocks := buildACPPromptBlocks(req)
	if len(blocks) != 2 || blocks[1]["type"] != "resource_link" {
		t.Fatalf("acp gets %v", blocks)
	}
	if uri := blocks[1]["uri"].(string); !strings.HasPrefix(uri, "file:///") || !strings.HasSuffix(uri, "/a%20photo.heic") {
		t.Errorf("the link is %s", uri)
	}
	if p := kajiPrompt(cwd, "Look", req.Attachments); len(p.Images) != 0 || !strings.Contains(p.Text, "a photo.heic") {
		t.Errorf("kaji gets %d pictures and %q", len(p.Images), p.Text)
	}
}

func TestClaudeContent(t *testing.T) {
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "shot.png"), pngPicture(t, 4, 3), 0o600); err != nil {
		t.Fatal(err)
	}
	inline := base64.StdEncoding.EncodeToString(pngPicture(t, 8, 6))
	shot := protocol.SessionAttachment{Type: "image", Name: "shot.png", Path: "shot.png", MimeType: "image/png", Data: inline}
	if text, ok := claudeContent(TurnRequest{Cwd: cwd, Prompt: "Look", Attachments: []protocol.SessionAttachment{shot}}).(string); !ok || !strings.Contains(text, `path="shot.png"`) {
		t.Errorf("a picture with a file is not named: %q", text)
	}
	picked := protocol.SessionAttachment{Type: "image", Name: "design-mode.png", MimeType: "image/png", Data: inline}
	blocks, _ := claudeContent(TurnRequest{Cwd: cwd, Prompt: "Look", Attachments: []protocol.SessionAttachment{picked}}).([]map[string]any)
	if len(blocks) != 2 || blocks[0]["type"] != "image" || blocks[1]["text"] != "Look" {
		t.Fatalf("a picture without a file goes as %v", blocks)
	}
	checkUpright(t, "claude", decode64(t, blocks[0]["source"].(map[string]any)["data"]), 8, 6)
}
