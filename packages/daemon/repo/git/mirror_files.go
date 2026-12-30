//go:build !js

package git

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// mirrorFilesFile lives in a checkout's private git dir and lists the untracked files the last apply of a mirror wrote there, NUL-separated. Only they are removed again: any other untracked file is the user's, also when git no longer ignores it because the source dropped the rule.
const mirrorFilesFile = "kaji-mirror-files"

func mirrorFilesPath(ctx context.Context, top string) (string, error) {
	out, err := runGit(ctx, top, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	return filepath.Join(strings.TrimSpace(out), mirrorFilesFile), nil
}

// readMirrorFiles returns the recorded files; known is false for a checkout without a record, which no mirror or only an older Kaji wrote to.
func readMirrorFiles(ctx context.Context, top string) (names []string, known bool, err error) {
	file, err := mirrorFilesPath(ctx, top)
	if err != nil {
		return nil, false, err
	}
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	return nulPaths(string(b)), err == nil, err
}

func writeMirrorFiles(ctx context.Context, top string, names []string) error {
	file, err := mirrorFilesPath(ctx, top)
	if err != nil {
		return err
	}
	return os.WriteFile(file, []byte(strings.Join(names, "\x00")), 0o600)
}

// ForgetMirrorFiles drops the record an ended mirror left in the checkout at top, so that a new one does not take files made since for its own.
func (s *Service) ForgetMirrorFiles(ctx context.Context, top string) error {
	file, err := mirrorFilesPath(ctx, top)
	if err != nil {
		return err
	}
	if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// discardMirrored takes back what the last apply left in the working tree: it removes the untracked files that one wrote and resets the tracked ones to HEAD. The record is empty afterwards.
func discardMirrored(ctx context.Context, top string) error {
	names, known, err := readMirrorFiles(ctx, top)
	if err != nil {
		return err
	}
	if !known {
		if err := discardWorkingTree(ctx, top); err != nil {
			return err
		}
		return writeMirrorFiles(ctx, top, nil)
	}
	root, err := filepath.EvalSymlinks(top)
	if err != nil {
		return err
	}
	for _, name := range names {
		dest := filepath.Join(root, filepath.FromSlash(name))
		info, err := os.Lstat(dest)
		if err != nil || info.IsDir() || !insideRoot(root, filepath.Dir(dest)) {
			continue
		}
		if err := os.Remove(dest); err != nil {
			return err
		}
		// Folders the file was the last one in go with it; removing one that still has files fails.
		for dir := filepath.Dir(dest); dir != root && os.Remove(dir) == nil; dir = filepath.Dir(dir) {
		}
	}
	if err := resetToHead(ctx, top); err != nil {
		return err
	}
	return writeMirrorFiles(ctx, top, nil)
}

// ownFileError refuses an apply that would replace a file of the user's.
func ownFileError(name string) error {
	return fmt.Errorf("%s is a file of your own, and the mirrored workspace has one with the same name; move or rename yours, then resume the mirror", name)
}

// checkoutOwnFileError names the first file git kept a checkout from overwriting; any other error stays as it is.
func checkoutOwnFileError(err error) error {
	var failed *gitCmdError
	if errors.As(err, &failed) {
		for _, line := range strings.Split(failed.stderr, "\n") {
			if name, ok := strings.CutPrefix(line, "\t"); ok {
				return ownFileError(strings.TrimSpace(name))
			}
		}
	}
	return err
}

// checkIncoming refuses names that the working tree at top, which holds nothing of a mirror, has as untracked files. The attachments of a session are Kaji's own.
func checkIncoming(ctx context.Context, top string, names []string) error {
	var present []string
	for _, name := range names {
		if strings.Contains("/"+name, "/"+protocol.AttachmentUploadDir+"/") {
			continue
		}
		if _, err := os.Lstat(filepath.Join(top, filepath.FromSlash(name))); err == nil {
			present = append(present, name)
		}
	}
	if len(present) == 0 {
		return nil
	}
	out, err := runGit(ctx, top, "ls-files", "-z")
	if err != nil {
		return err
	}
	tracked := map[string]string{}
	for _, p := range nulPaths(out) {
		tracked[strings.ToLower(p)] = p
	}
	for _, name := range present {
		// On a disk that ignores case, a file renamed only in its case is found under its new name too.
		if known, ok := tracked[strings.ToLower(name)]; ok && sameEntry(filepath.Join(top, filepath.FromSlash(name)), filepath.Join(top, filepath.FromSlash(known))) {
			continue
		}
		return ownFileError(name)
	}
	return nil
}

func sameEntry(a, b string) bool {
	ai, aerr := os.Lstat(a)
	bi, berr := os.Lstat(b)
	return aerr == nil && berr == nil && os.SameFile(ai, bi)
}

// patchedNames lists the files patchFile changes, under their new names.
func patchedNames(ctx context.Context, top, patchFile string) ([]string, error) {
	if patchFile == "" {
		return nil, nil
	}
	out, err := runGit(ctx, top, "apply", "--numstat", "-z", patchFile)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range nulPaths(out) {
		if fields := strings.SplitN(line, "\t", 3); len(fields) == 3 {
			names = append(names, fields[2])
		}
	}
	return names, nil
}

// untrackedNames lists the entries of tarFile that extractUntrackedTar writes.
func untrackedNames(tarFile string) ([]string, error) {
	if tarFile == "" {
		return nil, nil
	}
	f, err := os.Open(tarFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var names []string
	for tr := tar.NewReader(f); ; {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names, nil
		}
		if err != nil {
			return nil, err
		}
		if name := path.Clean(hdr.Name); !outsideCheckout(name) {
			names = append(names, name)
		}
	}
}
