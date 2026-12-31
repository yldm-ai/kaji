//go:build !darwin && !linux

package files

import (
	"io"
	"os"
	"path/filepath"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type fastFileMeta struct {
	exists  bool
	isDir   bool
	isLink  bool
	size    int64
	modNano int64
}

func fastStat(path string) fastFileMeta {
	info, err := os.Stat(path)
	if err != nil {
		return fastFileMeta{}
	}
	return fastFileMeta{
		exists:  true,
		isDir:   info.IsDir(),
		size:    info.Size(),
		modNano: info.ModTime().UnixNano(),
	}
}

func fastLstat(path string) fastFileMeta {
	info, err := os.Lstat(path)
	if err != nil {
		return fastFileMeta{}
	}
	return fastFileMeta{
		exists:  true,
		isLink:  info.Mode()&os.ModeSymlink != 0,
		isDir:   info.IsDir(),
		size:    info.Size(),
		modNano: info.ModTime().UnixNano(),
	}
}

// listDirEntries lists dir, which held holds open unless it is nil.
func listDirEntries(held *os.Root, dir, dirRel string, states gitStates) ([]protocol.FileEntry, error) {
	open := func(rel string) (*os.File, error) { return os.Open(filepath.Join(dir, rel)) }
	lstat := func(rel string) (os.FileInfo, error) { return os.Lstat(filepath.Join(dir, rel)) }
	if held != nil {
		open, lstat = held.Open, held.Lstat
	}
	folder, err := open(".")
	if err != nil {
		return nil, err
	}
	entries, err := folder.ReadDir(-1)
	_ = folder.Close()
	if err != nil {
		return nil, err
	}
	out := make([]protocol.FileEntry, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if hiddenEntries[name] {
			continue
		}
		childRel := name
		if dirRel != "" {
			childRel = dirRel + "/" + name
		}
		isDir := e.IsDir()
		state := states.of(childRel, isDir)
		if isDir {
			for {
				inner, err := open(name)
				if err != nil {
					break
				}
				innerName, hasOnly := onlyFolderDir(inner)
				_ = inner.Close()
				if !hasOnly {
					break
				}
				name += "/" + innerName
				if childRel == "" {
					childRel = innerName
				} else {
					childRel += "/" + innerName
				}
			}
		}
		fe := protocol.FileEntry{
			Name:     name,
			Path:     childRel,
			IsDir:    isDir,
			GitState: state,
		}
		if e.Type()&os.ModeSymlink != 0 {
			fe.Link = protocol.FileLinkMissing
		}
		if info, err := lstat(name); err == nil {
			fe.Size = info.Size()
			fe.ModTime = info.ModTime().UTC()
		}
		out = append(out, fe)
	}
	return out, nil
}

func readRegularFileForSearch(path string, buf []byte, maxSize int) (data []byte, outBuf []byte, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, buf, false
	}
	defer f.Close()
	return readFileForSearch(f, buf, maxSize)
}

// readFileForSearch is readRegularFileForSearch for a file that is open already.
func readFileForSearch(f *os.File, buf []byte, maxSize int) (data []byte, outBuf []byte, ok bool) {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > int64(maxSize) {
		return nil, buf, false
	}
	need := int(info.Size()) + 1
	if cap(buf) < need {
		buf = make([]byte, min(need, maxSize+1))
	} else {
		buf = buf[:cap(buf)]
	}
	n := 0
	for {
		if n == len(buf) {
			if n > maxSize {
				return nil, buf, false
			}
			nextCap := min(max(len(buf)*2, contentReadBufDefaultCap), maxSize+1)
			nb := make([]byte, nextCap)
			copy(nb, buf[:n])
			buf = nb
		}
		nr, rerr := f.Read(buf[n:])
		n += nr
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, buf, false
		}
	}
	if n == 0 || n > maxSize {
		return nil, buf, false
	}
	return buf[:n], buf, true
}
