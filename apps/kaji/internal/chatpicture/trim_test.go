package chatpicture

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
)

func TestTrimCutsTheEmptyRest(t *testing.T) {
	background, bubble := color.NRGBA{R: 16, G: 17, B: 20, A: 255}, color.NRGBA{R: 90, G: 90, B: 200, A: 255}
	picture := func(width, height int, message image.Rectangle) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, width, height))
		draw.Draw(img, img.Bounds(), image.NewUniform(background), image.Point{}, draw.Src)
		draw.Draw(img, message, image.NewUniform(bubble), image.Point{}, draw.Src)
		var out bytes.Buffer
		if err := png.Encode(&out, img); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	for _, c := range []struct {
		name          string
		width, height int
		message       image.Rectangle
		want          int
	}{
		{"short conversation", 300, 280, image.Rect(100, 24, 276, 90), 114},
		{"fills the view", 300, 280, image.Rect(100, 24, 276, 256), 280},
		{"longer than the view", 300, 700, image.Rect(100, 24, 276, 676), 700},
		{"nothing on it", 300, 280, image.Rectangle{}, 280},
	} {
		got, err := png.Decode(bytes.NewReader(Trim(picture(c.width, c.height, c.message))))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if b := got.Bounds(); b.Dx() != c.width || b.Dy() != c.want {
			t.Errorf("%s: %dx%d, want %dx%d", c.name, b.Dx(), b.Dy(), c.width, c.want)
		}
		if y := c.message.Max.Y - 1; y > 0 && got.At(150, y) != color.Color(bubble) && color.NRGBAModel.Convert(got.At(150, y)) != color.Color(bubble) {
			t.Errorf("%s: the message's last row is %v", c.name, got.At(150, y))
		}
	}
	if got := Trim([]byte("no picture")); string(got) != "no picture" {
		t.Errorf("no picture became %q", got)
	}
}
