//go:build (darwin && !ios) || (linux && !android) || windows

package office

import (
	"bufio"
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strconv"
)

// Note: formulas are calculated in a process of their own, see .agents/notes/implemented/architecture/2027-01-02-formulas-are-calculated-in-a-process-of-their-own.md

const (
	// formulasEnv makes a program the one that calculates formulas, see AnswerFormulas.
	formulasEnv = "KAJI_ANSWER_FORMULAS"
	// processMemory is how much memory calculating the formulas of a workbook may take, with the workbook itself.
	processMemory = 2 << 30
	// maxResult and maxResults bound the bytes of one result and of all of a workbook, as they are written between the processes. Excel keeps 32,767 characters in a cell.
	maxResult  = 1 << 20
	maxResults = 64 << 20
)

// formulasRequest is what the process that calculates reads first. Size bytes with the workbook follow.
type formulasRequest struct {
	Edits Edits
	Cells []cellRef
	Raw   bool
	Size  int
}

// program is the file of this program as it was when it started, once AnswerFormulas ran. Without it nothing is calculated: starting a program that does not call AnswerFormulas would open the app a second time.
var program struct {
	path string
	info os.FileInfo
}

// AnswerFormulas makes this process the one that calculates the formulas of a workbook for the Kaji that started it. It reports false in every other process. Each program that opens workbooks calls it in main before anything else; in one that does not, formulas without a saved result show as their text.
func AnswerFormulas() bool {
	if os.Getenv(formulasEnv) == "" {
		path, err := os.Executable()
		if runtime.GOOS == "linux" {
			// The running file, also after an update has put another in its place.
			path, err = "/proc/self/exe", nil
		}
		if err == nil {
			program.path, program.info = path, fileInfo(path)
		}
		return false
	}
	if err := answerFormulas(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "calculating formulas:", err)
		os.Exit(1)
	}
	return true
}

// fileInfo identifies the file at path for os.SameFile, nil when it cannot. Of a file that is not open, Windows would look up the identity only when it is compared.
func fileInfo(path string) os.FileInfo {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	return info
}

// ownProgram returns the path that starts this same program again.
func ownProgram() (string, error) {
	if program.path == "" {
		return "", errors.New("the program does not call office.AnswerFormulas")
	}
	// Another version may calculate differently, or open its window.
	if now := fileInfo(program.path); program.info == nil || now == nil || !os.SameFile(program.info, now) {
		return "", errors.New("the file of the program was replaced")
	}
	return program.path, nil
}

// answerFormulas calculates what in asks for and writes a line for each cell in turn: the quoted result, or nothing when there is none. It ends the process when in does, since then the app is gone.
func answerFormulas(in io.Reader, out io.Writer) error {
	// Before anything of the workbook is read. Without the limit nothing is calculated.
	if err := boundMemory(); err != nil {
		return err
	}
	// The collector works harder before the limit ends the process.
	debug.SetMemoryLimit(processMemory / 4 * 3)
	r := bufio.NewReader(in)
	var req formulasRequest
	if err := gob.NewDecoder(r).Decode(&req); err != nil {
		return err
	}
	data := make([]byte, req.Size)
	if _, err := io.ReadFull(r, data); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(io.Discard, r)
		os.Exit(1)
	}()
	b, err := openWorkbook(data, req.Edits)
	if err != nil {
		return err
	}
	var line []byte
	for _, c := range req.Cells {
		line = line[:0]
		if text, ok := formulaResult(b.file, c, req.Raw); ok && len(text) < maxResult {
			// The scanner that reads it needs room for the line and one byte more.
			if line = strconv.AppendQuote(line, text); len(line) > maxResult-2 {
				line = line[:0]
			}
		}
		line = append(line, '\n')
		// One at a time, so that the app has every result there is when the next formula does not end.
		if _, err := out.Write(line); err != nil {
			return err
		}
	}
	return nil
}

// calculate works out cells until ctx ends and gives show each result with the index of its cell. It happens in another process, since that one can be ended whatever a formula does. What goes wrong there leaves the cells without a result: calculating them here instead would put the app at risk.
func (b *workbook) calculate(ctx context.Context, cells []cellRef, raw bool, show func(i int, text string)) {
	if len(cells) == 0 || ctx.Err() != nil {
		return
	}
	if done, err := b.askForResults(ctx, cells, raw, show); err != nil {
		slog.Warn("formulas of a workbook show without a result", "calculated", done, "formulas", len(cells), "err", err)
	}
}

// askForResults returns how many cells were answered, and why not all were. The process it starts has ended when it returns.
func (b *workbook) askForResults(ctx context.Context, cells []cellRef, raw bool, show func(i int, text string)) (done int, err error) {
	path, err := ownProgram()
	if err != nil {
		return 0, err
	}
	var head bytes.Buffer
	if err := gob.NewEncoder(&head).Encode(formulasRequest{Edits: b.edits, Cells: cells, Raw: raw, Size: len(b.rawData)}); err != nil {
		return 0, err
	}
	process, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(process, path)
	cmd.Env = append(os.Environ(), formulasEnv+"=1")
	hideWindow(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	// The pipe stays open after the workbook: its end tells the process that the app is gone. Wait closes it, which also ends a write that nobody reads.
	go func() {
		if _, err := in.Write(head.Bytes()); err == nil {
			_, _ = in.Write(b.rawData)
		}
	}()
	done, bad := readResults(out, len(cells), show)
	if bad != nil || done == len(cells) {
		stop()
	}
	ended := cmd.Wait()
	switch {
	case done == len(cells):
		return done, nil
	case bad != nil:
		return done, bad
	case ctx.Err() != nil:
		return done, ctx.Err()
	case ended != nil:
		return done, ended
	}
	return done, io.ErrUnexpectedEOF
}

// readResults gives show the results in what answerFormulas wrote for the given number of cells, and returns how many cells it read. The process that wrote them has worked on a file from anywhere, so nothing it writes is taken on trust.
func readResults(r io.Reader, cells int, show func(i int, text string)) (done int, err error) {
	lines := bufio.NewScanner(r)
	lines.Buffer(nil, maxResult)
	size := 0
	for done < cells && lines.Scan() {
		line := lines.Text()
		if size += len(line); size > maxResults {
			return done, errors.New("the results are too large")
		}
		if line != "" {
			text, err := strconv.Unquote(line)
			if err != nil || line[0] != '"' {
				return done, errors.New("a result is not written as one")
			}
			show(done, text)
		}
		done++
	}
	return done, lines.Err()
}
