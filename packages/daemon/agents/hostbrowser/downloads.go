//go:build !js

package hostbrowser

import (
	"cmp"
	"context"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// maxFiles is how many files a tab may give; nobody is there to be asked about more.
	maxFiles = 10
	// maxKept is how much all files together may take on the disk.
	maxKept = 1 << 30
)

// download is a file that a page gave. It waits in run.files under its id until a session takes it, the tab is closed or the browser stops. Browser.mu guards it.
type download struct {
	id, name string
	bytes    int64
	state    string
}

// noteDownload follows the files that pages give. It is called from the browser's event loop, as noteTarget is.
func (b *Browser) noteDownload(ev any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch ev := ev.(type) {
	case *browser.EventDownloadWillBegin:
		t := b.tabOfFrameLocked(ev.FrameID)
		if t == nil || t.held {
			b.cancelLocked(ev.GUID)
			return
		}
		if len(t.files) >= maxFiles {
			t.held = true
			b.cancelLocked(ev.GUID)
			return
		}
		t.files = append(t.files, &download{id: ev.GUID, name: fileName(ev.SuggestedFilename), state: protocol.BrowserDownloadRunning})
	case *browser.EventDownloadProgress:
		var f *download
		var kept int64
		for _, t := range b.tabs {
			for _, o := range t.files {
				kept += o.bytes
				if o.id == ev.GUID {
					f = o
				}
			}
		}
		if f == nil || f.state != protocol.BrowserDownloadRunning {
			// One that was refused can be there before it is canceled.
			if ev.State == browser.DownloadProgressStateCompleted && (f == nil || f.state == protocol.BrowserDownloadFailed) {
				b.forgetFileLocked(ev.GUID)
			}
			return
		}
		size := int64(max(ev.ReceivedBytes, ev.TotalBytes))
		kept += size - f.bytes
		f.bytes = size
		switch {
		case ev.State == browser.DownloadProgressStateCanceled || size > protocol.BrowserDownloadMaxBytes || kept > maxKept:
			f.state, f.bytes = protocol.BrowserDownloadFailed, 0
			b.cancelLocked(ev.GUID)
			b.forgetFileLocked(f.id)
		case ev.State == browser.DownloadProgressStateCompleted:
			f.state = protocol.BrowserDownloadFinished
		}
	}
}

// tabOfFrameLocked is the tab whose page has a frame. What a window gives that was opened only for the file, belongs to the tab that opened it.
func (b *Browser) tabOfFrameLocked(frame cdp.FrameID) *tab {
	top := cmp.Or(b.frames[frame], target.ID(frame))
	i := slices.IndexFunc(b.tabs, func(t *tab) bool { return t.target == top })
	if i < 0 {
		return nil
	}
	if t := b.tabs[i]; t.ctx != nil || !slices.Contains(b.tabs, t.opener) {
		return t
	}
	return b.tabs[i].opener
}

// noteFrame keeps which page the frames in it belong to, since a download names only its frame.
func (b *Browser) noteFrame(ev any, top target.ID) {
	switch ev := ev.(type) {
	case *page.EventFrameAttached:
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.frames == nil {
			b.frames = map[cdp.FrameID]target.ID{}
		}
		b.frames[ev.FrameID] = top
	case *page.EventFrameDetached:
		// A frame that moves to another process goes on.
		if ev.Reason != page.FrameDetachedReasonSwap {
			b.mu.Lock()
			defer b.mu.Unlock()
			delete(b.frames, ev.FrameID)
		}
	}
}

func (b *Browser) cancelLocked(id string) {
	r := b.run
	if r == nil {
		return
	}
	// The event loop that called must go on for the answer.
	go func() {
		ctx, cancel := context.WithTimeout(r.ctx, 5*time.Second)
		defer cancel()
		_, _ = chromedp.CallBrowser(ctx, browser.CancelDownload, browser.CancelDownloadParams{GUID: id})
	}()
}

func (b *Browser) forgetFileLocked(id string) {
	if r := b.run; r != nil {
		go func() { _ = os.Remove(filepath.Join(r.files, id)) }()
	}
}

// endDownloadsLocked marks the files as failed that no session has taken when the browser stops, because they go with it.
func (b *Browser) endDownloadsLocked() {
	b.frames = nil
	for _, t := range b.tabs {
		for _, f := range t.files {
			f.state, f.bytes = protocol.BrowserDownloadFailed, 0
		}
	}
}

// fileName keeps a name that a site gave from being a path or from steering a terminal.
func fileName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, strings.TrimSpace(name))
	if r := []rune(name); len(r) > 150 {
		name = string(r[len(r)-150:])
	}
	if strings.Trim(name, ". ") == "" {
		return "download"
	}
	return name
}

// listDownloads answers which files a tab gave, once there is one and none is on its way any more, or when the time is up.
func (b *Browser) listDownloads(t *tab, req protocol.BrowserAutomationRequest) protocol.BrowserAutomationResponse {
	wait := time.Duration(req.Command.TimeoutMs) * time.Millisecond
	if wait <= 0 {
		wait = protocol.BrowserWaitDefaultTimeoutMs * time.Millisecond
	}
	for deadline := time.Now().Add(wait); ; time.Sleep(100 * time.Millisecond) {
		res := protocol.BrowserAutomationResult{Command: req.Command.Command, BrowserID: t.id}
		running := false
		b.mu.Lock()
		res.Truncated = t.held
		for _, f := range slices.Backward(t.files) {
			running = running || f.state == protocol.BrowserDownloadRunning
			res.Downloads = append(res.Downloads, protocol.BrowserDownloadInfo{DownloadID: f.id, Name: f.name, Bytes: f.bytes, State: f.state})
		}
		b.mu.Unlock()
		if len(res.Downloads) > 0 && !running || time.Now().After(deadline) {
			return protocol.BrowserSuccess(req.RequestID, res)
		}
	}
}

// takeDownload answers a part of a file that a tab gave.
func (b *Browser) takeDownload(t *tab, req protocol.BrowserAutomationRequest) protocol.BrowserAutomationResponse {
	cmd := req.Command
	fail := func(msg string, retryable bool) protocol.BrowserAutomationResponse {
		return protocol.BrowserFailure(req.RequestID, protocol.BrowserErrUnknown, msg, retryable)
	}
	b.mu.Lock()
	var f download
	if i := slices.IndexFunc(t.files, func(f *download) bool { return f.id == cmd.DownloadID }); i >= 0 {
		f = *t.files[i]
	}
	r := b.run
	b.mu.Unlock()
	switch f.state {
	case "":
		return fail("This tab gave no download with the ID "+cmd.DownloadID+". Call browser_downloads.", false)
	case protocol.BrowserDownloadFinished:
		if r != nil {
			break
		}
		return fail("The browser stopped, and the download "+strconv.Quote(f.name)+" is gone. Download it again.", false)
	default:
		return fail("The download "+strconv.Quote(f.name)+" is "+f.state+", not finished.", f.state == protocol.BrowserDownloadRunning)
	}
	part, size, err := readPart(filepath.Join(r.files, f.id), int64(cmd.Offset))
	if err != nil {
		return fail("The download "+strconv.Quote(f.name)+" cannot be read: "+err.Error(), false)
	}
	return protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{Command: cmd.Command, BrowserID: t.id, Offset: cmd.Offset, FileBytes: size, DataBase64: base64.StdEncoding.EncodeToString(part)})
}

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
	part, err := io.ReadAll(io.NewSectionReader(f, offset, protocol.BrowserDownloadPartBytes))
	return part, info.Size(), err
}
