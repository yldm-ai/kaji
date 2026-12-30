//go:build !js

package git

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"github.com/klauspost/compress/zlib"
	"github.com/yldm-ai/kaji/packages/daemon/internal/gitbin"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type batchedBlob struct {
	found        bool
	content      string
	headerSample string
	size         int64
	tooLarge     bool
}

const (
	diffBatchChunkSize     = 32
	diffBatchMaxLineChange = 8000
	generatedHeaderSniff   = 4096
	maxCombinedDiffBytes   = 4 << 20
)

// runGitBounded runs git and captures stdout up to maxBytes. If stdout exceeds maxBytes,
// the subprocess is stopped immediately and truncated=true is returned so callers can fall back.
func runGitBounded(ctx context.Context, cwd string, maxBytes int, args ...string) (out string, truncated bool, err error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, gitTimeout)
		defer cancel()
	}
	env := gitEnv()
	for attempt := 1; ; attempt++ {
		out, truncated, gerr := execGitBounded(ctx, cwd, env, maxBytes, args...)
		if gerr == nil || truncated {
			return out, truncated, nil
		}
		if strings.Contains(gerr.stderr, "index.lock") && waitForOtherGit(ctx, attempt) {
			continue
		}
		return out, false, gerr
	}
}

func execGitBounded(ctx context.Context, cwd string, env []string, maxBytes int, args ...string) (string, bool, *gitCmdError) {
	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := gitbin.Command(cmdCtx, args...)
	cmd.Dir = cwd
	cmd.Env = env
	stderr := &gitbin.Messages{}
	cmd.Stderr = stderr
	cmd.WaitDelay = gitGrace
	procgroup.StopSession(cmd)
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", false, &gitCmdError{args: args, err: err}
	}
	if err := cmd.Start(); err != nil {
		return "", false, &gitCmdError{args: args, err: err}
	}
	var buf bytes.Buffer
	limited := io.LimitReader(stdoutPipe, int64(maxBytes)+1)
	_, readErr := buf.ReadFrom(limited)
	if buf.Len() > maxBytes {
		cancel()
		procgroup.KillSession(cmd)
		_ = stdoutPipe.Close()
		_ = cmd.Wait()
		return "", true, nil
	}
	waitErr := cmd.Wait()
	if readErr == nil && (waitErr == nil || errors.Is(waitErr, exec.ErrWaitDelay)) {
		return buf.String(), false, nil
	}
	if waitErr == nil {
		waitErr = readErr
	}
	if ctx.Err() != nil {
		procgroup.KillSession(cmd)
		waitErr = ctx.Err()
	}
	return buf.String(), false, &gitCmdError{args: args, stdout: buf.String(), stderr: stderr.String(), err: waitErr}
}

var (
	looseZlibPool     sync.Pool
	looseFileBufPool  = sync.Pool{New: func() any { return bufio.NewReaderSize(nil, 16*1024) }}
	blobCopyBufPool   = sync.Pool{New: func() any { b := make([]byte, 32*1024); return &b }}
	catFileReaderPool = sync.Pool{New: func() any { return bufio.NewReaderSize(nil, 64*1024) }}
	catFileWriterPool = sync.Pool{New: func() any { return bufio.NewWriterSize(nil, 16*1024) }}
)

// readStringExact reads exactly n bytes from r into a pre-sized strings.Builder using a pooled copy buffer,
// avoiding an extra byte-to-string copy without using unsafe.
func readStringExact(r io.Reader, n int64) (string, error) {
	if n == 0 {
		return "", nil
	}
	var sb strings.Builder
	sb.Grow(int(n))
	bp := blobCopyBufPool.Get().(*[]byte)
	buf := *bp
	defer blobCopyBufPool.Put(bp)
	rem := n
	for rem > 0 {
		chunk := buf
		if int64(len(chunk)) > rem {
			chunk = chunk[:rem]
		}
		nr, err := r.Read(chunk)
		if nr > 0 {
			sb.Write(chunk[:nr])
			rem -= int64(nr)
		}
		if err != nil {
			if err == io.EOF && rem == 0 {
				break
			}
			if err == io.EOF {
				return "", io.ErrUnexpectedEOF
			}
			return "", err
		}
	}
	return sb.String(), nil
}

func parseASCIIInt64(b []byte) (int64, bool) {
	if len(b) == 0 {
		return 0, false
	}
	var n int64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		if n > (1<<62)/10 {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	return n, true
}

func lowerHexASCII(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'F' {
			return strings.ToLower(s)
		}
	}
	return s
}

// readLooseBlob reads an uncompressed git blob directly from <commonDir>/objects/xx/yyyy...
// avoiding a `git cat-file --batch` subprocess when the object is stored loose.
func readLooseBlob(commonDir, oid string, headerOnly bool) (batchedBlob, bool) {
	if commonDir == "" || !isHexOID(oid) {
		return batchedBlob{}, false
	}
	oid = lowerHexASCII(oid)
	var pathBuf strings.Builder
	pathBuf.Grow(len(commonDir) + len("/objects/") + len(oid) + 1)
	pathBuf.WriteString(commonDir)
	pathBuf.WriteString("/objects/")
	pathBuf.WriteString(oid[:2])
	pathBuf.WriteByte('/')
	pathBuf.WriteString(oid[2:])
	f, err := os.Open(pathBuf.String())
	if err != nil {
		return batchedBlob{}, false
	}
	defer f.Close()
	// Wrap f in a pooled *bufio.Reader (which implements io.ByteReader) so klauspost/compress/zlib
	// does not allocate a fresh 4 KiB bufio.Reader on every Reset.
	fbr := looseFileBufPool.Get().(*bufio.Reader)
	fbr.Reset(f)
	defer func() {
		fbr.Reset(nil)
		looseFileBufPool.Put(fbr)
	}()
	var zr io.ReadCloser
	if pooled := looseZlibPool.Get(); pooled != nil {
		zr = pooled.(io.ReadCloser)
		if err := zr.(zlib.Resetter).Reset(fbr, nil); err != nil {
			zr, err = zlib.NewReader(fbr)
			if err != nil {
				return batchedBlob{}, false
			}
		}
	} else {
		zr, err = zlib.NewReader(fbr)
		if err != nil {
			return batchedBlob{}, false
		}
	}
	defer func() {
		_ = zr.Close()
		looseZlibPool.Put(zr)
	}()
	bp := blobCopyBufPool.Get().(*[]byte)
	buf := *bp
	defer blobCopyBufPool.Put(bp)
	// Read the leading chunk directly from zr into the pooled 32 KiB buffer to parse
	// "blob <size>\x00" and start copying body bytes without a second bufio.Reader layer.
	have := 0
	nul := -1
	for nul < 0 {
		nr, rerr := zr.Read(buf[have:])
		if nr > 0 {
			if idx := bytes.IndexByte(buf[have:have+nr], 0); idx >= 0 {
				nul = have + idx
			}
			have += nr
		}
		if nul >= 0 {
			break
		}
		if rerr != nil || have >= 64 {
			return batchedBlob{}, false
		}
	}
	if nul < 6 || !bytes.HasPrefix(buf[:nul], []byte("blob ")) {
		return batchedBlob{}, false
	}
	size, ok := parseASCIIInt64(buf[5:nul])
	if !ok || size < 0 {
		return batchedBlob{}, false
	}
	body := buf[nul+1 : have]
	readFrom := func(want int64) (string, bool) {
		if want == 0 {
			return "", true
		}
		var sb strings.Builder
		sb.Grow(int(want))
		rem := want
		if len(body) > 0 {
			take := min(int64(len(body)), rem)
			sb.Write(body[:take])
			rem -= take
		}
		for rem > 0 {
			chunk := buf
			if int64(len(chunk)) > rem {
				chunk = chunk[:rem]
			}
			nr, rerr := zr.Read(chunk)
			if nr > 0 {
				sb.Write(chunk[:nr])
				rem -= int64(nr)
			}
			if rerr != nil {
				if rerr == io.EOF && rem == 0 {
					break
				}
				return "", false
			}
		}
		return sb.String(), true
	}
	if size <= fileContentMaxBytes && !headerOnly {
		content, ok := readFrom(size)
		if !ok {
			return batchedBlob{}, false
		}
		return batchedBlob{found: true, content: content, size: size}, true
	}
	sampleLen := min(size, int64(generatedHeaderSniff))
	sample, ok := readFrom(sampleLen)
	if !ok {
		return batchedBlob{}, false
	}
	return batchedBlob{
		found:        true,
		headerSample: sample,
		size:         size,
		tooLarge:     size > fileContentMaxBytes,
	}, true
}

// batchReadBlobs reads multiple git blobs in a single `git cat-file --batch` subprocess.
// Blobs larger than fileContentMaxBytes are streamed and discarded after sniffing their leading
// bytes (for generated-header detection) so memory stays bounded.
func batchReadBlobs(ctx context.Context, cwd string, specs []string, headerOnly map[string]bool) map[string]batchedBlob {
	return batchReadBlobsWithCache(ctx, cwd, "", nil, specs, headerOnly)
}

func batchReadBlobsWithCache(ctx context.Context, cwd, commonDir string, cache *blobObjectCache, specs []string, headerOnly map[string]bool) map[string]batchedBlob {
	if len(specs) == 0 {
		return nil
	}
	res := make(map[string]batchedBlob, len(specs))
	unique := make([]string, 0, len(specs))
	seen := make(map[string]struct{}, len(specs))
	for _, sp := range specs {
		if sp == "" || strings.ContainsAny(sp, "\n\r") {
			continue
		}
		if _, dup := seen[sp]; dup {
			continue
		}
		seen[sp] = struct{}{}
		wantHeaderOnly := headerOnly[sp]
		if cache != nil && !wantHeaderOnly && isHexOID(sp) {
			if b, ok := cache.get(commonDir, sp); ok {
				res[sp] = b
				continue
			}
		}
		if commonDir != "" && isHexOID(sp) {
			if b, ok := readLooseBlob(commonDir, sp, wantHeaderOnly); ok {
				res[sp] = b
				if cache != nil && !wantHeaderOnly {
					cache.set(commonDir, sp, b)
				}
				continue
			}
		}
		unique = append(unique, sp)
	}
	if len(unique) == 0 {
		return res
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, gitTimeout)
		defer cancel()
	}
	cmd := gitbin.Command(ctx, "--no-optional-locks", "cat-file", "--batch")
	cmd.Dir = cwd
	cmd.Env = gitEnv()
	cmd.WaitDelay = gitGrace
	procgroup.StopSession(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil
	}
	if err := cmd.Start(); err != nil {
		return nil
	}

	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		bw := catFileWriterPool.Get().(*bufio.Writer)
		bw.Reset(stdin)
		for _, sp := range unique {
			_, _ = bw.WriteString(sp)
			_ = bw.WriteByte('\n')
		}
		_ = bw.Flush()
		bw.Reset(nil)
		catFileWriterPool.Put(bw)
		_ = stdin.Close()
	}()

	br := catFileReaderPool.Get().(*bufio.Reader)
	br.Reset(stdout)
	defer func() {
		br.Reset(nil)
		catFileReaderPool.Put(br)
	}()
	readOK := true
	for _, sp := range unique {
		line, rerr := br.ReadString('\n')
		if rerr != nil {
			readOK = false
			break
		}
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if strings.HasSuffix(line, " missing") || strings.HasSuffix(line, " ambiguous") {
			res[sp] = batchedBlob{found: false}
			continue
		}
		// Expected: "<oid> <type> <size>"
		i1 := strings.IndexByte(line, ' ')
		if i1 < 0 {
			readOK = false
			break
		}
		rest := line[i1+1:]
		i2 := strings.IndexByte(rest, ' ')
		if i2 < 0 {
			readOK = false
			break
		}
		objType := rest[:i2]
		size, perr := strconv.ParseInt(rest[i2+1:], 10, 64)
		if perr != nil || size < 0 {
			readOK = false
			break
		}
		if objType != "blob" {
			if _, derr := io.CopyN(io.Discard, br, size+1); derr != nil {
				readOK = false
				break
			}
			res[sp] = batchedBlob{found: false}
			continue
		}
		if size <= fileContentMaxBytes && !headerOnly[sp] {
			content, rerr := readStringExact(br, size)
			if rerr != nil {
				readOK = false
				break
			}
			if _, rerr := br.ReadByte(); rerr != nil {
				readOK = false
				break
			}
			b := batchedBlob{found: true, content: content, size: size}
			res[sp] = b
			if cache != nil && isHexOID(sp) {
				cache.set(commonDir, sp, b)
			}
		} else {
			sampleLen := min(size, int64(generatedHeaderSniff))
			sample, rerr := readStringExact(br, sampleLen)
			if rerr != nil {
				readOK = false
				break
			}
			if _, derr := io.CopyN(io.Discard, br, size-sampleLen+1); derr != nil {
				readOK = false
				break
			}
			b := batchedBlob{
				found:        true,
				headerSample: sample,
				size:         size,
				tooLarge:     size > fileContentMaxBytes,
			}
			res[sp] = b
			if cache != nil && !headerOnly[sp] && isHexOID(sp) {
				cache.set(commonDir, sp, b)
			}
		}
	}
	if !readOK {
		_, _ = io.Copy(io.Discard, br)
	}
	<-writeDone
	waitErr := cmd.Wait()
	if !readOK || (waitErr != nil && !errors.Is(waitErr, exec.ErrWaitDelay)) {
		return nil
	}
	return res
}

// canBatchDiffPath reports whether p is simple printable ASCII that git never C-quotes in `diff --git` headers.
func canBatchDiffPath(p string) bool {
	if p == "" {
		return false
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c < 0x20 || c > 0x7e || c == '"' || c == '\\' {
			return false
		}
	}
	return true
}

// batchReadPatches fetches unified patches for a chunk of files in a single `git diff` subprocess
// and maps each section back to its file path. Any file that cannot be unambiguously matched is
// omitted from the returned map so the caller falls back to a single-file `git diff`.
func batchReadPatches(ctx context.Context, cwd string, spec diffSpec, ignoreWhitespace bool, files []protocol.CheckoutDiffFile) map[string]string {
	if len(files) <= 1 {
		return nil
	}
	args := make([]string, 0, len(spec.args)+len(files)*2+4)
	args = append(args, "--no-optional-locks")
	args = append(args, spec.args...)
	if ignoreWhitespace {
		args = append(args, "-w")
	}
	args = append(append(args, patchFlags...), "-M", "--")
	for i := range files {
		if files[i].OldPath != "" {
			args = append(args, rootPath(files[i].OldPath))
		}
		args = append(args, rootPath(files[i].Path))
	}

	out, err := runGit(ctx, cwd, args...)
	if err != nil || out == "" {
		return nil
	}
	return splitUnifiedPatchesForFiles(out, files)
}

// splitUnifiedPatchesForFiles maps each `diff --git` section to its destination file path
// without allocating per-file header key strings when paths contain no spaces.
func splitUnifiedPatchesForFiles(out string, files []protocol.CheckoutDiffFile) map[string]string {
	anySpace := false
	batchable := 0
	for i := range files {
		f := &files[i]
		oldP := f.Path
		if f.OldPath != "" {
			oldP = f.OldPath
		}
		if canBatchDiffPath(oldP) && canBatchDiffPath(f.Path) {
			batchable++
			if strings.IndexByte(oldP, ' ') >= 0 || strings.IndexByte(f.Path, ' ') >= 0 {
				anySpace = true
			}
		}
	}
	if batchable == 0 {
		return nil
	}
	if anySpace {
		headerToPath := make(map[string]string, batchable*2)
		for i := range files {
			f := &files[i]
			oldP := f.Path
			if f.OldPath != "" {
				oldP = f.OldPath
			}
			if canBatchDiffPath(oldP) && canBatchDiffPath(f.Path) {
				headerToPath["diff --git a/"+oldP+" b/"+f.Path] = f.Path
				headerToPath["diff --git "+oldP+" "+f.Path] = f.Path
			}
		}
		return splitUnifiedPatches(out, headerToPath)
	}

	// Fast zero-string-alloc path: no path contains spaces, so each header has exact format
	// "diff --git a/<old> b/<new>" or "diff --git <old> <new>".
	// Check files in sequential order first (matching git diff's output order) and build
	// expectedOld lazily only if an out-of-order or repeated patch header is encountered.
	var expectedOld map[string]string
	buildExpectedOld := func() map[string]string {
		if expectedOld != nil {
			return expectedOld
		}
		expectedOld = make(map[string]string, batchable)
		for i := range files {
			f := &files[i]
			oldP := f.Path
			if f.OldPath != "" {
				oldP = f.OldPath
			}
			if canBatchDiffPath(oldP) && canBatchDiffPath(f.Path) {
				expectedOld[f.Path] = oldP
			}
		}
		return expectedOld
	}
	patches := make(map[string]string, batchable)
	const prefix = "diff --git "
	const marker = "\ndiff --git "
	pos := 0
	if !strings.HasPrefix(out, prefix) {
		idx := strings.Index(out, marker)
		if idx < 0 {
			return patches
		}
		pos = idx + 1
	}
	fileIdx := 0
	for pos < len(out) {
		next := strings.Index(out[pos:], marker)
		var sec string
		if next < 0 {
			sec = out[pos:]
			pos = len(out)
		} else {
			sec = out[pos : pos+next+1]
			pos = pos + next + 1
		}
		if i := strings.Index(sec, "\n* Unmerged path "); i >= 0 {
			sec = sec[:i+1]
		}
		firstLine, _, _ := strings.Cut(sec, "\n")
		firstLine = strings.TrimSuffix(firstLine, "\r")
		if rest, ok := strings.CutPrefix(firstLine, prefix); ok {
			if lhs, rhs, ok := strings.Cut(rest, " "); ok && strings.IndexByte(rhs, ' ') < 0 {
				var oldP, newP string
				if strings.HasPrefix(lhs, "a/") && strings.HasPrefix(rhs, "b/") {
					oldP, newP = lhs[2:], rhs[2:]
				} else {
					oldP, newP = lhs, rhs
				}
				matched := false
				if expectedOld == nil {
					for fileIdx < len(files) {
						f := &files[fileIdx]
						fOld := f.Path
						if f.OldPath != "" {
							fOld = f.OldPath
						}
						if !canBatchDiffPath(fOld) || !canBatchDiffPath(f.Path) {
							fileIdx++
							continue
						}
						if f.Path == newP && fOld == oldP {
							matched = true
							fileIdx++
						}
						break
					}
				}
				if !matched {
					if wantOld, ok := buildExpectedOld()[newP]; ok && wantOld == oldP {
						matched = true
					}
				}
				if matched {
					// As in splitUnifiedPatches, a file that became a link, or the other way round, has two patches.
					if prev, exists := patches[newP]; exists {
						patches[newP] = prev + sec
					} else {
						patches[newP] = sec
					}
				}
			}
		}
	}
	return patches
}

// splitUnifiedPatches splits a multi-file `git diff` output at `diff --git ` boundaries
// (which can never appear inside hunks, since hunk lines start with ' ', '+', '-', or '\').
func splitUnifiedPatches(out string, headerToPath map[string]string) map[string]string {
	patches := make(map[string]string, len(headerToPath)/2)
	const marker = "\ndiff --git "
	pos := 0
	if !strings.HasPrefix(out, "diff --git ") {
		idx := strings.Index(out, marker)
		if idx < 0 {
			return patches
		}
		pos = idx + 1
	}
	for pos < len(out) {
		next := strings.Index(out[pos:], marker)
		var sec string
		if next < 0 {
			sec = out[pos:]
			pos = len(out)
		} else {
			sec = out[pos : pos+next+1]
			pos = pos + next + 1
		}
		// The note about a conflicted file stands between the patches and belongs to none.
		if i := strings.Index(sec, "\n* Unmerged path "); i >= 0 {
			sec = sec[:i+1]
		}
		firstLine, _, _ := strings.Cut(sec, "\n")
		firstLine = strings.TrimSuffix(firstLine, "\r")
		if p, ok := headerToPath[firstLine]; ok {
			// A file that became a link, or the other way round, has two patches: one takes the old away, one adds the new.
			patches[p] += sec
		}
	}
	return patches
}
