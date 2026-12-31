//go:build !js

package hostbrowser

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/yldm-ai/kaji/packages/daemon/agents/browserauto"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxPictureHeight is the tallest page Chrome draws into one picture.
const maxPictureHeight = 16384

// Do runs one browser command and returns its answer. session is whose pages, cookies and files the command may use; no session reaches those of another one.
func (b *Browser) Do(req protocol.BrowserAutomationRequest, session string) protocol.BrowserAutomationResponse {
	defer b.begin(session)()
	cmd := req.Command
	fail := func(code, msg string, retryable bool) protocol.BrowserAutomationResponse {
		return protocol.BrowserFailure(req.RequestID, code, msg, retryable)
	}
	may := func(t *tab) bool {
		return (req.WorkspaceID == "" || t.workspace == req.WorkspaceID) && t.session == session
	}
	switch cmd.Command {
	case protocol.BrowserCmdListTabs:
		b.refreshTitles()
		tabs := []protocol.BrowserTabInfo{}
		b.mu.Lock()
		for _, t := range b.tabs {
			if may(t) {
				tabs = append(tabs, protocol.BrowserTabInfo{BrowserID: t.id, WorkspaceID: t.workspace, URL: t.url, Title: t.title})
			}
		}
		b.mu.Unlock()
		return protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{Command: cmd.Command, Tabs: tabs})
	case protocol.BrowserCmdNewTab:
		return b.newTab(req, session)
	}
	b.mu.Lock()
	i := slices.IndexFunc(b.tabs, func(t *tab) bool { return t.id == cmd.BrowserID && may(t) })
	if i < 0 {
		b.mu.Unlock()
		return fail(protocol.BrowserErrTabNotFound, "No browser tab found for ID: "+cmd.BrowserID, false)
	}
	t := b.tabs[i]
	t.used = time.Now()
	if cmd.Command == protocol.BrowserCmdCloseTab {
		b.dropLocked(t)
		b.mu.Unlock()
		return protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{Command: cmd.Command, BrowserID: t.id})
	}
	b.mu.Unlock()
	switch cmd.Command {
	case protocol.BrowserCmdDownloads:
		return b.listDownloads(t, req)
	case protocol.BrowserCmdTakeDownload:
		return b.takeDownload(t, req)
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if err := b.open(t, cmd.Command != protocol.BrowserCmdNavigate); err != nil {
		return fail(protocol.BrowserErrNoHost, sentence(err), false)
	}
	watched := cmd.Command != protocol.BrowserCmdScreenshot
	if watched {
		_, err := b.eval(t, browserauto.BeginCommandScript, 3*time.Second)
		watched = err == nil
	}
	resp := b.onPage(t, req)
	if watched {
		if raw, err := b.eval(t, browserauto.EndCommandScript, 2*time.Second); err == nil {
			resp.Dialogs = browserauto.ParseDialogs(raw)
		}
	}
	return resp
}

func (b *Browser) newTab(req protocol.BrowserAutomationRequest, session string) protocol.BrowserAutomationResponse {
	t, err := b.addTab(req.WorkspaceID, session)
	if err != nil {
		return protocol.BrowserFailure(req.RequestID, protocol.BrowserErrDenied, sentence(err), false)
	}
	t.mu.Lock()
	if err := b.open(t, false); err != nil {
		t.mu.Unlock()
		b.mu.Lock()
		b.dropLocked(t)
		b.mu.Unlock()
		return protocol.BrowserFailure(req.RequestID, protocol.BrowserErrNoHost, sentence(err), false)
	}
	address := req.Command.URL
	if address == "" || address == blank {
		address = blank
		t.mu.Unlock()
	} else {
		b.mu.Lock()
		t.url = address
		b.mu.Unlock()
		// The tab is there at once, and the next command waits for its page.
		done := b.begin(session)
		go func() {
			defer done()
			defer t.mu.Unlock()
			_ = b.load(t, address, chromedp.Navigate(address))
		}()
	}
	return protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{Command: req.Command.Command, BrowserID: t.id, WorkspaceID: t.workspace, URL: address})
}

func sentence(err error) string {
	s := strings.TrimSpace(err.Error())
	if s == "" {
		return s
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

// onPage runs a command in the live page of t, which the caller has locked.
func (b *Browser) onPage(t *tab, req protocol.BrowserAutomationRequest) protocol.BrowserAutomationResponse {
	cmd := req.Command
	ok := func(r protocol.BrowserAutomationResult) protocol.BrowserAutomationResponse {
		r.Command, r.BrowserID = cmd.Command, t.id
		return protocol.BrowserSuccess(req.RequestID, r)
	}
	fail := func(code, msg string, retryable bool) *protocol.BrowserAutomationResponse {
		f := protocol.BrowserFailure(req.RequestID, code, msg, retryable)
		return &f
	}
	pageErr := func(err error) *protocol.BrowserAutomationResponse {
		if errors.Is(err, errTabClosed) {
			return fail(protocol.BrowserErrTabClosed, "Browser tab "+t.id+" has been closed", false)
		}
		return fail(protocol.BrowserErrUnknown, err.Error(), false)
	}
	notLoaded := func() *protocol.BrowserAutomationResponse {
		b.mu.Lock()
		defer b.mu.Unlock()
		if t.failed == "" {
			return nil
		}
		return fail(protocol.BrowserErrLoadFailed, "The page "+t.url+" could not be loaded: "+t.failed, true)
	}
	into := func(script string, timeout time.Duration, out any) *protocol.BrowserAutomationResponse {
		raw, err := b.eval(t, script, timeout)
		if err == nil {
			err = json.Unmarshal([]byte(raw), out)
		}
		if err != nil {
			return pageErr(err)
		}
		return nil
	}
	stale := func(ref string) *protocol.BrowserAutomationResponse {
		return fail(protocol.BrowserErrStaleRef, browserauto.StaleRefMessage(ref), false)
	}
	resolveRef := func(ref string) (string, *protocol.BrowserAutomationResponse) {
		if ref == "" {
			return "", nil
		}
		expr, found := b.refs.ResolveExpression(t.id, ref)
		if !found {
			return "", stale(ref)
		}
		return expr, nil
	}
	resolve := func() (string, *protocol.BrowserAutomationResponse) { return resolveRef(cmd.Ref) }
	actionableRef := func(expr, ref string, editable bool) (a browserauto.Actionability, f *protocol.BrowserAutomationResponse) {
		if f = into(browserauto.ActionabilityScript(expr, editable, 5000), 8*time.Second, &a); f != nil || a.OK {
			return a, f
		}
		if a.Reason == "stale_ref" {
			return a, stale(ref)
		}
		return a, fail(protocol.BrowserErrTimeout, fmt.Sprintf("Browser element %s never became actionable: %s.", ref, a.Detail), true)
	}
	actionable := func(expr string, editable bool) (browserauto.Actionability, *protocol.BrowserAutomationResponse) {
		return actionableRef(expr, cmd.Ref, editable)
	}
	runRef := func(script string) *protocol.BrowserAutomationResponse {
		var r browserauto.RefResult
		if f := into(script, 8*time.Second, &r); f != nil || r.OK {
			return f
		}
		if r.Reason == "stale_ref" {
			return stale(cmd.Ref)
		}
		return fail(protocol.BrowserErrUnsupported, "Browser element "+cmd.Ref+": "+r.Detail+".", false)
	}
	// unpaid refuses a step that would pay, nil when it does not. The app asks the user first, and here nobody is there to ask. script finds out about the element.
	unpaid := func(script string) *protocol.BrowserAutomationResponse {
		var facts browserauto.PaymentFacts
		if f := into(script, 3*time.Second, &facts); f != nil {
			f.Error.Message = "The command did not run, because Kaji could not check whether it pays: " + f.Error.Message
			return f
		}
		if !facts.OK {
			return stale(cmp.Or(cmd.Ref, cmd.SourceRef))
		}
		p, pays := browserauto.PaymentOf(facts.URL, facts, cmd.Command == protocol.BrowserCmdEvaluate)
		if !pays {
			return nil
		}
		what := "This step"
		if p.Label != "" {
			what = fmt.Sprintf("Pressing %q", p.Label)
		}
		return fail(protocol.BrowserErrDenied, what+" would pay at "+p.Host+", so it did not run: nobody can approve a payment in the browser of this host. Tell the user, who can pay themselves or have it done in the browser of the Kaji app.", false)
	}
	do := func(steps ...chromedp.Action[chromedp.Void]) *protocol.BrowserAutomationResponse {
		b.mu.Lock()
		parent := t.ctx
		b.mu.Unlock()
		if parent == nil {
			return pageErr(errTabClosed)
		}
		ctx, cancel := context.WithTimeout(parent, 8*time.Second)
		defer cancel()
		if err := chromedp.Do(ctx, steps...); err != nil {
			// The page can be detached a moment before its context ends.
			if parent.Err() == nil && !errors.Is(err, chromedp.ErrTargetDetached) {
				return pageErr(err)
			}
			if b.closedItself(t) {
				// The input did what it was for, as a button does that closes its window. An error would have the session press it once more.
				return nil
			}
			return pageErr(errTabClosed)
		}
		// The page gets a moment to follow the input before the next step reads it.
		time.Sleep(60 * time.Millisecond)
		return nil
	}

	switch cmd.Command {
	case protocol.BrowserCmdNavigate:
		if err := b.load(t, cmd.URL, chromedp.Navigate(cmd.URL)); err != nil {
			return *pageErr(err)
		}
		if f := notLoaded(); f != nil {
			return *f
		}
		return ok(protocol.BrowserAutomationResult{URL: cmd.URL})

	case protocol.BrowserCmdSnapshot:
		if f := notLoaded(); f != nil {
			return *f
		}
		raw, err := b.eval(t, browserauto.SnapshotScript, 10*time.Second)
		if err != nil {
			return *pageErr(err)
		}
		snap, err := browserauto.ParseSnapshot(raw)
		if err != nil {
			return *fail(protocol.BrowserErrUnknown, err.Error(), true)
		}
		b.refs.Set(t.id, snap.Refs)
		return ok(protocol.BrowserAutomationResult{
			WorkspaceID: t.workspace, URL: snap.URL, Title: snap.Title, Format: "aria-yaml", Snapshot: snap.Text, Truncated: snap.Truncated,
			Stats: &protocol.BrowserSnapshotStats{NodeCount: snap.NodeCount, RefCount: snap.RefCount, TextLength: len(snap.Text), IframeCount: snap.IframeCount, MaxDepth: snap.MaxDepth},
		})

	case protocol.BrowserCmdRead:
		if f := notLoaded(); f != nil {
			return *f
		}
		expr, f := resolve()
		if f != nil {
			return *f
		}
		var read browserauto.Page
		if f := into(browserauto.ReadScript(expr, cmd.Whole), 10*time.Second, &read); f != nil {
			return *f
		}
		if !read.OK {
			return *stale(cmd.Ref)
		}
		md, err := read.Markdown()
		if err != nil {
			return *fail(protocol.BrowserErrUnknown, "The page could not be turned into Markdown: "+err.Error(), false)
		}
		part, length, next := browserauto.MarkdownPart(md, cmd.Offset)
		return ok(protocol.BrowserAutomationResult{
			WorkspaceID: t.workspace, URL: read.URL, Title: read.Title, Format: "markdown",
			Markdown: part, Offset: cmd.Offset, Length: length, Next: next, Truncated: read.Truncated && next == 0,
		})

	case protocol.BrowserCmdClick:
		expr, f := resolve()
		if f != nil {
			return *f
		}
		a, f := actionable(expr, false)
		if f != nil {
			return *f
		}
		if f := unpaid(browserauto.PaymentScript(expr, true, a.X, a.Y, false, false)); f != nil {
			return *f
		}
		if f := do(click(a.X, a.Y, cmd.Button, cmd.DoubleClick, cmd.Modifiers)...); f != nil {
			return *f
		}
		return ok(protocol.BrowserAutomationResult{Ref: cmd.Ref, X: &a.X, Y: &a.Y})

	case protocol.BrowserCmdFill:
		expr, f := resolve()
		if f != nil {
			return *f
		}
		if _, f := actionable(expr, true); f != nil {
			return *f
		}
		if f := runRef(browserauto.FillScript(expr, cmd.Value)); f != nil {
			return *f
		}
		return ok(protocol.BrowserAutomationResult{Ref: cmd.Ref})

	case protocol.BrowserCmdType, protocol.BrowserCmdKeypress:
		r := protocol.BrowserAutomationResult{Ref: cmd.Ref}
		step := typeText(cmd.Text)
		if cmd.Command == protocol.BrowserCmdKeypress {
			keys, known := keyOf(cmd.Key)
			if !known {
				return *fail(protocol.BrowserErrUnsupported, "There is no key "+cmd.Key+". Use a name such as Enter, Escape, Tab, Space, Backspace or ArrowDown, or one character.", false)
			}
			r.Key, step = cmd.Key, chromedp.KeyEvent(keys)
		}
		if cmd.Ref != "" {
			expr, f := resolve()
			if f != nil {
				return *f
			}
			a, f := actionable(expr, cmd.Command == protocol.BrowserCmdType)
			if f != nil {
				return *f
			}
			if f := runRef(browserauto.FocusScript(expr)); f != nil {
				return *f
			}
			r.X, r.Y = &a.X, &a.Y
		}
		// Enter and Space press what has the keyboard, and Enter sends its form. Typed text can hold a line break.
		key := strings.ToLower(cmd.Key)
		space := key == " " || key == "space"
		if space || key == "enter" || key == "return" || strings.ContainsAny(cmd.Key+cmd.Text, "\r\n") {
			if f := unpaid(browserauto.PaymentScript("", false, 0, 0, !space, false)); f != nil {
				return *f
			}
		}
		if f := do(step); f != nil {
			return *f
		}
		return ok(r)

	case protocol.BrowserCmdScreenshot:
		if f := notLoaded(); f != nil {
			return *f
		}
		data, cut, err := b.picture(t, cmd.FullPage)
		if err != nil {
			return *fail(protocol.BrowserErrNoFrame, "The browser tab produced no frame: "+err.Error(), true)
		}
		data, w, h, cropped, err := browserauto.CropPNGWithin(data, protocol.BrowserScreenshotMaxBytes)
		if err != nil {
			return *fail(protocol.BrowserErrNoFrame, "The browser tab produced no frame: "+err.Error(), true)
		}
		return ok(protocol.BrowserAutomationResult{MimeType: "image/png", DataBase64: base64.StdEncoding.EncodeToString(data), Width: w, Height: h, Truncated: cut || cropped})

	case protocol.BrowserCmdBack, protocol.BrowserCmdForward, protocol.BrowserCmdReload:
		action := chromedp.Reload()
		if cmd.Command != protocol.BrowserCmdReload {
			history, err := b.history(t)
			if err != nil {
				return *pageErr(err)
			}
			action = chromedp.NavigateBack()
			if cmd.Command == protocol.BrowserCmdBack && history.CurrentIndex <= 0 {
				return *fail(protocol.BrowserErrDenied, "There is no history to go back to in this tab.", false)
			}
			if cmd.Command == protocol.BrowserCmdForward {
				if history.CurrentIndex >= int64(len(history.Entries))-1 {
					return *fail(protocol.BrowserErrDenied, "There is no forward history in this tab.", false)
				}
				action = chromedp.NavigateForward()
			}
		}
		b.mu.Lock()
		address := t.url
		b.mu.Unlock()
		if err := b.load(t, address, action); err != nil {
			return *pageErr(err)
		}
		if f := notLoaded(); f != nil {
			return *f
		}
		return ok(protocol.BrowserAutomationResult{})

	case protocol.BrowserCmdResize:
		if f := do(chromedp.EmulateViewport(int64(cmd.Width), int64(cmd.Height))); f != nil {
			return *f
		}
		b.mu.Lock()
		t.width, t.height = cmd.Width, cmd.Height
		b.mu.Unlock()
		return ok(protocol.BrowserAutomationResult{Width: cmd.Width, Height: cmd.Height})

	case protocol.BrowserCmdDialog:
		var given bool
		if f := into(browserauto.AnswerDialogScript(cmd.Accept, cmd.Text), 3*time.Second, &given); f != nil {
			return *f
		}
		if !given {
			return *fail(protocol.BrowserErrUnsupported, "The dialogs of this page cannot be answered. Reload it with browser_reload and try again.", false)
		}
		return ok(protocol.BrowserAutomationResult{Accept: cmd.Accept})

	case protocol.BrowserCmdSelect:
		expr, f := resolve()
		if f != nil {
			return *f
		}
		if f := runRef(browserauto.SelectScript(expr, cmd.Value)); f != nil {
			return *f
		}
		return ok(protocol.BrowserAutomationResult{Ref: cmd.Ref, Value: cmd.Value})

	case protocol.BrowserCmdHover:
		expr, f := resolve()
		if f != nil {
			return *f
		}
		a, f := actionable(expr, false)
		if f != nil {
			return *f
		}
		if f := do(chromedp.MouseEvent(chromedp.MouseMoved, a.X, a.Y)); f != nil {
			return *f
		}
		return ok(protocol.BrowserAutomationResult{Ref: cmd.Ref, X: &a.X, Y: &a.Y})

	case protocol.BrowserCmdDrag:
		src, f := resolveRef(cmd.SourceRef)
		if f != nil {
			return *f
		}
		dst, f := resolveRef(cmd.TargetRef)
		if f != nil {
			return *f
		}
		from, f := actionableRef(src, cmd.SourceRef, false)
		if f != nil {
			return *f
		}
		to, f := actionableRef(dst, cmd.TargetRef, false)
		if f != nil {
			return *f
		}
		if f := unpaid(browserauto.PaymentScript(src, true, from.X, from.Y, false, false)); f != nil {
			return *f
		}
		// Chrome hands an element that is draggable to the desktop, which the mouse of a command does not reach.
		var native bool
		if f := into("(() => { const el = "+src+"; return !!(el && el.closest && el.closest('[draggable=true], a[href], img')); })()", 3*time.Second, &native); f != nil {
			return *f
		}
		if native {
			f = runRef(browserauto.DragScript(src, dst, from.X, from.Y, to.X, to.Y))
		} else {
			f = do(drag(from.X, from.Y, to.X, to.Y)...)
		}
		if f != nil {
			return *f
		}
		return ok(protocol.BrowserAutomationResult{SourceRef: cmd.SourceRef, TargetRef: cmd.TargetRef})

	case protocol.BrowserCmdScroll:
		expr, f := resolve()
		if f != nil {
			return *f
		}
		var r browserauto.RefResult
		if f := into(browserauto.ScrollScript(expr, cmd.DeltaX, cmd.DeltaY), 5*time.Second, &r); f != nil {
			return *f
		}
		if !r.OK {
			return *stale(cmd.Ref)
		}
		res := protocol.BrowserAutomationResult{Ref: cmd.Ref, DeltaX: cmd.DeltaX, DeltaY: cmd.DeltaY}
		var p struct{ X, Y float64 }
		if r.Detail != "" && json.Unmarshal([]byte(r.Detail), &p) == nil {
			res.X, res.Y = &p.X, &p.Y
		}
		return ok(res)

	case protocol.BrowserCmdUpload:
		if len(cmd.Files) == 0 {
			return *fail(protocol.BrowserErrUnsupported, "browser_upload received no file contents from the daemon.", false)
		}
		expr, f := resolve()
		if f != nil {
			return *f
		}
		if f := runRef(browserauto.UploadScript(expr, cmd.Files)); f != nil {
			return *f
		}
		return ok(protocol.BrowserAutomationResult{Ref: cmd.Ref, FilePaths: cmd.FilePaths})

	case protocol.BrowserCmdEvaluate:
		expr, f := resolve()
		if f != nil {
			return *f
		}
		if f := unpaid(browserauto.PaymentScript("", false, 0, 0, false, true)); f != nil {
			return *f
		}
		raw, err := b.eval(t, browserauto.EvaluateScript(strings.TrimRight(strings.TrimSpace(cmd.Function), ";"), expr), 10*time.Second)
		var r browserauto.EvaluateResult
		if err == nil {
			err = json.Unmarshal([]byte(raw), &r)
		}
		if err != nil {
			text := []rune(err.Error())
			return *fail(protocol.BrowserErrUnknown, "Browser evaluate failed: "+string(text[:min(len(text), 2000)]), false)
		}
		if !r.OK {
			return *stale(cmd.Ref)
		}
		out, truncated := browserauto.BoundEvaluateJSON(r.JSON)
		return ok(protocol.BrowserAutomationResult{ResultJSON: out, Truncated: truncated})

	case protocol.BrowserCmdLogs:
		logs := struct {
			Console []protocol.BrowserConsoleLogEntry `json:"console"`
			Network []protocol.BrowserNetworkLogEntry `json:"network"`
		}{}
		if f := into(browserauto.LogsScript(cmd.MaxEntries), 5*time.Second, &logs); f != nil {
			return *f
		}
		if logs.Console == nil {
			logs.Console = []protocol.BrowserConsoleLogEntry{}
		}
		if logs.Network == nil {
			logs.Network = []protocol.BrowserNetworkLogEntry{}
		}
		return ok(protocol.BrowserAutomationResult{Console: logs.Console, Network: logs.Network})

	case protocol.BrowserCmdWait:
		timeout := time.Duration(cmd.TimeoutMs) * time.Millisecond
		if timeout <= 0 {
			timeout = protocol.BrowserWaitDefaultTimeoutMs * time.Millisecond
		}
		for deadline := time.Now().Add(timeout); ; time.Sleep(100 * time.Millisecond) {
			var now struct {
				URL  string `json:"url"`
				Text string `json:"text"`
			}
			raw, err := b.eval(t, browserauto.PageTextScript, 3*time.Second)
			if errors.Is(err, errTabClosed) {
				return *pageErr(err)
			}
			// A page that is just being replaced gives no answer.
			if err == nil && json.Unmarshal([]byte(raw), &now) == nil {
				if cmd.URL != "" && strings.Contains(now.URL, cmd.URL) {
					return ok(protocol.BrowserAutomationResult{Matched: "url"})
				}
				if cmd.Text != "" && strings.Contains(now.Text, cmd.Text) {
					return ok(protocol.BrowserAutomationResult{Matched: "text"})
				}
			}
			if f := notLoaded(); f != nil {
				return *f
			}
			if time.Now().After(deadline) {
				break
			}
		}
		if cmd.Text != "" {
			return *fail(protocol.BrowserErrTimeout, "Timed out waiting for browser text: "+cmd.Text, true)
		}
		return *fail(protocol.BrowserErrTimeout, "Timed out waiting for browser URL: "+cmd.URL, true)
	}
	return *fail(protocol.BrowserErrUnsupported, fmt.Sprintf("The browser of this host has no command %q.", cmd.Command), false)
}

func (b *Browser) history(t *tab) (page.GetNavigationHistoryResult, error) {
	b.mu.Lock()
	parent := t.ctx
	b.mu.Unlock()
	if parent == nil {
		return page.GetNavigationHistoryResult{}, errTabClosed
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	return chromedp.Call(ctx, page.GetNavigationHistory, cdp.Empty{})
}

// drag moves the mouse from one point to another with its button held.
func drag(fromX, fromY, toX, toY float64) []chromedp.Action[chromedp.Void] {
	held := []chromedp.MouseOption{chromedp.ButtonLeft, chromedp.ClickCount(1)}
	return []chromedp.Action[chromedp.Void]{
		chromedp.MouseEvent(chromedp.MouseMoved, fromX, fromY),
		chromedp.MouseEvent(chromedp.MousePressed, fromX, fromY, held...),
		chromedp.MouseEvent(chromedp.MouseMoved, (fromX+toX)/2, (fromY+toY)/2, chromedp.ButtonLeft),
		chromedp.MouseEvent(chromedp.MouseMoved, toX, toY, chromedp.ButtonLeft),
		chromedp.MouseEvent(chromedp.MouseReleased, toX, toY, held...),
	}
}

// picture draws the page, the whole of it with fullPage, and reports whether its end is cut off.
func (b *Browser) picture(t *tab, fullPage bool) ([]byte, bool, error) {
	b.mu.Lock()
	parent := t.ctx
	b.mu.Unlock()
	if parent == nil {
		return nil, false, errTabClosed
	}
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	yes := true
	params := page.CaptureScreenshotParams{Format: page.CaptureScreenshotFormatPng}
	cut := false
	if fullPage {
		m, err := chromedp.Call(ctx, page.GetLayoutMetrics, cdp.Empty{})
		if err != nil {
			return nil, false, err
		}
		if size := m.CSSContentSize; size != nil && size.Height > 0 {
			cut = size.Height > maxPictureHeight
			params.CaptureBeyondViewport = &yes
			params.Clip = &page.Viewport{Width: size.Width, Height: min(size.Height, maxPictureHeight), Scale: 1}
		}
	}
	res, err := chromedp.Call(ctx, page.CaptureScreenshot, params)
	return res.Data, cut, err
}

// click is a click at x, y with the pointer moved there first, as a page sees one of a person.
func click(x, y float64, button string, double bool, modifiers []string) []chromedp.Action[chromedp.Void] {
	opts := []chromedp.MouseOption{chromedp.ButtonLeft}
	switch button {
	case "right":
		opts[0] = chromedp.ButtonRight
	case "middle":
		opts[0] = chromedp.ButtonMiddle
	}
	for _, m := range modifiers {
		switch m {
		case "Alt":
			opts = append(opts, chromedp.ButtonModifiers(chromedp.ModifierAlt))
		case "Control":
			opts = append(opts, chromedp.ButtonModifiers(chromedp.ModifierCtrl))
		case "Meta":
			opts = append(opts, chromedp.ButtonModifiers(chromedp.ModifierCommand))
		case "Shift":
			opts = append(opts, chromedp.ButtonModifiers(chromedp.ModifierShift))
		}
	}
	steps := []chromedp.Action[chromedp.Void]{chromedp.MouseEvent(chromedp.MouseMoved, x, y), chromedp.MouseClickXY(x, y, opts...)}
	if double {
		steps = append(steps, chromedp.MouseClickXY(x, y, append(opts, chromedp.ClickCount(2))...))
	}
	return steps
}

func typeText(text string) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		_, err := cdp.Call(ctx, t, input.InsertText, input.InsertTextParams{Text: text})
		return err
	})
}

var keys = map[string]string{
	"enter": kb.Enter, "return": kb.Enter, "escape": kb.Escape, "esc": kb.Escape, "tab": kb.Tab, "space": " ", "backspace": kb.Backspace, "delete": kb.Delete,
	"arrowup": kb.ArrowUp, "arrowdown": kb.ArrowDown, "arrowleft": kb.ArrowLeft, "arrowright": kb.ArrowRight,
	"home": kb.Home, "end": kb.End, "pageup": kb.PageUp, "pagedown": kb.PageDown, "insert": kb.Insert,
	"f1": kb.F1, "f2": kb.F2, "f3": kb.F3, "f4": kb.F4, "f5": kb.F5, "f6": kb.F6, "f7": kb.F7, "f8": kb.F8, "f9": kb.F9, "f10": kb.F10, "f11": kb.F11, "f12": kb.F12,
}

// keyOf returns the character that chromedp presses for a key by its name in the browser, or for one character.
func keyOf(name string) (string, bool) {
	if len([]rune(name)) == 1 {
		return name, true
	}
	k, ok := keys[strings.ToLower(name)]
	return k, ok
}
