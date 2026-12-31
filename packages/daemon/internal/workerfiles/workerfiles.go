// Package workerfiles lets a process that outlives the daemon notice that no daemon can find it any more.
package workerfiles

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"time"
)

const (
	// CheckInterval is how often a worker looks whether a daemon can still find it.
	CheckInterval = time.Minute
	// goneChecks is how many times in a row its files must be gone, without a daemon connected, until it ends. A worker that ends wrongly is worse than one that is left over for a while.
	goneChecks = 10
)

// Listen listens on the socket of a worker, for its user only.
func Listen(path string) (*net.UnixListener, error) {
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	// Whoever connects controls the terminal or the agent, and the folder may be /tmp.
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

// Files are the files by which a daemon finds a worker: the metadata in its home, which names the socket. When both are gone, because the home was deleted, nothing can reach the worker any more.
type Files struct {
	socket, meta string
	// dir is the folder of the metadata, held open so that it is still the same one after the home was moved, and so that a disk which was taken away answers with an error of its own instead of a missing file.
	dir *os.Root
}

// Open takes the files of a worker that is about to listen or does already.
func Open(socket, meta string) (*Files, error) {
	if meta == "" {
		return nil, os.ErrInvalid
	}
	dir, err := os.OpenRoot(filepath.Dir(meta))
	if err != nil {
		return nil, err
	}
	return &Files{socket: socket, meta: meta, dir: dir}, nil
}

func (f *Files) Close() { _ = f.dir.Close() }

// socketLost reports whether only the socket is gone, as after a cleaner of /tmp, where it is for a home with a long path.
func (f *Files) socketLost() bool {
	_, err := os.Lstat(f.meta)
	return err == nil && missing(os.Lstat(f.socket))
}

// gone reports whether both files are known not to exist, the metadata neither at its path nor in the folder where the worker was started. Any other error says nothing about them.
func (f *Files) gone() bool {
	return missing(os.Lstat(f.socket)) && missing(os.Lstat(f.meta)) && missing(f.dir.Lstat(filepath.Base(f.meta)))
}

func missing(_ os.FileInfo, err error) bool { return errors.Is(err, os.ErrNotExist) }

// Watch looks at the files every interval until done: it calls listen when only the socket is gone, also while a daemon is connected, because the next daemon would take the worker for dead. It calls end, once, when both have been gone for goneChecks in a row in which no daemon was connected.
func (f *Files) Watch(interval time.Duration, done <-chan struct{}, connected func() bool, listen, end func()) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for checks := 0; ; {
		select {
		case <-done:
			return
		case <-tick.C:
		}
		if f.socketLost() {
			listen()
		}
		if connected() || !f.gone() {
			checks = 0
			continue
		}
		if checks++; checks >= goneChecks {
			end()
			return
		}
	}
}
