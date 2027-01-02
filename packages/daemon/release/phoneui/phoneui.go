//go:build !js && !ios && !android

// Package phoneui keeps the user interface that a daemon hands out to phones: a build of the phone's app for the web, published into the Kaji home. A phone downloads it over the connection it has, so it changes without a new version of the installed app.
package phoneui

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
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/webui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ErrGone is the answer for a file that no published user interface has any more.
var ErrGone = errors.New("the phone's user interface has changed meanwhile")

// published is the record. Previous stays readable, since a phone may be in the middle of its download.
type published struct {
	Current  protocol.PhoneUI `json:"current"`
	Previous protocol.PhoneUI `json:"previous"`
	// Phones is protocol.PhoneUIOn or protocol.PhoneUIOff. Without it whoever wants the user interface turns it on in the settings of a phone.
	Phones string `json:"phones,omitempty"`
}

// Store is the folder phone-ui in a Kaji home. Its files are named by their hash. The command publishes into it from another process.
type Store struct{ dir string }

func New(home string) *Store { return &Store{dir: filepath.Join(home, "phone-ui")} }

func (s *Store) record() string { return filepath.Join(s.dir, "published.json") }

func (s *Store) file(sum string) string { return filepath.Join(s.dir, "files", sum) }

func (s *Store) read() (published, error) {
	var p published
	data, err := os.ReadFile(s.record())
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	return p, json.Unmarshal(data, &p)
}

// Current is what phones get, without a Revision when nothing is published or it is off.
func (s *Store) Current() (protocol.PhoneUI, error) {
	p, err := s.read()
	return p.handedOut(), err
}

func (p published) handedOut() protocol.PhoneUI {
	if p.Phones == protocol.PhoneUIOff {
		return protocol.PhoneUI{}
	}
	p.Current.On = p.Phones == protocol.PhoneUIOn && p.Current.Revision != ""
	return p.Current
}

// Phones is what the phones do with it: protocol.PhoneUIOn, protocol.PhoneUIOff or nothing by themselves.
func (s *Store) Phones() (string, error) {
	p, err := s.read()
	return p.Phones, err
}

// SetPhones has all phones of this computer show what is published, or what they were installed with.
func (s *Store) SetPhones(phones string) error {
	p, err := s.read()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	p.Phones = phones
	return devrelease.WriteJSON(s.record(), p)
}

// ReadChunk reads up to protocol.PhoneUIChunkBytes of a published file.
func (s *Store) ReadChunk(sum string, offset int64) ([]byte, error) {
	p, err := s.read()
	if err != nil {
		return nil, err
	}
	is := func(f protocol.PhoneUIFile) bool { return f.SHA256 == sum }
	if !slices.ContainsFunc(p.Current.Files, is) && !slices.ContainsFunc(p.Previous.Files, is) {
		return nil, ErrGone
	}
	if offset < 0 {
		return nil, errors.New("negative offset")
	}
	f, err := os.Open(s.file(sum))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.NewSectionReader(f, offset, protocol.PhoneUIChunkBytes))
}

// needed reports whether phones need a file of a web build. NSGo's loader takes the .gzip copy of a large file, so the file itself and the copies for web servers stay behind.
func needed(name string, all map[string]bool) bool {
	return !strings.HasSuffix(name, ".br") && !strings.HasSuffix(name, ".gz") && !all[name+".gzip"]
}

// Publish hands out the web build in dir (nsgo build -target web) from now on.
func (s *Store) Publish(dir string) (protocol.PhoneUI, error) {
	var next protocol.PhoneUI
	assets, err := webui.Dir(dir)
	if err != nil {
		return next, err
	}
	all := map[string]bool{}
	if err := fs.WalkDir(assets, ".", func(name string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			all[name] = true
		}
		return err
	}); err != nil {
		return next, err
	}
	var build struct{ Version, Wasm string }
	data, err := fs.ReadFile(assets, "nsgo.json")
	if err != nil {
		return next, fmt.Errorf("%s is no web build of NSGo: %w", dir, err)
	}
	if err := json.Unmarshal(data, &build); err != nil {
		return next, fmt.Errorf("read nsgo.json: %w", err)
	}
	if !all[build.Wasm+".gzip"] {
		return next, errors.New("the build has no compressed copy of the app: build it with `nsgo build -target web`")
	}
	if err := os.MkdirAll(filepath.Join(s.dir, "files"), 0o700); err != nil {
		return next, err
	}
	next.Version, next.Contract = build.Version, protocol.PhoneUIContract
	total, revision := int64(0), sha256.New()
	for name := range all {
		if !needed(name, all) {
			continue
		}
		f, err := s.add(assets, name)
		if err != nil {
			return protocol.PhoneUI{}, fmt.Errorf("%s: %w", name, err)
		}
		total += f.Size
		next.Files = append(next.Files, f)
	}
	if total > protocol.MaxPhoneUIBytes {
		return protocol.PhoneUI{}, fmt.Errorf("the build has %d MB, and phones take %d at most", total>>20, protocol.MaxPhoneUIBytes>>20)
	}
	slices.SortFunc(next.Files, func(a, b protocol.PhoneUIFile) int { return strings.Compare(a.Path, b.Path) })
	for _, f := range next.Files {
		fmt.Fprintf(revision, "%q %s\n", f.Path, f.SHA256)
	}
	next.Revision = hex.EncodeToString(revision.Sum(nil))[:16]
	return next, s.replace(next)
}

// Withdraw takes the user interface back, and phones show their own again.
func (s *Store) Withdraw() error {
	if _, err := os.Stat(s.dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return s.replace(protocol.PhoneUI{})
}

func (s *Store) add(assets fs.FS, name string) (protocol.PhoneUIFile, error) {
	from, err := assets.Open(name)
	if err != nil {
		return protocol.PhoneUIFile{}, err
	}
	defer from.Close()
	var in io.Reader = from
	if name == "index.html" {
		page, err := io.ReadAll(from)
		if err != nil {
			return protocol.PhoneUIFile{}, err
		}
		// The page connects to where it was loaded from, which is the app around it.
		in = bytes.NewReader(bytes.Replace(page, []byte("</head>"), []byte(webui.SameOriginMeta+"</head>"), 1))
	}
	to, err := os.CreateTemp(s.dir, ".pending-")
	if err != nil {
		return protocol.PhoneUIFile{}, err
	}
	defer os.Remove(to.Name())
	sum := sha256.New()
	size, err := io.Copy(io.MultiWriter(to, sum), in)
	if err := errors.Join(err, to.Close()); err != nil {
		return protocol.PhoneUIFile{}, err
	}
	f := protocol.PhoneUIFile{Path: name, Size: size, SHA256: hex.EncodeToString(sum.Sum(nil))}
	return f, os.Rename(to.Name(), s.file(f.SHA256))
}

// replace records next and removes the files that neither it nor the one before has.
func (s *Store) replace(next protocol.PhoneUI) error {
	p, err := s.read()
	if err != nil {
		return err
	}
	if p.Current.Revision != next.Revision {
		p.Previous = p.Current
	}
	p.Current = next
	if err := os.MkdirAll(filepath.Join(s.dir, "files"), 0o700); err != nil {
		return err
	}
	if err := devrelease.WriteJSON(s.record(), p); err != nil {
		return err
	}
	entries, err := os.ReadDir(filepath.Join(s.dir, "files"))
	if err != nil {
		return err
	}
	for _, e := range entries {
		is := func(f protocol.PhoneUIFile) bool { return f.SHA256 == e.Name() }
		if !slices.ContainsFunc(p.Current.Files, is) && !slices.ContainsFunc(p.Previous.Files, is) {
			_ = os.Remove(s.file(e.Name()))
		}
	}
	return nil
}

// Watch calls changed with what phones get, each time another user interface is published or SetPhones switches them after it started, until ctx ends.
func (s *Store) Watch(ctx context.Context, log *slog.Logger, changed func(protocol.PhoneUI)) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	if err := w.Add(s.dir); err != nil {
		return errors.Join(err, w.Close())
	}
	last, err := s.read()
	if err != nil {
		log.Warn("read the phone's user interface", "error", err)
	}
	go func() {
		defer w.Close()
		// A write comes as several events.
		settle := time.NewTimer(time.Hour)
		settle.Stop()
		defer settle.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case err, ok := <-w.Errors:
				if !ok {
					return
				}
				log.Warn("watch the phone's user interface", "error", err)
				settle.Reset(100 * time.Millisecond)
			case ev, ok := <-w.Events:
				if !ok {
					return
				}
				if filepath.Base(ev.Name) == filepath.Base(s.record()) {
					settle.Reset(100 * time.Millisecond)
				}
			case <-settle.C:
				now, err := s.read()
				if err != nil {
					log.Warn("read the phone's user interface", "error", err)
					continue
				}
				// A computer that hands out nothing itself is switched too: it may pass on what another one has.
				if now.handedOut().Revision != last.handedOut().Revision || now.Phones != last.Phones {
					last = now
					changed(now.handedOut())
				}
			}
		}
	}()
	return nil
}
