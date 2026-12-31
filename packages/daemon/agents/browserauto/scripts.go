package browserauto

import (
	"fmt"
	"strconv"
	"strings"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const consoleGlobal = "__KAJI_BROWSER_RUNTIME__"

// ConsoleMessage is the type of the message a page sends the app when its console, its color scheme or whether text is selected in it changed: page tells one load of a page from the next, errors is how many errors it has had, dark whether it draws in the dark scheme, and selected whether text is selected. The text itself stays in the page until the user asks for it.
const ConsoleMessage = "kaji-console"

// RuntimeScript runs before each page's own scripts. It keeps the last console messages and page errors for browser_logs and the console, tells the app about new ones a few times a second at most, and while an automation command runs it answers JavaScript dialogs as Paseo's host does (alerts accepted; confirm and prompt dismissed) and records them for the command's result. An answer given ahead (AnswerDialogScript) takes the place of the dismissal, for one dialog. Outside commands the page's dialogs behave as usual.
const RuntimeScript = `(() => {
  if (window.` + consoleGlobal + `) return;
  const logs = [];
  const dialogs = [];
  let active = 0;
  // answer is what the next confirm or prompt gets: for five minutes while a command runs, and for ten seconds after the command that followed it, because a page may ask late. The user's own clicks at any other time are asked as usual.
  let answer = null;
  const now = performance.now.bind(performance);
  const take = () => {
    if (!answer || now() > (active > 0 ? answer.at + 300000 : answer.late)) return null;
    const a = answer;
    answer = null;
    return a;
  };
  let seq = 0, errors = 0, waiting = false, selected = false;
  const page = Date.now().toString(36) + Math.random().toString(36).slice(2);
  const later = window.setTimeout.bind(window);
  const styleOf = window.getComputedStyle.bind(window);
  const prefersDark = window.matchMedia('(prefers-color-scheme: dark)');
  // The scheme the browser uses for the page: the root's color-scheme, else that of a meta tag.
  const dark = () => {
    let scheme = styleOf(document.documentElement).colorScheme || 'normal';
    if (scheme === 'normal') {
      const meta = document.querySelector('meta[name="color-scheme" i][content]');
      scheme = meta ? meta.content.toLowerCase() : '';
    }
    const names = scheme.split(/\s+/);
    return names.includes('dark') && (prefersDark.matches || !names.includes('light'));
  };
  // A frame has a console of its own that nobody reads.
  const notify = () => {
    if (waiting || window.top !== window) return;
    waiting = true;
    later(() => {
      waiting = false;
      if (window.nsgo && window.nsgo.postMessage) window.nsgo.postMessage(JSON.stringify({ type: '` + ConsoleMessage + `', page, errors, dark: dark(), selected }));
    }, 300);
  };
  const describe = (v) => {
    if (typeof v === 'string') return v;
    if (v instanceof Error) return v.stack || (v.name + ': ' + v.message);
    try { const s = JSON.stringify(v); return s === undefined ? String(v) : s; } catch (e) { return String(v); }
  };
  const push = (level, message, source, line) => {
    const entry = { id: ++seq, level, message: String(message).slice(0, 4000), timestamp: Date.now() };
    if (source) entry.source = String(source).slice(0, 2000);
    if (line) entry.line = Number(line);
    logs.push(entry);
    if (logs.length > 200) logs.shift();
    if (level === 'error') errors++;
    notify();
  };
  for (const level of ['log', 'info', 'warn', 'error', 'debug']) {
    const original = console[level];
    if (typeof original !== 'function') continue;
    console[level] = function (...args) {
      try { push(level, args.map(describe).join(' ')); } catch (e) {}
      return original.apply(this, args);
    };
  }
  window.addEventListener('error', (e) => push('error', e.message || 'Script error', e.filename, e.lineno));
  window.addEventListener('unhandledrejection', (e) => push('error', 'Unhandled promise rejection: ' + describe(e.reason)));
  const originalAlert = window.alert, originalConfirm = window.confirm, originalPrompt = window.prompt;
  const record = (type, message, action, defaultValue) => {
    const d = { type, message: String(message === undefined ? '' : message), action, timestamp: Date.now() };
    if (defaultValue !== undefined) d.defaultValue = String(defaultValue);
    if (dialogs.length < 20) dialogs.push(d);
  };
  window.alert = function (message) { if (active > 0) { record('alert', message, 'accepted'); return; } return originalAlert.apply(window, arguments); };
  window.confirm = function (message) { const a = take(); if (a) { record('confirm', message, a.accept ? 'accepted' : 'dismissed'); return a.accept; } if (active > 0) { record('confirm', message, 'dismissed'); return false; } return originalConfirm.apply(window, arguments); };
  window.prompt = function (message, defaultValue) { const a = take(); if (a) { record('prompt', message, a.accept ? 'accepted' : 'dismissed', defaultValue); return a.accept ? a.text || String(defaultValue === undefined ? '' : defaultValue) : null; } if (active > 0) { record('prompt', message, 'dismissed', defaultValue); return null; } return originalPrompt.apply(window, arguments); };
  Object.defineProperty(window, '` + consoleGlobal + `', {
    configurable: false,
    enumerable: false,
    value: {
      logs,
      begin() { active += 1; return true; },
      end() {
        active = Math.max(0, active - 1);
        // The first end is that of the command that gave the answer.
        if (answer && answer.given) answer.late = now() + 10000;
        else if (answer) answer.given = true;
        return dialogs.splice(0);
      },
      answer(accept, text) { answer = { accept, text, at: now(), late: 0, given: false }; return true; }
    }
  });
  document.addEventListener('selectionchange', () => {
    const s = document.getSelection();
    const now = !!s && !s.isCollapsed;
    if (now === selected) return;
    selected = now;
    notify();
  });
  // The styles of the page are there once it has loaded.
  for (const event of ['DOMContentLoaded', 'load']) window.addEventListener(event, notify);
  prefersDark.addEventListener('change', notify);
  notify();
})()`

// SelectionScript returns the text that is selected in the page, no more than the app takes of it.
var SelectionScript = fmt.Sprintf(`(() => { const s = document.getSelection(); return s ? s.toString().slice(0, %d) : ''; })()`, 4*protocol.ResponseQuoteMaxChars)

// BeginCommandScript marks the start of an automation command so the page's dialogs are answered and recorded.
const BeginCommandScript = `(() => { const rt = window.` + consoleGlobal + `; return rt ? rt.begin() : false; })()`

// EndCommandScript ends the command and returns the dialogs it handled.
const EndCommandScript = `(() => { const rt = window.` + consoleGlobal + `; return rt ? rt.end() : []; })()`

// AnswerDialogScript decides how the page's next confirm or prompt is answered. It returns false in a page without the runtime.
func AnswerDialogScript(accept bool, text string) string {
	qb := jsonQuotePool.Get().(*jsonQuoteBuf)
	defer func() {
		qb.buf.Reset()
		jsonQuotePool.Put(qb)
	}()
	var b strings.Builder
	b.Grow(len(consoleGlobal) + len(text) + 72)
	b.WriteString(`(() => { const rt = window.`)
	b.WriteString(consoleGlobal)
	b.WriteString(`; return rt ? rt.answer(`)
	if accept {
		b.WriteString("true, ")
	} else {
		b.WriteString("false, ")
	}
	writeJSONString(&b, qb, text)
	b.WriteString(`) : false; })()`)
	return b.String()
}

// ParseDialogs reads EndCommandScript's result.
func ParseDialogs(resultJSON string) []protocol.BrowserDialogEvent {
	if resultJSON == "[]" {
		return []protocol.BrowserDialogEvent{}
	}
	var out []protocol.BrowserDialogEvent
	if unmarshalJSONString(resultJSON, &out) != nil {
		return nil
	}
	return out
}

// Actionability is an actionability wait result.
type Actionability struct {
	OK     bool    `json:"ok"`
	Reason string  `json:"reason"`
	Detail string  `json:"detail"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
}

const (
	actionabilityPart1 = `(async () => {
  const deadline = performance.now() + `
	actionabilityPart2 = `;
  const requiresEditable = `
	actionabilityPart3 = `;
  const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
  const nearlyEqual = (a, b) => Math.abs(a - b) < 0.25;
  const sameRect = (a, b) => nearlyEqual(a.x, b.x) && nearlyEqual(a.y, b.y) && nearlyEqual(a.width, b.width) && nearlyEqual(a.height, b.height);
  const centerPoint = (rect) => ({
    x: Math.min(Math.max(rect.left + rect.width / 2, 0), Math.max(window.innerWidth - 1, 0)),
    y: Math.min(Math.max(rect.top + rect.height / 2, 0), Math.max(window.innerHeight - 1, 0)),
  });
  const isDisabled = (el) => {
    if (el.closest && el.closest('[aria-disabled="true"]')) return true;
    if ('disabled' in el && el.disabled) return true;
    return Boolean(el.closest && el.closest('fieldset[disabled]'));
  };
  const isEditable = (el) => {
    if (el.isContentEditable) return true;
    const tag = el.tagName && el.tagName.toLowerCase();
    if (tag === 'textarea' || tag === 'select') return !el.readOnly && !isDisabled(el);
    if (tag !== 'input') return false;
    const type = (el.getAttribute('type') || 'text').toLowerCase();
    if (['button', 'checkbox', 'color', 'file', 'hidden', 'image', 'radio', 'range', 'reset', 'submit'].includes(type)) return false;
    return !el.readOnly && !isDisabled(el);
  };
  const isVisible = (el, rect) => {
    const style = getComputedStyle(el);
    return rect.width > 0 && rect.height > 0 && style.visibility !== 'hidden' && style.display !== 'none' && Number(style.opacity || '1') !== 0;
  };
  const receivesEvents = (el, p) => {
    const hit = document.elementFromPoint(p.x, p.y);
    return Boolean(hit && (hit === el || el.contains(hit)));
  };
  let detail = 'not actionable';
  while (performance.now() <= deadline) {
    const el = `
	actionabilityPart4 = `;
    if (!el || !el.isConnected) return { ok: false, reason: 'stale_ref', detail: 'ref no longer resolves' };
    const rect = el.getBoundingClientRect();
    if (!isVisible(el, rect)) { detail = 'not visible'; await sleep(25); continue; }
    if (isDisabled(el)) { detail = 'disabled'; await sleep(25); continue; }
    if (requiresEditable && !isEditable(el)) { detail = 'not editable'; await sleep(25); continue; }
    if (el.scrollIntoView) el.scrollIntoView({ block: 'center', inline: 'center' });
    await sleep(16);
    const first = el.getBoundingClientRect();
    await sleep(16);
    const second = el.getBoundingClientRect();
    if (!sameRect(first, second)) { detail = 'moving'; continue; }
    const p = centerPoint(second);
    if (!receivesEvents(el, p)) { detail = 'covered'; await sleep(25); continue; }
    return { ok: true, x: p.x, y: p.y };
  }
  return { ok: false, reason: 'timeout', detail };
})()`
)

// ActionabilityScript waits up to timeoutMs for the element to be visible, enabled (and editable when asked), scrolled into view, stable for two layout samples and the hit target at its center, then returns that point in viewport CSS pixels. It is Paseo's actionability check.
func ActionabilityScript(resolveExpr string, editable bool, timeoutMs int) string {
	var numBuf [24]byte
	var b strings.Builder
	b.Grow(len(actionabilityPart1) + len(actionabilityPart2) + len(actionabilityPart3) + len(actionabilityPart4) + len(resolveExpr) + 24)
	b.WriteString(actionabilityPart1)
	b.Write(strconv.AppendInt(numBuf[:0], int64(timeoutMs), 10))
	b.WriteString(actionabilityPart2)
	b.Write(strconv.AppendBool(numBuf[:0], editable))
	b.WriteString(actionabilityPart3)
	b.WriteString(resolveExpr)
	b.WriteString(actionabilityPart4)
	return b.String()
}

// RefResult is the result of a ref action script.
type RefResult struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

func refScript(resolveExpr, body string) string {
	return `(() => {
  const element = ` + resolveExpr + `;
  if (!element || !element.isConnected) return { ok: false, reason: 'stale_ref' };
` + body + `
})()`
}

const (
	refScriptPrefix = "(() => {\n  const element = "
	refScriptMid    = ";\n  if (!element || !element.isConnected) return { ok: false, reason: 'stale_ref' };\n"
	refScriptSuffix = "\n})()"

	fillScriptBeforeValue = `  element.scrollIntoView({ block: 'center', inline: 'center' });
  element.focus();
  const nextValue = `
	fillScriptAfterValue = `;
  if ('value' in element) {
    const view = element.ownerDocument.defaultView;
    let prototype = null;
    if (element.tagName === 'INPUT') prototype = view.HTMLInputElement.prototype;
    else if (element.tagName === 'TEXTAREA') prototype = view.HTMLTextAreaElement.prototype;
    // Bypass instance setters so framework value trackers observe the input event as a change.
    if (prototype) Object.getOwnPropertyDescriptor(prototype, 'value').set.call(element, nextValue);
    else element.value = nextValue;
    element.dispatchEvent(new Event('input', { bubbles: true }));
    element.dispatchEvent(new Event('change', { bubbles: true }));
    return { ok: true };
  }
  element.textContent = nextValue;
  element.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertText', data: nextValue }));
  return { ok: true };`

	selectScriptBeforeValue = `  const nextValue = `
	selectScriptAfterValue  = `;
  if (element.tagName !== 'SELECT') return { ok: false, reason: 'unsupported', detail: 'element is not a select' };
  element.scrollIntoView({ block: 'center', inline: 'center' });
  element.focus();
  const options = Array.from(element.options);
  const option = options.find((o) => o.value === nextValue) || options.find((o) => (o.label || o.textContent || '').trim() === nextValue);
  if (!option) return { ok: false, reason: 'unsupported', detail: 'no option with value or label ' + JSON.stringify(nextValue) };
  element.value = option.value;
  element.dispatchEvent(new Event('input', { bubbles: true }));
  element.dispatchEvent(new Event('change', { bubbles: true }));
  return { ok: true, detail: option.value };`

	insertTextBefore = `(() => {
  const el = document.activeElement;
  if (!el || el === document.body) return { ok: false, reason: 'unsupported', detail: 'no element has focus' };
  const text = `
	insertTextAfter = `;
  if (document.execCommand && document.execCommand('insertText', false, text)) return { ok: true };
  if ('value' in el) {
    const start = el.selectionStart ?? el.value.length, end = el.selectionEnd ?? el.value.length;
    el.value = el.value.slice(0, start) + text + el.value.slice(end);
    el.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertText', data: text }));
    return { ok: true };
  }
  return { ok: false, reason: 'unsupported', detail: 'focused element does not accept text' };
})()`

	keyScriptBefore = `(() => {
  const el = document.activeElement || document.body;
  const key = `
	keyScriptAfter = `;
  const init = { key, bubbles: true, cancelable: true, composed: true };
  const down = el.dispatchEvent(new KeyboardEvent('keydown', init));
  el.dispatchEvent(new KeyboardEvent('keyup', init));
  if (down && key === 'Enter' && el.form && el.tagName === 'INPUT') el.form.requestSubmit ? el.form.requestSubmit() : el.form.submit();
  return { ok: true };
})()`
)

func refScriptWithQuoted(resolveExpr, before, value, after string) string {
	qb := jsonQuotePool.Get().(*jsonQuoteBuf)
	defer func() {
		qb.buf.Reset()
		jsonQuotePool.Put(qb)
	}()
	var b strings.Builder
	b.Grow(len(refScriptPrefix) + len(resolveExpr) + len(refScriptMid) + len(before) + len(value) + 16 + len(after) + len(refScriptSuffix))
	b.WriteString(refScriptPrefix)
	b.WriteString(resolveExpr)
	b.WriteString(refScriptMid)
	b.WriteString(before)
	writeJSONString(&b, qb, value)
	b.WriteString(after)
	b.WriteString(refScriptSuffix)
	return b.String()
}

// FillScript sets an input-like element's value the way frameworks observe it, as Paseo's fill.
func FillScript(resolveExpr, value string) string {
	return refScriptWithQuoted(resolveExpr, fillScriptBeforeValue, value, fillScriptAfterValue)
}

// SelectScript chooses the option whose value, or failing that whose label, is value.
func SelectScript(resolveExpr, value string) string {
	return refScriptWithQuoted(resolveExpr, selectScriptBeforeValue, value, selectScriptAfterValue)
}

// FocusScript focuses the element so trusted typing reaches it.
func FocusScript(resolveExpr string) string {
	return refScript(resolveExpr, `  if (element.scrollIntoView) element.scrollIntoView({ block: 'center', inline: 'center' });
  if (typeof element.focus === 'function') element.focus();
  const active = document.activeElement;
  if (active !== element && !(active && element.contains(active))) return { ok: false, reason: 'unsupported', detail: 'element cannot take focus' };
  return { ok: true };`)
}

// InsertTextScript types text into the focused element with script events, for hosts that cannot send trusted input.
func InsertTextScript(text string) string {
	qb := jsonQuotePool.Get().(*jsonQuoteBuf)
	defer func() {
		qb.buf.Reset()
		jsonQuotePool.Put(qb)
	}()
	var b strings.Builder
	b.Grow(len(insertTextBefore) + len(text) + 16 + len(insertTextAfter))
	b.WriteString(insertTextBefore)
	writeJSONString(&b, qb, text)
	b.WriteString(insertTextAfter)
	return b.String()
}

// KeyScript dispatches a key press with script events to the focused element, for hosts that cannot send trusted input.
func KeyScript(key string) string {
	qb := jsonQuotePool.Get().(*jsonQuoteBuf)
	defer func() {
		qb.buf.Reset()
		jsonQuotePool.Put(qb)
	}()
	var b strings.Builder
	b.Grow(len(keyScriptBefore) + len(key) + 16 + len(keyScriptAfter))
	b.WriteString(keyScriptBefore)
	writeJSONString(&b, qb, key)
	b.WriteString(keyScriptAfter)
	return b.String()
}

func writeModifierInit(b *strings.Builder, mods []string) {
	var alt, ctrl, meta, shift bool
	for _, x := range mods {
		switch x {
		case "Alt":
			alt = true
		case "Control":
			ctrl = true
		case "Meta":
			meta = true
		case "Shift":
			shift = true
		}
	}
	var buf [8]byte
	b.WriteString("altKey: ")
	b.Write(strconv.AppendBool(buf[:0], alt))
	b.WriteString(", ctrlKey: ")
	b.Write(strconv.AppendBool(buf[:0], ctrl))
	b.WriteString(", metaKey: ")
	b.Write(strconv.AppendBool(buf[:0], meta))
	b.WriteString(", shiftKey: ")
	b.Write(strconv.AppendBool(buf[:0], shift))
}

const (
	clickPart1 = `  const x = `
	clickPart2 = `, y = `
	clickPart3 = `;
  const target = document.elementFromPoint(x, y) || element;
  const base = { bubbles: true, cancelable: true, composed: true, view: window, clientX: x, clientY: y, screenX: x, screenY: y, button: `
	clickPart4 = `, `
	clickPart5 = ` };
  const clickOnce = (detail) => {
    target.dispatchEvent(new PointerEvent('pointerdown', { ...base, buttons: `
	clickPart6 = `, detail, pointerType: 'mouse', isPrimary: true }));
    target.dispatchEvent(new MouseEvent('mousedown', { ...base, buttons: `
	clickPart7 = `, detail }));
    if (detail === 1 && typeof element.focus === 'function') element.focus();
    target.dispatchEvent(new PointerEvent('pointerup', { ...base, buttons: 0, detail, pointerType: 'mouse', isPrimary: true }));
    target.dispatchEvent(new MouseEvent('mouseup', { ...base, buttons: 0, detail }));
    if (base.button === 0) target.dispatchEvent(new MouseEvent('click', { ...base, buttons: 0, detail }));
    else if (base.button === 1) target.dispatchEvent(new PointerEvent('auxclick', { ...base, buttons: 0, detail, pointerType: 'mouse' }));
  };
  clickOnce(1);
  if (base.button === 2) target.dispatchEvent(new MouseEvent('contextmenu', { ...base, buttons: 0, detail: 1 }));
  if (`
	clickPart8 = `) {
    clickOnce(2);
    target.dispatchEvent(new MouseEvent('dblclick', { ...base, buttons: 0, detail: 2 }));
  }
  return { ok: true };`
)

// SyntheticClickScript clicks at (x, y) with pointer and mouse events for the button, click count and modifiers a trusted primary click cannot express.
func SyntheticClickScript(resolveExpr string, x, y float64, button string, double bool, modifiers []string) string {
	btn, buttons := byte('0'), byte('1')
	switch button {
	case "middle":
		btn, buttons = '1', '4'
	case "right":
		btn, buttons = '2', '2'
	}
	var numBuf [32]byte
	var b strings.Builder
	b.Grow(len(refScriptPrefix) + len(resolveExpr) + len(refScriptMid) + len(refScriptSuffix) +
		len(clickPart1) + len(clickPart2) + len(clickPart3) + len(clickPart4) + len(clickPart5) +
		len(clickPart6) + len(clickPart7) + len(clickPart8) + 96)
	b.WriteString(refScriptPrefix)
	b.WriteString(resolveExpr)
	b.WriteString(refScriptMid)
	b.WriteString(clickPart1)
	b.Write(strconv.AppendFloat(numBuf[:0], x, 'g', -1, 64))
	b.WriteString(clickPart2)
	b.Write(strconv.AppendFloat(numBuf[:0], y, 'g', -1, 64))
	b.WriteString(clickPart3)
	b.WriteByte(btn)
	b.WriteString(clickPart4)
	writeModifierInit(&b, modifiers)
	b.WriteString(clickPart5)
	b.WriteByte(buttons)
	b.WriteString(clickPart6)
	b.WriteByte(buttons)
	b.WriteString(clickPart7)
	b.Write(strconv.AppendBool(numBuf[:0], double))
	b.WriteString(clickPart8)
	b.WriteString(refScriptSuffix)
	return b.String()
}

const (
	hoverPart1 = `  const x = `
	hoverPart2 = `, y = `
	hoverPart3 = `;
  const target = document.elementFromPoint(x, y) || element;
  const base = { bubbles: true, cancelable: true, composed: true, view: window, clientX: x, clientY: y };
  target.dispatchEvent(new PointerEvent('pointerover', { ...base, pointerType: 'mouse', isPrimary: true }));
  target.dispatchEvent(new PointerEvent('pointerenter', { ...base, bubbles: false, pointerType: 'mouse', isPrimary: true }));
  target.dispatchEvent(new MouseEvent('mouseover', base));
  target.dispatchEvent(new MouseEvent('mouseenter', { ...base, bubbles: false }));
  target.dispatchEvent(new PointerEvent('pointermove', { ...base, pointerType: 'mouse', isPrimary: true }));
  target.dispatchEvent(new MouseEvent('mousemove', base));
  return { ok: true };`
)

// HoverScript moves a synthetic pointer onto the element.
func HoverScript(resolveExpr string, x, y float64) string {
	var numBuf [32]byte
	var b strings.Builder
	b.Grow(len(refScriptPrefix) + len(resolveExpr) + len(refScriptMid) + len(hoverPart1) + len(hoverPart2) + len(hoverPart3) + len(refScriptSuffix) + 48)
	b.WriteString(refScriptPrefix)
	b.WriteString(resolveExpr)
	b.WriteString(refScriptMid)
	b.WriteString(hoverPart1)
	b.Write(strconv.AppendFloat(numBuf[:0], x, 'g', -1, 64))
	b.WriteString(hoverPart2)
	b.Write(strconv.AppendFloat(numBuf[:0], y, 'g', -1, 64))
	b.WriteString(hoverPart3)
	b.WriteString(refScriptSuffix)
	return b.String()
}

const (
	dragPart1 = `(() => {
  const source = `
	dragPart2 = `, target = `
	dragPart3 = `;
  if (!source || !source.isConnected || !target || !target.isConnected) return { ok: false, reason: 'stale_ref' };
  const sx = `
	dragPart4 = `, sy = `
	dragPart5 = `, tx = `
	dragPart6 = `, ty = `
	dragPart7 = `;
  const at = (x, y, fallback) => document.elementFromPoint(x, y) || fallback;
  const mouse = (type, el, x, y, buttons) => el.dispatchEvent(new MouseEvent(type, { bubbles: true, cancelable: true, composed: true, view: window, clientX: x, clientY: y, button: 0, buttons }));
  const pointer = (type, el, x, y, buttons) => el.dispatchEvent(new PointerEvent(type, { bubbles: true, cancelable: true, composed: true, view: window, clientX: x, clientY: y, button: 0, buttons, pointerType: 'mouse', isPrimary: true }));
  const dt = new DataTransfer();
  const drag = (type, el, x, y) => el.dispatchEvent(new DragEvent(type, { bubbles: true, cancelable: true, composed: true, view: window, clientX: x, clientY: y, dataTransfer: dt }));
  const from = at(sx, sy, source);
  pointer('pointerdown', from, sx, sy, 1); mouse('mousedown', from, sx, sy, 1);
  const midX = (sx + tx) / 2, midY = (sy + ty) / 2;
  pointer('pointermove', from, midX, midY, 1); mouse('mousemove', from, midX, midY, 1);
  const started = drag('dragstart', source, sx, sy);
  const to = at(tx, ty, target);
  pointer('pointermove', to, tx, ty, 1); mouse('mousemove', to, tx, ty, 1);
  if (started) {
    drag('dragenter', to, tx, ty);
    drag('dragover', to, tx, ty);
    drag('drop', to, tx, ty);
    drag('dragend', source, tx, ty);
  }
  pointer('pointerup', to, tx, ty, 0); mouse('mouseup', to, tx, ty, 0);
  return { ok: true };
})()`
)

// DragScript drags the source element onto the target with pointer, mouse and HTML drag-and-drop events.
func DragScript(sourceExpr, targetExpr string, sx, sy, tx, ty float64) string {
	var numBuf [32]byte
	var b strings.Builder
	b.Grow(len(dragPart1) + len(sourceExpr) + len(dragPart2) + len(targetExpr) + len(dragPart3) +
		len(dragPart4) + len(dragPart5) + len(dragPart6) + len(dragPart7) + 96)
	b.WriteString(dragPart1)
	b.WriteString(sourceExpr)
	b.WriteString(dragPart2)
	b.WriteString(targetExpr)
	b.WriteString(dragPart3)
	b.Write(strconv.AppendFloat(numBuf[:0], sx, 'g', -1, 64))
	b.WriteString(dragPart4)
	b.Write(strconv.AppendFloat(numBuf[:0], sy, 'g', -1, 64))
	b.WriteString(dragPart5)
	b.Write(strconv.AppendFloat(numBuf[:0], tx, 'g', -1, 64))
	b.WriteString(dragPart6)
	b.Write(strconv.AppendFloat(numBuf[:0], ty, 'g', -1, 64))
	b.WriteString(dragPart7)
	return b.String()
}

const (
	scrollPagePart1 = `(() => { const s = document.scrollingElement || document.documentElement; s.scrollBy(`
	scrollPagePart2 = `, `
	scrollPagePart3 = `); return { ok: true }; })()`

	scrollElemPart1 = `  const canScroll = (el) => {
    const style = getComputedStyle(el);
    const y = /(auto|scroll|overlay)/.test(style.overflowY) && el.scrollHeight > el.clientHeight;
    const x = /(auto|scroll|overlay)/.test(style.overflowX) && el.scrollWidth > el.clientWidth;
    return x || y;
  };
  let area = element;
  while (area && area !== document.body && area !== document.documentElement && !canScroll(area)) area = area.parentElement;
  if (!area || area === document.body || area === document.documentElement) area = document.scrollingElement || document.documentElement;
  const rect = element.getBoundingClientRect();
  const x = rect.left + rect.width / 2, y = rect.top + rect.height / 2;
  element.dispatchEvent(new WheelEvent('wheel', { bubbles: true, cancelable: true, composed: true, view: window, clientX: x, clientY: y, deltaX: `
	scrollElemPart2 = `, deltaY: `
	scrollElemPart3 = ` }));
  area.scrollBy(`
	scrollElemPart4 = `, `
	scrollElemPart5 = `);
  return { ok: true, detail: JSON.stringify({ x, y }) };`
)

// ScrollScript scrolls the scrollable area under the element, or the page without one, and reports the element's center.
func ScrollScript(resolveExpr string, dx, dy float64) string {
	var dxBuf, dyBuf [32]byte
	dxBytes := strconv.AppendFloat(dxBuf[:0], dx, 'g', -1, 64)
	dyBytes := strconv.AppendFloat(dyBuf[:0], dy, 'g', -1, 64)
	var b strings.Builder
	if resolveExpr == "" {
		b.Grow(len(scrollPagePart1) + len(dxBytes) + len(scrollPagePart2) + len(dyBytes) + len(scrollPagePart3))
		b.WriteString(scrollPagePart1)
		b.Write(dxBytes)
		b.WriteString(scrollPagePart2)
		b.Write(dyBytes)
		b.WriteString(scrollPagePart3)
		return b.String()
	}
	b.Grow(len(refScriptPrefix) + len(resolveExpr) + len(refScriptMid) + len(scrollElemPart1) +
		len(scrollElemPart2) + len(scrollElemPart3) + len(scrollElemPart4) + len(scrollElemPart5) +
		len(refScriptSuffix) + 2*(len(dxBytes)+len(dyBytes)))
	b.WriteString(refScriptPrefix)
	b.WriteString(resolveExpr)
	b.WriteString(refScriptMid)
	b.WriteString(scrollElemPart1)
	b.Write(dxBytes)
	b.WriteString(scrollElemPart2)
	b.Write(dyBytes)
	b.WriteString(scrollElemPart3)
	b.Write(dxBytes)
	b.WriteString(scrollElemPart4)
	b.Write(dyBytes)
	b.WriteString(scrollElemPart5)
	b.WriteString(refScriptSuffix)
	return b.String()
}

const (
	uploadBefore = `  if (!(element instanceof HTMLInputElement) || element.type !== 'file') return { ok: false, reason: 'unsupported', detail: 'element is not a file input' };
  const files = `
	uploadAfter = `;
  if (files.length > 1 && !element.multiple) return { ok: false, reason: 'unsupported', detail: 'the file input accepts one file' };
  const dt = new DataTransfer();
  for (const f of files) {
    const bin = atob(f.data);
    const bytes = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
    dt.items.add(new File([bytes], f.name, { type: f.type || 'application/octet-stream' }));
  }
  element.files = dt.files;
  element.dispatchEvent(new Event('input', { bubbles: true }));
  element.dispatchEvent(new Event('change', { bubbles: true }));
  return { ok: true };`
)

// UploadScript sets files on a file input with a DataTransfer, which WebKit and Chromium both accept from script.
func UploadScript(resolveExpr string, files []protocol.BrowserUploadFile) string {
	type jsFile struct {
		Name string `json:"name"`
		Type string `json:"type"`
		Data string `json:"data"`
	}
	list := make([]jsFile, len(files))
	for i, f := range files {
		list[i] = jsFile{Name: f.Name, Type: f.MimeType, Data: f.DataBase64}
	}
	qb := jsonQuotePool.Get().(*jsonQuoteBuf)
	defer func() {
		qb.buf.Reset()
		jsonQuotePool.Put(qb)
	}()
	qb.buf.Reset()
	qb.enc.Reset(&qb.buf, snapshotJSONMarshalOpts)
	_ = jsonv2.MarshalEncode(qb.enc, list)
	payload := qb.buf.Bytes()
	if len(payload) > 0 && payload[len(payload)-1] == '\n' {
		payload = payload[:len(payload)-1]
	}
	var b strings.Builder
	b.Grow(len(refScriptPrefix) + len(resolveExpr) + len(refScriptMid) + len(uploadBefore) + len(payload) + len(uploadAfter) + len(refScriptSuffix))
	b.WriteString(refScriptPrefix)
	b.WriteString(resolveExpr)
	b.WriteString(refScriptMid)
	b.WriteString(uploadBefore)
	b.Write(payload)
	b.WriteString(uploadAfter)
	b.WriteString(refScriptSuffix)
	return b.String()
}

// EvaluateResult is the result of EvaluateScript.
type EvaluateResult struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason"`
	JSON   string `json:"json"`
}

const (
	evalPart1 = "(async () => {\n  const __kajiHasRef = "
	evalPart2 = ";\n  const __kajiElement = "
	evalPart3 = ";\n  if (__kajiHasRef && (!__kajiElement || !__kajiElement.isConnected)) return { ok: false, reason: 'stale_ref' };\n  const __kajiFn = (\n"
	evalPart4 = `
  );
  const __kajiValue = typeof __kajiFn === 'function' ? await (__kajiHasRef ? __kajiFn(__kajiElement) : __kajiFn()) : await __kajiFn;
  let json;
  try { json = JSON.stringify(__kajiValue === undefined ? null : __kajiValue); } catch (e) { json = JSON.stringify(String(__kajiValue)); }
  if (json === undefined) json = JSON.stringify(String(__kajiValue));
  return { ok: true, json };
})()`
)

// EvaluateScript calls the session's function in the page, with the ref's element when given, and returns its awaited result as JSON. A non-function expression is returned as its value.
func EvaluateScript(function, resolveExpr string) string {
	hasRef := "false"
	elementExpr := "undefined"
	if resolveExpr != "" {
		hasRef = "true"
		elementExpr = resolveExpr
	}
	var b strings.Builder
	b.Grow(len(evalPart1) + len(hasRef) + len(evalPart2) + len(elementExpr) + len(evalPart3) + len(function) + len(evalPart4))
	b.WriteString(evalPart1)
	b.WriteString(hasRef)
	b.WriteString(evalPart2)
	b.WriteString(elementExpr)
	b.WriteString(evalPart3)
	b.WriteString(function)
	b.WriteString(evalPart4)
	return b.String()
}

// BoundEvaluateJSON caps an evaluate result at Paseo's 80000-character bound.
func BoundEvaluateJSON(s string) (string, bool) {
	if len(s) <= maxEvaluateResultBytes {
		return s, false
	}
	cut := maxEvaluateResultBytes - 1000
	for cut > 0 && !utf8RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

// ConsoleScript returns the console entries the runtime kept, the last ones when the page has added more to them.
const ConsoleScript = `(window.` + consoleGlobal + ` ? window.` + consoleGlobal + `.logs.slice(-200) : [])`

const (
	logsPart1 = `(() => {
  const rt = window.` + consoleGlobal + `;
  const consoleEntries = rt ? rt.logs.slice(-`
	logsPart2 = `) : [];
  const network = performance.getEntriesByType('resource').concat(performance.getEntriesByType('navigation')).slice(-`
	logsPart3 = `).map((e) => ({
    url: e.name,
    method: e.initiatorType === 'navigation' ? 'GET' : undefined,
    type: e.initiatorType || (e.entryType === 'navigation' ? 'navigation' : undefined),
    status: typeof e.responseStatus === 'number' && e.responseStatus > 0 ? e.responseStatus : undefined,
    startTime: e.startTime,
    duration: e.duration,
    transferSize: typeof e.transferSize === 'number' ? e.transferSize : undefined,
  }));
  return { console: consoleEntries, network };
})()`

	scrollToPart1 = `(() => { window.scrollTo({ left: `
	scrollToPart2 = `, top: `
	scrollToPart3 = `, behavior: 'instant' }); return window.scrollY; })()`
)

// LogsScript returns the last console entries the runtime kept and the page's resource timing entries.
func LogsScript(maxEntries int) string {
	var numBuf [24]byte
	n := strconv.AppendInt(numBuf[:0], int64(maxEntries), 10)
	var b strings.Builder
	b.Grow(len(logsPart1) + len(logsPart2) + len(logsPart3) + 2*len(n))
	b.WriteString(logsPart1)
	b.Write(n)
	b.WriteString(logsPart2)
	b.Write(n)
	b.WriteString(logsPart3)
	return b.String()
}

// PageTextScript returns the page's visible text and URL for browser_wait.
const PageTextScript = `({ url: location.href, text: document.body ? (document.body.innerText || '') : '' })`

// PageMetricsScript returns the scroll geometry full-page screenshots need.
const PageMetricsScript = `({ scrollX: window.scrollX, scrollY: window.scrollY, innerWidth: window.innerWidth, innerHeight: window.innerHeight, scrollHeight: Math.max(document.documentElement.scrollHeight, document.body ? document.body.scrollHeight : 0) })`

// ScrollToScript scrolls the page to (x, y) at once.
func ScrollToScript(x, y float64) string {
	var numBuf [32]byte
	var b strings.Builder
	b.Grow(len(scrollToPart1) + len(scrollToPart2) + len(scrollToPart3) + 48)
	b.WriteString(scrollToPart1)
	b.Write(strconv.AppendFloat(numBuf[:0], x, 'g', -1, 64))
	b.WriteString(scrollToPart2)
	b.Write(strconv.AppendFloat(numBuf[:0], y, 'g', -1, 64))
	b.WriteString(scrollToPart3)
	return b.String()
}

// PageMetrics is PageMetricsScript's result.
type PageMetrics struct {
	ScrollX      float64 `json:"scrollX"`
	ScrollY      float64 `json:"scrollY"`
	InnerWidth   float64 `json:"innerWidth"`
	InnerHeight  float64 `json:"innerHeight"`
	ScrollHeight float64 `json:"scrollHeight"`
}

// StaleRefMessage is the error sessions see for a stale or unknown ref.
func StaleRefMessage(ref string) string {
	return "Browser element ref " + ref + " is stale or not from the latest snapshot of this tab. Call browser_snapshot and use a ref from it."
}
