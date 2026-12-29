//go:build !js

package toolcmd

import (
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestVideoTime(t *testing.T) {
	for in, want := range map[string]time.Duration{"83.5": 83500 * time.Millisecond, "1:23": 83 * time.Second, "1:02:03.5": 3723500 * time.Millisecond, "0": 0, "600": 10 * time.Minute} {
		if got, err := videoTime(in); err != nil || got != want {
			t.Errorf("videoTime(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "x", "-3", "1:75", "1:2:3:4", "NaN", "inf", "1:-2"} {
		if got, err := videoTime(in); err == nil {
			t.Errorf("videoTime(%q) = %v, want an error", in, got)
		}
	}
	if got := clock(3723 * time.Second); got != "1:02:03" {
		t.Errorf("clock = %s", got)
	}
}

func TestSpreadStaysInsideTheSpan(t *testing.T) {
	if got, want := spread(10*time.Second, 20*time.Second, 2), []time.Duration{12500 * time.Millisecond, 17500 * time.Millisecond}; !slices.Equal(got, want) {
		t.Errorf("two pictures at %v, want %v", got, want)
	}
	if got := spread(0, 2*time.Second, 32); len(got) != 4 {
		t.Errorf("%d pictures of two seconds, want 4", len(got))
	}
	if got := spread(0, 0, 32); !slices.Equal(got, []time.Duration{0}) {
		t.Errorf("pictures without a length at %v", got)
	}
	if got := spread(0, time.Minute, 0); got != nil {
		t.Errorf("no pictures asked for, got %v", got)
	}
}

// voice is a sound of that many tenths of a second: loud ones and quiet ones.
func voice(loud bool, tenths int) []int16 {
	out := make([]int16, tenths*soundStep)
	for i := range out {
		if loud {
			out[i] = int16(4000 - i%2*8000)
		}
	}
	return out
}

func TestCutterEndsLinesAtPauses(t *testing.T) {
	type line struct {
		at     time.Duration
		tenths int
	}
	cut := func(sounds ...[]int16) []line {
		var got []line
		c := cutter{from: time.Minute, emit: func(at time.Duration, samples []int16) error {
			got = append(got, line{at, len(samples) / soundStep})
			return nil
		}}
		// The pieces come in lengths of their own, as a decoder gives them.
		for part := range slices.Chunk(slices.Concat(sounds...), 1234) {
			if err := c.add(part); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.finish(); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := cut(voice(false, 300)); got != nil {
		t.Errorf("silence gave %v", got)
	}
	got := cut(voice(false, 30), voice(true, 50), voice(false, 20), voice(true, 20))
	if len(got) != 2 || got[0].at < time.Minute+2*time.Second || got[0].at > time.Minute+3*time.Second || got[1].at < time.Minute+9*time.Second || got[1].at > time.Minute+10*time.Second {
		t.Errorf("two sentences gave %v", got)
	}
	// Without a pause a line ends at the quietest place before the longest one, and nothing is lost.
	got = cut(voice(true, 260), voice(false, 1), voice(true, 339))
	total := 0
	for _, l := range got {
		total += l.tenths
		if l.tenths > longestLine {
			t.Errorf("a line of %d tenths of a second", l.tenths)
		}
	}
	if total != 600 || got[0].tenths != 260 {
		t.Errorf("a long speech gave %v", got)
	}
}

func TestSheetPutsPicturesInRowsOfFour(t *testing.T) {
	red := image.NewUniform(color.RGBA{R: 255, A: 255})
	cells := make([]cell, 6)
	for i := range cells {
		img := image.NewRGBA(image.Rect(0, 0, 200, 100))
		for y := range 100 {
			for x := range 200 {
				img.Set(x, y, red.C)
			}
		}
		cells[i] = cell{img: img, at: time.Duration(i) * time.Minute}
	}
	out := sheet(cells)
	if got := out.Bounds().Size(); got != image.Pt(800, 200) {
		t.Fatalf("the sheet is %v", got)
	}
	if r, g, _, _ := out.At(390, 190).RGBA(); r>>8 != 255 || g != 0 {
		t.Error("the sixth picture is missing")
	}
	if r, _, _, _ := out.At(500, 190).RGBA(); r != 0 {
		t.Error("an empty place is not black")
	}
	if r, _, _, _ := out.At(2, 102).RGBA(); r>>8 == 255 {
		t.Error("the time has no dark ground")
	}
}

// testClip makes a video of 20 seconds, red up to the middle and blue from there, with a tone from 5 to 10 seconds.
func testClip(t *testing.T) string {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg to make a video with")
	}
	path := filepath.Join(t.TempDir(), "a clip: 100%.mp4")
	cmd := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "color=red:s=640x360:r=10:d=10", "-f", "lavfi", "-i", "color=blue:s=640x360:r=10:d=10",
		"-f", "lavfi", "-i", "sine=440:d=20:r=44100", "-filter_complex", "[0][1]concat[v];[2]volume='between(t,5,10)':eval=frame[a]", "-map", "[v]", "-map", "[a]", "-pix_fmt", "yuv420p", "file:"+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return path
}

func isRed(img image.Image, x, y int) bool {
	r, _, b, _ := img.At(x, y).RGBA()
	return r > 2*b
}

func checkFootage(t *testing.T, f *footage) {
	t.Helper()
	if f.length.Round(time.Second) != 20*time.Second || f.width != 640 || f.height != 360 {
		t.Errorf("the video is %v long and %dx%d", f.length, f.width, f.height)
	}
	for at, red := range map[time.Duration]bool{0: true, 9 * time.Second: true, 11 * time.Second: false, f.length: false} {
		img, _, err := f.picture(t.Context(), at, 320)
		if err != nil {
			t.Fatalf("at %v: %v", at, err)
		}
		if size := img.Bounds().Size(); size != image.Pt(320, 180) || isRed(img, 160, 90) != red {
			t.Errorf("at %v: %v, red %v", at, size, isRed(img, 160, 90))
		}
	}
	var heard []int16
	if err := f.sound(t.Context(), 4*time.Second, 3*time.Second, func(s []int16) error { heard = append(heard, s...); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(heard) < 29*soundStep || len(heard) > 31*soundStep || loudest(heard[:8*soundStep]) >= quietPeak || loudest(heard[12*soundStep:]) < quietPeak {
		t.Errorf("%d samples, peaks %d and %d", len(heard), loudest(heard[:8*soundStep]), loudest(heard[12*soundStep:]))
	}
}

func TestFFmpegReadsAVideo(t *testing.T) {
	path := testClip(t)
	f, err := openFootage(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.close()
	checkFootage(t, f)
}

func TestLibrariesReadAVideo(t *testing.T) {
	path := testClip(t)
	f, err := openWithLibraries(path)
	if err != nil {
		t.Skip(err)
	}
	defer f.close()
	checkFootage(t, f)
}

func TestReadVideoWritesPictures(t *testing.T) {
	path := testClip(t)
	out := filepath.Join(t.TempDir(), "pictures")
	r, err := readVideo(t.Context(), path, videoOptions{pictures: 20, at: []string{"0:15"}, out: out, noTranscript: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"sheet-01.jpg", "sheet-02.jpg", "at-15s.jpg"}
	if len(r.Pictures) != len(want) {
		t.Fatalf("pictures = %+v", r.Pictures)
	}
	sizes := []image.Point{{X: 4 * 480, Y: 4 * 270}, {X: 4 * 480, Y: 270}, {X: 640, Y: 360}}
	for i, p := range r.Pictures {
		file, err := os.Open(p.Path)
		if err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(file)
		_ = file.Close()
		if err != nil || p.Path != filepath.Join(out, want[i]) || img.Bounds().Size() != sizes[i] {
			t.Errorf("%s: %v, %v", p.Path, err, img.Bounds())
		}
	}
	if last := r.Pictures[1]; last.From != 16.5 || last.To != 19.5 {
		t.Errorf("the second sheet is from %v to %v", last.From, last.To)
	}
}

func TestReadVideoRefusesWhatItCannotRead(t *testing.T) {
	text := filepath.Join(t.TempDir(), "notes.mp4")
	if err := os.WriteFile(text, []byte("not a video"), 0o600); err != nil {
		t.Fatal(err)
	}
	for want, o := range map[string]videoOptions{
		"--pictures takes 0 to 64":  {pictures: 65},
		"--at takes up to 12 times": {at: make([]string, 13)},
		"later than --from":         {from: "10", to: "5"},
		"is not a time":             {at: []string{"soon"}},
		"notes.mp4":                 {},
	} {
		if _, err := readVideo(context.Background(), text, o); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", o, err, want)
		}
	}
}
