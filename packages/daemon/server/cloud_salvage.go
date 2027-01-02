//go:build !js

package server

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// salvageDir is the folder in the daemon's home where a cloud node packs its unsaved work.
const salvageDir = "salvage"

var errSalvageTooLarge = fmt.Errorf("the unsaved work is larger than %d GB", protocol.MaxCloudSalvageBytes>>30)

// unsavedPlace is a folder with work that exists nowhere else.
type unsavedPlace struct {
	// what says it in words.
	what string
	dir  string
	// trees are all checkouts of the repository, the main one first; empty for a folder that is none, or one that Git cannot read.
	trees []string
	// unsearched is set when dir has folders that nobody could look into, so that nothing says what would have to be copied.
	unsearched bool
}

// cloudSalvage packs all unsaved work of this machine into one archive, for the owner of the node to fetch. It packs everything or fails.
func (d *Daemon) cloudSalvage(ctx context.Context) (protocol.CloudSalvage, error) {
	var out protocol.CloudSalvage
	if !d.salvaging.TryLock() {
		return out, errors.New("the unsaved work is being packed already")
	}
	defer d.salvaging.Unlock()
	places, err := d.unsavedPlaces(ctx)
	if err != nil {
		return out, err
	}
	if len(places) == 0 {
		return out, errors.New("there is no unsaved work")
	}
	if i := slices.IndexFunc(places, func(p unsavedPlace) bool { return p.unsearched }); i >= 0 {
		return out, errors.New("there are " + places[i].what)
	}
	// First, so that whatever changes while it is packed is noticed too.
	state, err := d.stateOfPlaces(ctx, places)
	if err != nil {
		return out, err
	}
	dir := filepath.Join(d.cfgMgr.HomeDir(), salvageDir)
	// What an earlier attempt left would only fill the disk.
	if err := os.RemoveAll(dir); err != nil {
		return out, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return out, err
	}
	out.Path = filepath.Join(dir, "work.tar.gz")
	if out.SHA256, out.Size, err = d.packSalvage(ctx, places, dir, out.Path); err != nil {
		_ = os.RemoveAll(dir)
		return protocol.CloudSalvage{}, err
	}
	out.State = state
	return out, nil
}

// unsavedState names the unsaved work of this machine as it is now. It stays the same as long as nobody changes any of it.
func (d *Daemon) unsavedState(ctx context.Context) (string, error) {
	places, err := d.unsavedPlaces(ctx)
	if err != nil {
		return "", err
	}
	return d.stateOfPlaces(ctx, places)
}

func (d *Daemon) stateOfPlaces(ctx context.Context, places []unsavedPlace) (string, error) {
	sum := sha256.New()
	seen := map[string]bool{}
	for _, p := range places {
		fmt.Fprintf(sum, "%q\n", p.what)
		if p.unsearched {
			continue
		}
		key := p.dir
		if len(p.trees) > 0 {
			key = p.trees[0]
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(p.trees) > 0 {
			if d.git.SalvageState(ctx, p.trees, sum) == nil {
				continue
			}
		}
		// Then it is packed as folders too.
		folders, err := wholeFolders(p)
		if err != nil {
			return "", err
		}
		for _, folder := range folders {
			if err := writeFolderState(ctx, sum, folder, d.cfgMgr.HomeDir(), len(p.trees) > 0); err != nil {
				return "", fmt.Errorf("look at %s: %w", folder, err)
			}
		}
	}
	return hex.EncodeToString(sum.Sum(nil)), ctx.Err()
}

// ownedByOther reports whether a file belongs to another user than the daemon's. It is a variable for the tests, which cannot give files away.
var ownedByOther = fileOwnedByOther

// goTempDirRe is the name of a directory in which the go command builds or links, or runs a test. One that was killed leaves it behind.
var goTempDirRe = regexp.MustCompile(`^go-(?:build|link-)\d+$`)

// agentTempFileRe is the name of a file that the agents and the daemon itself keep in the temporary folder whenever they run: the libraries that programs made with Bun unpack, the log of adb, and the tool settings of Claude Code, which have the token of a session in them.
var agentTempFileRe = regexp.MustCompile(`^(?:\.bun-\d+-[0-9a-f]+\.(?:so|node)|adb\.\d+\.log|kaji-mcp-\d+\.json)$`)

// othersIn returns whether an entry right in folder is no work of a session. Only in a folder that all users share, such as /tmp, can there be any: the system and other services keep files there that no session made and the daemon may not read, the go command leaves gigabytes there that it can make again, and every agent that was only asked for its version leaves something.
func othersIn(folder string) func(fs.DirEntry) bool {
	info, err := os.Stat(folder)
	if err != nil || info.Mode()&fs.ModeSticky == 0 || info.Mode().Perm()&0o002 == 0 {
		return func(fs.DirEntry) bool { return false }
	}
	return func(e fs.DirEntry) bool {
		switch {
		case e.IsDir():
			if goTempDirRe.MatchString(e.Name()) {
				return true
			}
			// OpenCode makes one at each start.
			if inside, err := os.ReadDir(filepath.Join(folder, e.Name())); err == nil && len(inside) == 0 {
				return true
			}
		case e.Type().IsRegular() && agentTempFileRe.MatchString(e.Name()):
			return true
		}
		info, err := e.Info()
		return err == nil && ownedByOther(info)
	}
}

// skipEntry goes on with what comes after e in filepath.WalkDir.
func skipEntry(e fs.DirEntry) error {
	if e.IsDir() {
		return filepath.SkipDir
	}
	return nil
}

// writeFolderState writes to w the names, sizes and times of the files that addSalvageFolder copies. In a repository it leaves out what Git keeps for itself, which looking at it can change.
func writeFolderState(ctx context.Context, w io.Writer, folder, daemonHome string, repository bool) error {
	daemonHome = realPath(daemonHome)
	others := othersIn(folder)
	return filepath.WalkDir(folder, func(path string, e fs.DirEntry, err error) error {
		if err = errors.Join(err, ctx.Err()); err != nil {
			return err
		}
		if e.IsDir() && (path == daemonHome || repository && e.Name() == ".git") {
			return filepath.SkipDir
		}
		if filepath.Dir(path) == folder && others(e) {
			return skipEntry(e)
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if info.IsDir() {
			// Its size and time only tell of the files in it, which are listed themselves.
			_, err = fmt.Fprintf(w, "%q %v\n", path, info.Mode())
		} else {
			_, err = fmt.Fprintf(w, "%q %v %d %d\n", path, info.Mode(), info.Size(), info.ModTime().UnixNano())
		}
		return err
	})
}

func (d *Daemon) packSalvage(ctx context.Context, places []unsavedPlace, dir, path string) (sum string, size int64, err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	hash := sha256.New()
	counted := &salvageWriter{ctx: ctx, w: io.MultiWriter(f, hash)}
	zw := gzip.NewWriter(counted)
	tw := tar.NewWriter(zw)
	var readme strings.Builder
	readme.WriteString("Work that existed only on a cloud node when Kaji destroyed it.\n\n")
	packed := map[string]bool{}
	for _, p := range places {
		key := p.dir
		if len(p.trees) > 0 {
			key = p.trees[0]
		}
		fmt.Fprintf(&readme, "- %s\n", p.what)
		if packed[key] {
			continue
		}
		name := fmt.Sprintf("%d-%s", len(packed)+1, filepath.Base(key))
		packed[key] = true
		if len(p.trees) > 0 {
			bundle := filepath.Join(dir, "repository.bundle")
			err := d.git.SalvageBundle(ctx, p.trees, bundle)
			if err == nil {
				err = addSalvageFile(tw, bundle, name+".bundle")
				_ = os.Remove(bundle)
				if err != nil {
					return "", 0, err
				}
				fmt.Fprintf(&readme, "  In %s.bundle. In a clone of the repository run: git fetch %s.bundle 'refs/*:refs/salvaged/*'\n", name, name)
				for i, tree := range p.trees {
					fmt.Fprintf(&readme, "  refs/salvaged/kaji/salvage/%d is %s: head is its commit, files its uncommitted files, staged what was staged\n", i, tree)
				}
				continue
			}
			_ = os.Remove(bundle)
			d.logger().Info("salvage the folders of a repository, as a bundle does not hold everything", "repository", key, "reason", err)
		}
		folders, err := wholeFolders(p)
		if err != nil {
			return "", 0, err
		}
		for i, folder := range folders {
			to := fmt.Sprintf("%s/%d", name, i)
			if err := addSalvageFolder(ctx, tw, folder, to, d.cfgMgr.HomeDir()); err != nil {
				return "", 0, fmt.Errorf("copy %s: %w", folder, err)
			}
			fmt.Fprintf(&readme, "  %s is a copy of %s\n", to, folder)
		}
	}
	note := []byte(readme.String())
	if err := tw.WriteHeader(&tar.Header{Name: "README.txt", Mode: 0o600, Size: int64(len(note)), Typeflag: tar.TypeReg}); err != nil {
		return "", 0, err
	}
	if _, err := tw.Write(note); err != nil {
		return "", 0, err
	}
	if err := errors.Join(tw.Close(), zw.Close(), f.Close()); err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hash.Sum(nil)), counted.n, nil
}

// wholeFolders lists the folders that together hold everything of a place. It fails when the repository has a part somewhere else.
func wholeFolders(p unsavedPlace) ([]string, error) {
	folders := []string{realPath(p.dir)}
	if len(p.trees) > 0 {
		folders = folders[:0]
		for _, tree := range p.trees {
			tree = realPath(tree)
			if !slices.ContainsFunc(folders, func(f string) bool { return isWithin(f, tree) }) {
				folders = append(folders, tree)
			}
		}
	}
	_, common := resolveGitDirs(p.dir)
	if common == "" {
		if _, err := os.Lstat(filepath.Join(p.dir, ".git")); err == nil {
			return nil, fmt.Errorf("Git cannot read the repository %s", p.dir)
		}
		return folders, nil
	}
	common = realPath(common)
	if !slices.ContainsFunc(folders, func(f string) bool { return isWithin(f, common) }) {
		return nil, fmt.Errorf("the repository of %s is in %s", p.dir, common)
	}
	if _, err := os.Lstat(filepath.Join(common, "objects", "info", "alternates")); err == nil {
		return nil, fmt.Errorf("the repository of %s borrows objects from another one", p.dir)
	}
	return folders, nil
}

// salvageWriter counts what is written and ends it at the limit or with ctx.
type salvageWriter struct {
	ctx context.Context
	w   io.Writer
	n   int64
}

func (w *salvageWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if w.n+int64(len(p)) > protocol.MaxCloudSalvageBytes {
		return 0, errSalvageTooLarge
	}
	n, err := w.w.Write(p)
	w.n += int64(n)
	return n, err
}

func addSalvageFile(tw *tar.Writer, path, name string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: int64(info.Mode().Perm()), ModTime: info.ModTime(), Size: info.Size(), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	// Exactly the size of the header: a file that shrinks is an error, and one that grows is written by something that still runs.
	_, err = io.CopyN(tw, f, info.Size())
	return err
}

// addSalvageFolder copies a folder without following its links, and leaves out the daemon's own home, where the archive grows.
func addSalvageFolder(ctx context.Context, tw *tar.Writer, folder, to, daemonHome string) error {
	daemonHome = realPath(daemonHome)
	others := othersIn(folder)
	return filepath.WalkDir(folder, func(path string, e fs.DirEntry, err error) error {
		if err = errors.Join(err, ctx.Err()); err != nil {
			return err
		}
		if e.IsDir() && path == daemonHome {
			return filepath.SkipDir
		}
		if filepath.Dir(path) == folder && others(e) {
			return skipEntry(e)
		}
		rel, err := filepath.Rel(folder, path)
		if err != nil {
			return err
		}
		name := to + "/" + filepath.ToSlash(rel)
		info, err := e.Info()
		if err != nil {
			return err
		}
		switch {
		case info.Mode().IsRegular():
			return addSalvageFile(tw, path, name)
		case info.IsDir():
			return tw.WriteHeader(&tar.Header{Name: name + "/", Mode: int64(info.Mode().Perm()), ModTime: info.ModTime(), Typeflag: tar.TypeDir})
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return tw.WriteHeader(&tar.Header{Name: name, Linkname: target, ModTime: info.ModTime(), Typeflag: tar.TypeSymlink})
		}
		// Sockets, pipes and devices hold no work.
		return nil
	})
}
