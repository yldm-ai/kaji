package browsertools

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Execute runs one browser command for the calling session.
type Execute func(ExecuteInput) protocol.BrowserAutomationResponse

// newFile is a file being written into a session's folder.
type newFile struct {
	*os.File
	root *os.Root
	rel  string
	// Path is where the file is.
	Path string
}

// createFile makes a new file at path, which is relative to the session's folder cwd or inside it. Nothing leads out of the folder, no symbolic link either, nor into Git's own files, and no file is replaced.
func createFile(cwd, path string) (*newFile, error) {
	if strings.TrimSpace(cwd) == "" {
		return nil, errors.New("Saving a file needs the calling session's folder.")
	}
	dir, err := filepath.Abs(cwd)
	if err != nil {
		return nil, err
	}
	rel := filepath.Clean(filepath.FromSlash(path))
	if filepath.IsAbs(rel) {
		bases := []string{dir}
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			bases = append(bases, real)
		}
		i := slices.IndexFunc(bases, func(base string) bool { return isInside(rel, base) })
		if i < 0 {
			return nil, fmt.Errorf("%s is outside the session's folder.", path)
		}
		if rel, err = filepath.Rel(bases[i], rel); err != nil {
			return nil, err
		}
	}
	if !filepath.IsLocal(rel) || rel == "." {
		return nil, fmt.Errorf("%s is not a file inside the session's folder.", path)
	}
	if slices.ContainsFunc(strings.Split(rel, string(filepath.Separator)), func(part string) bool { return strings.EqualFold(strings.TrimRight(part, ". "), ".git") }) {
		return nil, fmt.Errorf("%s is among Git's own files.", path)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*newFile, error) {
		_ = root.Close()
		return nil, err
	}
	if err := root.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
		return fail(err)
	}
	f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fail(fmt.Errorf("%s exists already. Choose another path.", path))
	}
	if err != nil {
		return fail(err)
	}
	return &newFile{File: f, root: root, rel: rel, Path: filepath.Join(dir, rel)}, nil
}

// end closes the file, and removes it when it did not get all it should.
func (f *newFile) end(err error) error {
	defer f.root.Close()
	if err = errors.Join(err, f.Close()); err != nil {
		_ = f.root.Remove(f.rel)
	}
	return err
}

func notSaved(err error) protocol.BrowserAutomationResponse {
	return protocol.BrowserFailure("", protocol.BrowserErrDenied, "Nothing was saved. "+err.Error(), false)
}

// ExportPage writes a picture of the whole page of in's tab to path in the session's folder.
func ExportPage(run Execute, in ExecuteInput, path string) protocol.BrowserAutomationResponse {
	if !strings.EqualFold(filepath.Ext(path), ".png") {
		return notSaved(errors.New("The path has to end in .png."))
	}
	// The file is made first, so that a path that does not work is said before the page is rendered.
	f, err := createFile(in.Cwd, path)
	if err != nil {
		return notSaved(err)
	}
	in.Command.Command, in.Command.FullPage = protocol.BrowserCmdScreenshot, true
	in.Timeout = 30 * time.Second
	resp := run(in)
	if !resp.OK {
		_ = f.end(errors.New("no picture"))
		return resp
	}
	data, err := base64.StdEncoding.DecodeString(resp.Result.DataBase64)
	if err == nil {
		_, err = f.Write(data)
	}
	if err = f.end(err); err != nil {
		return notSaved(err)
	}
	resp.Result = &protocol.BrowserAutomationResult{Command: protocol.BrowserResultExport, BrowserID: in.Command.BrowserID, FilePaths: []string{f.Path}, FileBytes: int64(len(data)), Width: resp.Result.Width, Height: resp.Result.Height, Truncated: resp.Result.Truncated}
	return resp
}

// SaveDownload writes a finished download of in's tab to path in the session's folder, or under the download's own name when path is empty or ends as a folder.
func SaveDownload(run Execute, in ExecuteInput, path string) protocol.BrowserAutomationResponse {
	in.Command.Command = protocol.BrowserCmdTakeDownload
	in.Timeout = 30 * time.Second
	var (
		f    *newFile
		done int64
		size int64
	)
	for {
		in.Command.Offset = int(done)
		resp := run(in)
		if !resp.OK {
			if f != nil {
				_ = f.end(errors.New("the download did not arrive"))
			}
			return resp
		}
		part, err := base64.StdEncoding.DecodeString(resp.Result.DataBase64)
		if f == nil {
			if size = resp.Result.FileBytes; size > protocol.BrowserDownloadMaxBytes {
				return notSaved(fmt.Errorf("The file is larger than %d MB.", protocol.BrowserDownloadMaxBytes>>20))
			}
			if path == "" || os.IsPathSeparator(path[len(path)-1]) {
				path += filepath.Base(filepath.FromSlash(resp.Result.Value))
			}
			var ferr error
			if f, ferr = createFile(in.Cwd, path); ferr != nil {
				return notSaved(ferr)
			}
		}
		if err == nil && (resp.Result.FileBytes != size || done+int64(len(part)) > size || len(part) == 0 && done < size) {
			err = errors.New("The download changed while it was read.")
		}
		if err == nil {
			_, err = f.Write(part)
		}
		if err != nil {
			return notSaved(f.end(err))
		}
		if done += int64(len(part)); done < size {
			continue
		}
		if err := f.end(nil); err != nil {
			return notSaved(err)
		}
		return protocol.BrowserSuccess(resp.RequestID, protocol.BrowserAutomationResult{Command: protocol.BrowserResultSaveDownload, BrowserID: in.Command.BrowserID, FilePaths: []string{f.Path}, FileBytes: size})
	}
}
