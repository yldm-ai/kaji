//go:build unix && !ios && !android

package terminal

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"time"
)

var (
	// workerCheckInterval is how often a worker looks whether a daemon can still find it.
	workerCheckInterval = time.Minute
	// workerGoneChecks is how many times in a row its files must be gone, without a daemon connected, until it ends its program. A terminal that ends wrongly is worse than one that is left over for a while.
	workerGoneChecks = 10
)

// listenWorker listens on the socket of a worker.
func listenWorker(path string) (*net.UnixListener, error) {
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	// Whoever connects types into the shell, and the folder may be /tmp.
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

// workerFiles are the files by which a daemon finds a worker: the metadata in its home, which names the socket. When both are gone, because the home was deleted, nothing can reach the terminal any more.
type workerFiles struct {
	socket, meta string
	// dir is the folder of the metadata, held open so that it is still the same one after the home was moved, and so that a disk which was taken away answers with an error of its own instead of a missing file.
	dir *os.Root
}

func openWorkerFiles(socket, meta string) (*workerFiles, error) {
	if meta == "" {
		return nil, os.ErrInvalid
	}
	dir, err := os.OpenRoot(filepath.Dir(meta))
	if err != nil {
		return nil, err
	}
	return &workerFiles{socket: socket, meta: meta, dir: dir}, nil
}

func (f *workerFiles) Close() { _ = f.dir.Close() }

// socketLost reports whether only the socket is gone, as after a cleaner of /tmp, where it is for a home with a long path.
func (f *workerFiles) socketLost() bool {
	_, err := os.Lstat(f.meta)
	return err == nil && missing(os.Lstat(f.socket))
}

// gone reports whether both files are known not to exist, the metadata neither at its path nor in the folder where the worker was started. Any other error says nothing about them.
func (f *workerFiles) gone() bool {
	return missing(os.Lstat(f.socket)) && missing(os.Lstat(f.meta)) && missing(f.dir.Lstat(filepath.Base(f.meta)))
}

func missing(_ os.FileInfo, err error) bool { return errors.Is(err, os.ErrNotExist) }

// watch looks at the files until done: it calls listen when only the socket is gone, also while a daemon is connected, because the next daemon would take the worker for dead. It calls end, once, when both have been gone for workerGoneChecks in a row in which no daemon was connected.
func (f *workerFiles) watch(done <-chan struct{}, connected func() bool, listen, end func()) {
	tick := time.NewTicker(workerCheckInterval)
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
		if checks++; checks >= workerGoneChecks {
			end()
			return
		}
	}
}
