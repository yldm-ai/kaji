//go:build (darwin && !ios) || (linux && !android) || windows

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/nsgo-dev/nsgo-media/mediafile"
	"golang.org/x/image/draw"
)

// largestSound bounds a file with sound alone, whose length the libraries do not say before they have decoded all of it into memory.
const largestSound = 64 << 20

// openWithLibraries reads the file with the FFmpeg libraries that come with the Kaji app, or those of the system when they are of the same version.
func openWithLibraries(path string) (*footage, error) {
	useAppLibraries()
	if _, err := mediafile.Encoders(mediafile.H264); err != nil {
		return nil, fmt.Errorf("this computer has nothing to read %s with: install ffmpeg (macOS: brew install ffmpeg, Debian and Ubuntu: apt install ffmpeg) or the Kaji app, whose libraries read it too", filepath.Base(path))
	}
	f := &footage{close: func() {}}
	r, err := mediafile.OpenVideo(path, mediafile.ReadConfig{MaxWidth: pictureWidth})
	if err == nil {
		info := r.Info()
		f.length, f.width, f.height, f.close = info.Duration, info.Width, info.Height, func() { _ = r.Close() }
		f.picture = func(ctx context.Context, at time.Duration, side int) (image.Image, time.Duration, error) {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			img, shown, err := r.Frame(at)
			if err != nil {
				return nil, 0, err
			}
			return fitted(img, side), shown, nil
		}
	}
	st, statErr := os.Stat(path)
	if statErr != nil {
		return nil, statErr
	}
	f.sound = func(ctx context.Context, from, length time.Duration, out func([]int16) error) error {
		if f.length > longestSound || f.length == 0 && st.Size() > largestSound {
			return errors.New("the recording is too long to read without ffmpeg: install it, or cut the recording into parts")
		}
		samples, err := mediafile.DecodeAudio(path, soundRate, 1)
		if err != nil {
			return err
		}
		begin := min(int(from.Seconds()*soundRate), len(samples))
		samples = samples[begin:min(begin+int(length.Seconds()*soundRate), len(samples))]
		part := make([]int16, 0, soundRate)
		for len(samples) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			n := min(soundRate, len(samples))
			part = part[:0]
			for _, s := range samples[:n] {
				part = append(part, int16(max(-1, min(1, s))*32767))
			}
			if err := out(part); err != nil {
				return err
			}
			samples = samples[n:]
		}
		return nil
	}
	return f, nil
}

// useAppLibraries names the folder of the installed app to nsgo-media, which looks beside this program by itself. Each version of the daemon runs from a folder of its own.
func useAppLibraries() {
	const variable = "NSGO_MEDIA_FFMPEG"
	if os.Getenv(variable) != "" {
		return
	}
	dirs := []string{"/opt/kaji"}
	if runtime.GOOS == "darwin" {
		home, _ := os.UserHomeDir()
		dirs = []string{"/Applications/Kaji.app/Contents/Frameworks", filepath.Join(home, "Applications/Kaji.app/Contents/Frameworks")}
	}
	for _, dir := range dirs {
		if found, _ := filepath.Glob(filepath.Join(dir, "libavformat*")); len(found) > 0 {
			_ = os.Setenv(variable, dir)
			return
		}
	}
}

// fitted scales img down until neither side is longer than side.
func fitted(img image.Image, side int) image.Image {
	size := img.Bounds().Size()
	if size.X <= side && size.Y <= side {
		return img
	}
	scale := min(float64(side)/float64(size.X), float64(side)/float64(size.Y))
	out := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(size.X)*scale)), max(1, int(float64(size.Y)*scale))))
	draw.CatmullRom.Scale(out, out.Bounds(), img, img.Bounds(), draw.Src, nil)
	return out
}
