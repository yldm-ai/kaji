//go:build !js

package toolcmd

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
)

// openFootage opens a file with the ffmpeg of this computer, or else with the libraries of the Kaji app.
func openFootage(ctx context.Context, path string) (*footage, error) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err == nil {
		var ffprobe string
		if ffprobe, err = exec.LookPath("ffprobe"); err == nil {
			return openWithFFmpeg(ctx, ffmpeg, ffprobe, path)
		}
	}
	return openWithLibraries(path)
}

// localOnly keeps a file that is a playlist from fetching what it names from the network.
var localOnly = []string{"-v", "error", "-protocol_whitelist", "file"}

func openWithFFmpeg(ctx context.Context, ffmpeg, ffprobe, path string) (*footage, error) {
	in := "file:" + path
	out, err := runMedia(ctx, ffprobe, append(localOnly, "-show_entries", "format=duration:stream=codec_type,width,height:stream_disposition=attached_pic:stream_side_data=rotation", "-of", "json", in)...)
	if err != nil {
		return nil, err
	}
	var about struct {
		Format  struct{ Duration string }
		Streams []struct {
			CodecType     string `json:"codec_type"`
			Width, Height int
			Disposition   struct {
				AttachedPic int `json:"attached_pic"`
			}
			SideDataList []struct{ Rotation float64 } `json:"side_data_list"`
		}
	}
	if err := jsonv2.Unmarshal(out, &about, jsonv1.DefaultOptionsV1()); err != nil {
		return nil, fmt.Errorf("ffprobe: %w", err)
	}
	f := &footage{close: func() {}}
	if s, err := strconv.ParseFloat(about.Format.Duration, 64); err == nil && s > 0 {
		f.length = time.Duration(s * float64(time.Second))
	}
	for _, s := range about.Streams {
		switch {
		case s.CodecType == "audio" && f.sound == nil:
			f.sound = func(ctx context.Context, from, length time.Duration, out func([]int16) error) error {
				return ffmpegSound(ctx, ffmpeg, in, from, length, out)
			}
		// A song's cover is a video track of one picture.
		case s.CodecType == "video" && s.Disposition.AttachedPic == 0 && f.picture == nil:
			f.width, f.height = s.Width, s.Height
			for _, d := range s.SideDataList {
				if int(d.Rotation)%180 != 0 {
					f.width, f.height = s.Height, s.Width
				}
			}
			f.picture = func(ctx context.Context, at time.Duration, width int) (image.Image, time.Duration, error) {
				return ffmpegPicture(ctx, ffmpeg, in, at, f.length, width)
			}
		}
	}
	if f.sound == nil && f.picture == nil {
		return nil, fmt.Errorf("%s has neither pictures nor sound", path)
	}
	return f, nil
}

// ffmpegPicture reads one picture, no longer on either side than side. After the last one there is none, so near the end an earlier time is tried.
func ffmpegPicture(ctx context.Context, ffmpeg, in string, at, length time.Duration, side int) (image.Image, time.Duration, error) {
	for _, back := range []time.Duration{0, time.Second, 5 * time.Second} {
		t := max(0, at-back)
		if back > 0 && length > 0 && at < length-10*time.Second {
			break
		}
		args := append([]string{"-nostdin"}, localOnly...)
		args = append(args, "-ss", seconds(t), "-i", in, "-map", "0:V:0", "-frames:v", "1",
			"-vf", fmt.Sprintf("scale=w='min(%d,iw)':h='min(%d,ih)':force_original_aspect_ratio=decrease", side, side), "-f", "image2pipe", "-c:v", "png", "pipe:1")
		out, err := runMedia(ctx, ffmpeg, args...)
		if err != nil {
			return nil, 0, err
		}
		if len(out) > 0 {
			img, err := png.Decode(bytes.NewReader(out))
			return img, t, err
		}
	}
	return nil, 0, errors.New("there is none")
}

func ffmpegSound(ctx context.Context, ffmpeg, in string, from, length time.Duration, out func([]int16) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	args := append([]string{"-nostdin"}, localOnly...)
	cmd := exec.CommandContext(ctx, ffmpeg, append(args, "-ss", seconds(from), "-t", seconds(length), "-i", in, "-map", "0:a:0", "-ac", "1", "-ar", strconv.Itoa(soundRate), "-f", "s16le", "pipe:1")...)
	var said bytes.Buffer
	cmd.Stderr = &said
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	raw, samples := make([]byte, 2*soundRate), make([]int16, soundRate)
	for {
		n, readErr := io.ReadFull(pipe, raw)
		for i := range n / 2 {
			samples[i] = int16(binary.LittleEndian.Uint16(raw[2*i:]))
		}
		if err := out(samples[:n/2]); err != nil {
			cancel()
			_ = cmd.Wait()
			return err
		}
		if readErr != nil {
			break
		}
	}
	if err := cmd.Wait(); err != nil {
		return mediaError(ffmpeg, err, said.String())
	}
	return nil
}

// runMedia runs one of ffmpeg's programs for something short and returns what it printed.
func runMedia(ctx context.Context, program string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	var out, said bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &said
	if err := cmd.Run(); err != nil {
		return nil, mediaError(program, err, said.String())
	}
	return out.Bytes(), nil
}

// mediaError is the last thing the program said, which names the fault best.
func mediaError(program string, err error, said string) error {
	lines := strings.Split(strings.TrimSpace(said), "\n")
	return fmt.Errorf("%s: %s", program, cmp.Or(strings.TrimSpace(lines[len(lines)-1]), err.Error()))
}

func seconds(d time.Duration) string { return strconv.FormatFloat(d.Seconds(), 'f', 3, 64) }
