package state

import (
	"encoding/base64"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionDownloads is where files wait that came while a session worked in the tab, a folder for each. The session's tools take them from there into its own folder.
func (b *BrowserState) sessionDownloads() string {
	return filepath.Join(b.app.Scope.DataDir(), "session-downloads")
}

// sessionIn returns the session that works in tab id during its turn, "" when none does (untracked).
func (b *BrowserState) sessionIn(id string) string {
	uses := b.uses.GetUntracked()
	for _, session := range slices.Sorted(maps.Keys(uses)) {
		if uses[session].tab == id {
			return session
		}
	}
	return ""
}

// downloadsFor lists what tab id gave to a session, the newest first, and whether its page is held back from giving more (untracked).
func (b *BrowserState) downloadsFor(sessionID, id string) (list []BrowserDownload, held bool) {
	for _, d := range b.Downloads.GetUntracked() {
		if d.TabID == id && d.SessionID != "" && d.SessionID == sessionID {
			list = append(list, d)
		}
	}
	return list, b.given[id] > downloadsUnasked
}

// listDownloads answers which files a tab gave to the session, once there is one and none is on its way any more, or when the time is up.
func (b *BrowserState) listDownloads(req protocol.BrowserAutomationRequest) {
	wait := time.Duration(req.Command.TimeoutMs) * time.Millisecond
	if wait <= 0 {
		wait = protocol.BrowserWaitDefaultTimeoutMs * time.Millisecond
	}
	type answer struct {
		list []BrowserDownload
		held bool
	}
	for deadline := time.Now().Add(wait); ; time.Sleep(100 * time.Millisecond) {
		now, answered := onUI(b, time.Second, func() answer {
			list, held := b.downloadsFor(req.SessionID, req.Command.BrowserID)
			return answer{list, held}
		})
		running := slices.ContainsFunc(now.list, func(d BrowserDownload) bool { return d.State == core.WebDownloadStarted })
		if answered && (len(now.list) > 0 && !running || now.held && !running) || time.Now().After(deadline) {
			res := protocol.BrowserAutomationResult{Command: req.Command.Command, BrowserID: req.Command.BrowserID, Truncated: now.held}
			for _, d := range now.list {
				res.Downloads = append(res.Downloads, protocol.BrowserDownloadInfo{DownloadID: d.ID, Name: d.Name, Bytes: d.Bytes, State: downloadState(d.State)})
			}
			b.reply(protocol.BrowserSuccess(req.RequestID, res))
			return
		}
	}
}

func downloadState(s core.WebDownloadState) string {
	switch s {
	case core.WebDownloadFinished:
		return protocol.BrowserDownloadFinished
	case core.WebDownloadFailed:
		return protocol.BrowserDownloadFailed
	}
	return protocol.BrowserDownloadRunning
}

// takeDownloadPart answers a part of a file a tab gave to the session.
func (b *BrowserState) takeDownloadPart(req protocol.BrowserAutomationRequest) {
	cmd := req.Command
	list, _ := b.downloadsFor(req.SessionID, cmd.BrowserID)
	i := slices.IndexFunc(list, func(d BrowserDownload) bool { return d.ID == cmd.DownloadID })
	if i < 0 {
		b.reply(protocol.BrowserFailure(req.RequestID, protocol.BrowserErrUnknown, "This tab gave this session no download with the ID "+cmd.DownloadID+". Call browser_downloads.", false))
		return
	}
	d := list[i]
	if d.State != core.WebDownloadFinished {
		b.reply(protocol.BrowserFailure(req.RequestID, protocol.BrowserErrUnknown, "The download "+strconv.Quote(d.Name)+" is "+downloadState(d.State)+", not finished.", d.State == core.WebDownloadStarted))
		return
	}
	go func() {
		part, size, err := readPart(d.Path, int64(cmd.Offset))
		if err != nil {
			b.reply(protocol.BrowserFailure(req.RequestID, protocol.BrowserErrUnknown, "The download "+strconv.Quote(d.Name)+" cannot be read: "+err.Error(), false))
			return
		}
		b.reply(protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{Command: cmd.Command, BrowserID: cmd.BrowserID, Offset: cmd.Offset, FileBytes: size, DataBase64: base64.StdEncoding.EncodeToString(part)}))
	}()
}

// readPart reads a file from byte offset on, protocol.BrowserDownloadPartBytes at most, and says how large the whole file is.
func readPart(path string, offset int64) ([]byte, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, errors.New("it is not a file")
	}
	part, err := io.ReadAll(io.NewSectionReader(f, offset, protocol.BrowserDownloadPartBytes))
	return part, info.Size(), err
}
