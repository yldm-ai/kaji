//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
)

const (
	// mostPictures bounds the pictures of an overview, and mostAt those at times of the caller's choice. A model reads four sheets of sixteen at once.
	mostPictures, mostAt = 64, 12
	// longestSound is how much of a recording one run transcribes; more of it takes another run with --from.
	longestSound = 2 * time.Hour
	// videoWait bounds one run, most of which is the speech engine's.
	videoWait = 90 * time.Minute
	// pictureWidth is the widest a picture of --at gets: enough to read a screen, and no wider than models see.
	pictureWidth = 1600
)

// footage is a video or a recording that is open for reading.
type footage struct {
	// length is 0 when the file does not say it.
	length        time.Duration
	width, height int
	// picture returns what shows at a time, no wider than width, and when it began to show. It is nil without a video track.
	picture func(ctx context.Context, at time.Duration, width int) (image.Image, time.Duration, error)
	// sound gives the sound of a span to out as 16 kHz mono, piece by piece. It is nil without a sound track.
	sound func(ctx context.Context, from, length time.Duration, out func([]int16) error) error
	close func()
}

// videoReport is what kaji video prints.
type videoReport struct {
	Path            string         `json:"path"`
	Seconds         float64        `json:"seconds,omitempty"`
	Width           int            `json:"width,omitempty"`
	Height          int            `json:"height,omitempty"`
	Directory       string         `json:"directory,omitempty"`
	Pictures        []videoPicture `json:"pictures"`
	Transcript      []videoLine    `json:"transcript"`
	Engine          string         `json:"engine,omitempty"`
	TranscriptError string         `json:"transcriptError,omitempty"`
	// More is where the transcript stopped because a run reads no more at once.
	More float64 `json:"more,omitempty"`
}

// videoPicture is a file with one picture, or a sheet of several with their times on them.
type videoPicture struct {
	Path string  `json:"path"`
	From float64 `json:"from"`
	To   float64 `json:"to"`
}

// videoLine is what was said from a time on.
type videoLine struct {
	At   float64 `json:"at"`
	Text string  `json:"text"`
}

type videoOptions struct {
	from, to, language, out string
	at                      []string
	pictures                int
	noTranscript            bool
}

// NewVideoCmd reads a video for an agent, which sees pictures and text only.
func NewVideoCmd() *cobra.Command {
	var o videoOptions
	cmd := &cobra.Command{
		Use:   "video <file>",
		Short: "Read a video or a recording: what is said and when, and pictures of it",
		Long: `Read a video or a recording: what is said and when, and pictures of it.

The pictures lie on sheets of sixteen with the time on each. --at writes single ones large enough to read a screen or code. All of them go to a new temporary folder, or to the one of --out.

The speech engine that the daemon has for dictation writes the transcript. An API key in the environment alone does not count as one, so nothing leaves the computer unless a service is set up for speech ('kaji speech status').

An ffmpeg on this computer reads the file, or else the libraries of the Kaji app.`,
		Example: `  kaji video talk.mp4
  kaji video talk.mp4 --at 83.5,12:40 --pictures 0 --no-transcript
  kaji video meeting.m4a --from 2:00:00`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), videoWait)
			defer cancel()
			report, err := readVideo(ctx, args[0], o)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(report, func() { printVideo(report, !o.noTranscript) })
			return nil
		},
	}
	cmd.Flags().IntVar(&o.pictures, "pictures", 32, "How many pictures to spread over the video, up to "+strconv.Itoa(mostPictures)+"; 0 for none")
	cmd.Flags().StringSliceVar(&o.at, "at", nil, "Times of large single pictures, as seconds or 1:23, up to "+strconv.Itoa(mostAt))
	cmd.Flags().StringVar(&o.from, "from", "", "Read from this time on")
	cmd.Flags().StringVar(&o.to, "to", "", "Read up to this time")
	cmd.Flags().BoolVar(&o.noTranscript, "no-transcript", false, "Leave out what is said")
	cmd.Flags().StringVar(&o.language, "language", "", "Spoken language (BCP 47), empty for the configured default")
	cmd.Flags().StringVar(&o.out, "out", "", "Folder for the pictures")
	return cmd
}

func readVideo(ctx context.Context, path string, o videoOptions) (*videoReport, error) {
	if o.pictures < 0 || o.pictures > mostPictures {
		return nil, fmt.Errorf("--pictures takes 0 to %d", mostPictures)
	}
	if len(o.at) > mostAt {
		return nil, fmt.Errorf("--at takes up to %d times", mostAt)
	}
	from, to, err := videoSpan(o)
	if err != nil {
		return nil, err
	}
	at := make([]time.Duration, len(o.at))
	for i, s := range o.at {
		if at[i], err = videoTime(s); err != nil {
			return nil, err
		}
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(path); err != nil {
		return nil, err
	} else if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", path)
	}
	f, err := openFootage(ctx, path)
	if err != nil {
		return nil, err
	}
	defer f.close()
	report := &videoReport{Path: path, Seconds: f.length.Seconds(), Width: f.width, Height: f.height, Pictures: []videoPicture{}, Transcript: []videoLine{}}
	if f.length > 0 {
		if from >= f.length {
			return nil, fmt.Errorf("the recording is only %s long", clock(f.length))
		}
		if to == 0 || to > f.length {
			to = f.length
		}
	}
	if f.picture == nil && len(at) > 0 {
		return nil, fmt.Errorf("%s has no pictures", path)
	}
	if f.picture != nil && (o.pictures > 0 || len(at) > 0) {
		if err := takePictures(ctx, f, report, o, from, to, at); err != nil {
			return nil, err
		}
	}
	switch {
	case o.noTranscript:
	case f.sound == nil:
		report.TranscriptError = "the file has no sound"
	default:
		if err := transcribeFootage(ctx, f, report, o.language, from, to); err != nil {
			report.TranscriptError = err.Error()
		}
	}
	return report, nil
}

// videoSpan reads --from and --to. An end of 0 is that of the file.
func videoSpan(o videoOptions) (from, to time.Duration, err error) {
	if o.from != "" {
		if from, err = videoTime(o.from); err != nil {
			return 0, 0, err
		}
	}
	if o.to != "" {
		if to, err = videoTime(o.to); err != nil {
			return 0, 0, err
		}
		if to <= from {
			return 0, 0, errors.New("--to has to be later than --from")
		}
	}
	return from, to, nil
}

// videoTime reads seconds, such as 83.5, or a time such as 1:23 or 1:02:03.5.
func videoTime(s string) (time.Duration, error) {
	total := 0.0
	parts := strings.Split(strings.TrimSpace(s), ":")
	for i, p := range parts {
		n, err := strconv.ParseFloat(p, 64)
		if err != nil || !(n >= 0 && n < 1e6) || len(parts) > 3 || i > 0 && n >= 60 {
			return 0, fmt.Errorf("%q is not a time; give seconds or 1:23", s)
		}
		total = total*60 + n
	}
	return time.Duration(total * float64(time.Second)), nil
}

// clock writes a time as 1:23 or 1:02:03.
func clock(d time.Duration) string {
	s := int(d / time.Second)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// takePictures writes the overview and the pictures of --at.
func takePictures(ctx context.Context, f *footage, report *videoReport, o videoOptions, from, to time.Duration, at []time.Duration) error {
	dir := o.out
	var err error
	if dir == "" {
		dir, err = os.MkdirTemp("", "kaji-video-")
	} else if dir, err = filepath.Abs(dir); err == nil {
		err = os.MkdirAll(dir, 0o755)
	}
	if err != nil {
		return err
	}
	report.Directory = dir
	var cells []cell
	for _, t := range spread(from, to, o.pictures) {
		img, shown, err := f.picture(ctx, t, cellSide)
		if err != nil {
			return fmt.Errorf("the picture at %s: %w", clock(t), err)
		}
		// A still, or a video of few pictures, would fill the sheets with the same one.
		if n := len(cells); n > 0 && cells[n-1].shown == shown {
			continue
		}
		cells = append(cells, cell{img: img, at: t, shown: shown})
	}
	for i := 0; i*perSheet < len(cells); i++ {
		part := cells[i*perSheet : min((i+1)*perSheet, len(cells))]
		p := videoPicture{Path: filepath.Join(dir, fmt.Sprintf("sheet-%02d.jpg", i+1)), From: part[0].at.Seconds(), To: part[len(part)-1].at.Seconds()}
		if err := writeJPEG(p.Path, sheet(part), 82); err != nil {
			return err
		}
		report.Pictures = append(report.Pictures, p)
	}
	for _, t := range at {
		if f.length > 0 && t > f.length {
			return fmt.Errorf("--at %s: the video is only %s long", clock(t), clock(f.length))
		}
		img, _, err := f.picture(ctx, t, pictureWidth)
		if err != nil {
			return fmt.Errorf("the picture at %s: %w", clock(t), err)
		}
		p := videoPicture{Path: filepath.Join(dir, "at-"+strconv.FormatFloat(t.Seconds(), 'f', -1, 64)+"s.jpg"), From: t.Seconds(), To: t.Seconds()}
		if err := writeJPEG(p.Path, img, 90); err != nil {
			return err
		}
		report.Pictures = append(report.Pictures, p)
	}
	return nil
}

// spread returns n times over a span, each in the middle of its part, and no two closer than half a second. Without an end there is only the start.
func spread(from, to time.Duration, n int) []time.Duration {
	if n <= 0 {
		return nil
	}
	if to <= from {
		return []time.Duration{from}
	}
	n = min(n, max(1, int((to-from)/(500*time.Millisecond))))
	step := (to - from) / time.Duration(n)
	out := make([]time.Duration, n)
	for i := range out {
		out[i] = from + step/2 + step*time.Duration(i)
	}
	return out
}

func writeJPEG(path string, img image.Image, quality int) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	return errors.Join(jpeg.Encode(f, img, &jpeg.Options{Quality: quality}), f.Close())
}

// transcribeFootage writes down what is said, pause by pause, with the engine of the daemon. What it has when that fails stays in the report.
func transcribeFootage(ctx context.Context, f *footage, report *videoReport, language string, from, to time.Duration) error {
	length := longestSound
	if to > 0 && to-from <= length {
		length = to - from
	}
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	cut := cutter{from: from, emit: func(at time.Duration, samples []int16) error {
		text, engine, err := transcribePart(ctx, cl, samples, language)
		if err != nil {
			return fmt.Errorf("at %s: %w", clock(at), err)
		}
		report.Engine = engine
		if text != "" {
			report.Transcript = append(report.Transcript, videoLine{At: at.Round(10 * time.Millisecond).Seconds(), Text: text})
		}
		return nil
	}}
	if err := f.sound(ctx, from, length, cut.add); err != nil {
		return err
	}
	if err := cut.finish(); err != nil {
		return err
	}
	if end := from + length; length == longestSound && (to == 0 || to > end) && cut.heard() >= length-time.Second {
		report.More = end.Seconds()
	}
	return nil
}

func printVideo(r *videoReport, listened bool) {
	about := []string{}
	if r.Seconds > 0 {
		about = append(about, clock(time.Duration(r.Seconds*float64(time.Second))))
	}
	if r.Width > 0 {
		about = append(about, fmt.Sprintf("%dx%d", r.Width, r.Height))
	}
	fmt.Printf("%s: %s\n", filepath.Base(r.Path), strings.Join(about, ", "))
	if len(r.Pictures) > 0 {
		fmt.Printf("\nPictures in %s\n", r.Directory)
	}
	for _, p := range r.Pictures {
		from, to := clock(time.Duration(p.From*float64(time.Second))), clock(time.Duration(p.To*float64(time.Second)))
		if p.From != p.To {
			from += " to " + to
		}
		fmt.Printf("  %s  %s\n", filepath.Base(p.Path), from)
	}
	if len(r.Transcript) > 0 {
		fmt.Printf("\nTranscript by %s\n", r.Engine)
	}
	for _, l := range r.Transcript {
		fmt.Printf("[%s] %s\n", clock(time.Duration(l.At*float64(time.Second))), l.Text)
	}
	switch {
	case r.TranscriptError != "" && len(r.Transcript) > 0:
		fmt.Printf("\nThe transcript ends early: %s\n", r.TranscriptError)
	case r.TranscriptError != "":
		fmt.Printf("\nNo transcript: %s\n", r.TranscriptError)
	case listened && len(r.Transcript) == 0:
		fmt.Println("\nNothing was said.")
	}
	if r.More > 0 {
		fmt.Printf("\nThe recording goes on. Read more with --from %s\n", clock(time.Duration(r.More*float64(time.Second))))
	}
}
