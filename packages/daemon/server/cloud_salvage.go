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
}

// cloudSalvage packs all unsaved work of this machine into one archive, for the owner of the node to fetch. It packs everything or fails.
func (d *Daemon) cloudSalvage(ctx context.Context) (protocol.CloudSalvage, error) {
	var out protocol.CloudSalvage
	places, err := d.unsavedPlaces(ctx)
	if err != nil {
		return out, err
	}
	if len(places) == 0 {
		return out, errors.New("there is no unsaved work")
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
	return out, nil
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
	return filepath.WalkDir(folder, func(path string, e fs.DirEntry, err error) error {
		if err = errors.Join(err, ctx.Err()); err != nil {
			return err
		}
		if e.IsDir() && path == daemonHome {
			return filepath.SkipDir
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
