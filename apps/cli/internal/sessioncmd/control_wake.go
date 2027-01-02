//go:build !js

package sessioncmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/automation/eventhooks"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/syntax"
)

func newControlWakeCmd() *cobra.Command {
	var file, cursor string
	var every, again, timeout time.Duration
	cmd := &cobra.Command{
		Use:   "wake",
		Short: "Wait until an agent has to read the events of the control center, and say so once",
		Long:  "Wait until there is news for the agent that reads with kaji control follow --once and this cursor, print one line, and end. The line has no events, only the command that reads them: an agent works on a wake long after it came, and then gets what is new at that moment instead of what was new when it was woken. Until it has read, it is not woken again, so wakes never queue up. A session that waits for an answer and a pull request that got a merge conflict wake at once, everything else when it is as old as --every. Run it in a loop, or from a hook at an interval with --timeout, which ends it without a line when there is no reason to wake.",
		Example: "  kaji control wake --cursor ~/manager.cursor\n" +
			"  kaji control wake --cursor ~/manager.cursor --timeout 10s\n" +
			"  kaji control follow --once --cursor ~/manager.cursor   # what the agent runs when it was woken",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if every < 0 || again <= 0 || timeout < 0 {
				return errors.New("--every and --timeout cannot be negative, and --again has to be more than 0")
			}
			path, cursor, err := followedPaths(file, cursor)
			if err != nil {
				return err
			}
			if cursor, err = filepath.Abs(cursor); err != nil {
				return err
			}
			read, err := readCommand(path, cursor)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
			w := &waker{path: path, cursor: cursor, every: every, again: again}
			wake, err := w.wait(ctx)
			if err != nil || !wake {
				return err
			}
			cmdutil.PrintOutput(map[string]string{"type": "control.news", "read": read}, func() {
				fmt.Printf("Kaji has news. Read what is new now with: %s\n", read)
			})
			return nil
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "File of kaji control receive to watch instead of asking the control computer")
	cmd.Flags().StringVar(&cursor, "cursor", "", "Cursor file of the agent that is woken (default: as for kaji control follow)")
	cmd.Flags().DurationVar(&every, "every", 10*time.Minute, "How old news gets before it wakes, unless a session waits for an answer or a pull request has a conflict")
	cmd.Flags().DurationVar(&again, "again", time.Hour, "Wake again after this time when the agent did not read, in case the wake got lost")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "End without a line after this time (default: wait as long as it takes)")
	return cmd
}

// readCommand is what the agent runs to read its news, often in a shell without the PATH and KAJI_HOME of this one. It reads lines and not JSON: ten minutes of events are up to 700 KB of JSON, and the lines name the sessions and reasons too.
func readCommand(path, cursor string) (string, error) {
	// Started by name, it is found in PATH, which has the link that updates keep. os.Executable would name the build, which an update removes.
	kaji, err := exec.LookPath(os.Args[0])
	if err != nil {
		return "", err
	}
	if kaji, err = filepath.Abs(kaji); err != nil {
		return "", err
	}
	args := []string{kaji, "control", "follow", "--once", "--cursor", cursor}
	if path != "" {
		args = append(args, "--file", path)
	}
	if home := cmdutil.ChosenHome(); home != "" {
		if home, err = config.ResolveHomeDir(home); err != nil {
			return "", err
		}
		args = append(args, "--home", home)
	}
	for i, a := range args {
		q, err := syntax.Quote(a, syntax.LangPOSIX)
		if err != nil {
			return "", err
		}
		args[i] = q
	}
	return strings.Join(args, " "), nil
}

// waker tells once that the reader of cursor has news. It hands on no event and leaves the cursor alone: a cursor that moved is how it knows that the reader has read.
type waker struct {
	path, cursor string
	every, again time.Duration
}

// wakeMark is the content of the file beside the cursor that says that the reader was woken.
type wakeMark struct {
	At time.Time `json:"at"`
	// Cursor is the hash of the cursor file then. The wake is open for as long as that stays the same.
	Cursor string `json:"cursor"`
}

// wait returns true once the reader has to be woken, and false when ctx ended before.
func (w *waker) wait(ctx context.Context) (bool, error) {
	for {
		at, err := os.ReadFile(w.cursor)
		if errors.Is(err, fs.ErrNotExist) {
			// The reader never read. Its first read would begin with what happens after it, so it begins now.
			if err = followOnce(ctx, w.path, w.cursor, true, io.Discard, io.Discard); err == nil {
				at, err = os.ReadFile(w.cursor)
			}
		}
		if ctx.Err() != nil {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if wake, err := w.watch(ctx, at); wake || err != nil || ctx.Err() != nil {
			return wake, err
		}
	}
}

// watch is wait for as long as the cursor file has the content at.
func (w *waker) watch(ctx context.Context, at []byte) (bool, error) {
	var f *eventhooks.Follower
	var err error
	if w.path != "" {
		f, err = eventhooks.OpenPeek(w.path, w.cursor, nil)
	} else {
		var end func()
		f, end, err = openFeed(ctx, func(protocol.ControlEventsResponse, error) {}, func(feed *eventhooks.Feed) (*eventhooks.Follower, error) {
			return eventhooks.OpenPeek("", w.cursor, feed)
		})
		if err == nil {
			defer end()
		}
	}
	if err != nil {
		return false, err
	}
	if w.path != "" {
		defer f.Close()
	}
	tick := time.NewTicker(followPoll)
	defer tick.Stop()
	for {
		if b, err := os.ReadFile(w.cursor); err != nil || !bytes.Equal(b, at) {
			return false, nil
		}
		news, err := f.News()
		if err != nil {
			return false, err
		}
		if !news.Oldest.IsZero() && (news.Asks || news.Conflict || time.Since(news.Oldest) >= w.every) {
			if wake, err := w.mark(at); wake || err != nil {
				return wake, err
			}
		}
		select {
		case <-ctx.Done():
			return false, nil
		case <-tick.C:
		}
	}
}

// mark notes that the reader is woken, unless it was already or reads right now.
func (w *waker) mark(at []byte) (bool, error) {
	lock, err := config.LockFile(w.cursor+".lock", 0)
	if err != nil {
		return false, nil
	}
	defer lock.Release()
	if b, err := os.ReadFile(w.cursor); err != nil || !bytes.Equal(b, at) {
		return false, nil
	}
	sum := sha256.Sum256(at)
	next := wakeMark{At: time.Now().UTC(), Cursor: hex.EncodeToString(sum[:])}
	path := w.cursor + ".wake"
	var last wakeMark
	if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &last) == nil && last.Cursor == next.Cursor && time.Since(last.At) < w.again {
		return false, nil
	}
	b, err := json.Marshal(next)
	if err != nil {
		return false, err
	}
	return true, config.WriteFileAtomic(path, b, 0o600)
}
