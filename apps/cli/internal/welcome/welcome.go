//go:build !js

// Package welcome draws what kaji shows without a command: who it is, how the daemon, its hosts and its providers are, and the commands to go on with.
package welcome

import (
	"bytes"
	"fmt"
	"image/color"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const tagline = "Coding agents on all your computers"

const defaultProviderCommand = `kaji run --provider claude "fix the bug"`

// buildCommands fills the fixed 5 starter commands on the stack without allocating when using the default provider.
func buildCommands(p *Providers) [5][2]string {
	first := defaultProviderCommand
	// A longer name would push the explanations out of the window.
	if p != nil && p.Use != "" && p.Use != "claude" && len(p.Use) <= 20 {
		first = "kaji run --provider " + p.Use + ` "fix the bug"`
	}
	return [5][2]string{
		{first, "Give an agent a task"},
		{"kaji ls", "See your sessions"},
		{"kaji attach <session>", "Chat with it here"},
		{"kaji control status", "See what needs you"},
		{"kaji --help", "Show all commands"},
	}
}

// The colors are those of the app icon, and all can be read on a dark and on a light background, because the welcome does not know which it is on.
var (
	azure = color.NRGBA{0x2c, 0x88, 0xf7, 0xff}
	muted = color.NRGBA{0x7d, 0x8b, 0xa3, 0xff}
	green = color.NRGBA{0x1f, 0xa9, 0x71, 0xff}
	amber = color.NRGBA{0xd0, 0x86, 0x1a, 0xff}
)

const (
	margin = "  "
	// labelWidth is the column of the labels, with the space after it.
	labelWidth = 11
	meterWidth = 6
	// bannerHeight is the least height with a banner; a lower window has only the name.
	bannerHeight = 20
	// tableWidth is from where every host has a line of its own.
	tableWidth = 80
)

// Show prints the welcome. It takes at most about as long as budget, whatever state the daemon is in.
func Show() {
	st := collect(budget, Status{Version: server.Version, Daemon: daemonSilent}, ask)
	cmdutil.PrintOutput(st, func() { render(os.Stdout, st, detect(os.Stdout, os.Getenv)) })
}

// span is text in one style. The zero style is that of the terminal.
type span struct {
	text  string
	color color.Color
	bold  bool
}

func plain(s string) span                  { return span{text: s} }
func note(s string) span                   { return span{text: s, color: muted} }
func colored(c color.Color, s string) span { return span{text: s, color: c} }

const welcomeSpaces = "                                                                "

func padRightLabel(label string) string {
	switch label {
	case "":
		return "           "
	case "Daemon":
		return "Daemon     "
	case "Start it":
		return "Start it   "
	case "At login":
		return "At login   "
	case "Check it":
		return "Check it   "
	case "Hosts":
		return "Hosts      "
	case "Providers":
		return "Providers  "
	}
	if len(label) >= labelWidth {
		return label
	}
	return label + welcomeSpaces[:labelWidth-len(label)]
}

// labeled is a line of the status. The label is empty for a line that goes on with the one above.
func labeled(label string, value ...span) []span {
	out := make([]span, 1+len(value))
	out[0] = note(padRightLabel(label))
	copy(out[1:], value)
	return out
}

// spanWrap holds pre-rendered ANSI prefix/suffix extracted from ansi.Style.Styled for one palette+style.
type spanWrap struct {
	pre string
	suf string
}

type paletteStyleCache struct {
	once      sync.Once
	bold      spanWrap
	muted     spanWrap
	azureBold spanWrap
	green     spanWrap
	amber     spanWrap
}

var welcomeStyleCache [4]paletteStyleCache

func buildSpanWrap(p palette, c color.Color, bold bool) spanWrap {
	if p == noColor {
		return spanWrap{}
	}
	style := ansi.Style{}
	if bold {
		style = style.Bold()
	}
	if c != nil {
		style = style.ForegroundColor(p.convert(c))
	}
	const sentinel = "\x00"
	rendered := p.apply(style, sentinel)
	if pre, suf, ok := strings.Cut(rendered, sentinel); ok {
		return spanWrap{pre: pre, suf: suf}
	}
	return spanWrap{}
}

func getPaletteStyles(p palette) *paletteStyleCache {
	if p < 0 || int(p) >= len(welcomeStyleCache) {
		return nil
	}
	c := &welcomeStyleCache[p]
	c.once.Do(func() {
		c.bold = buildSpanWrap(p, nil, true)
		c.muted = buildSpanWrap(p, muted, false)
		c.azureBold = buildSpanWrap(p, azure, true)
		c.green = buildSpanWrap(p, green, false)
		c.amber = buildSpanWrap(p, amber, false)
	})
	return c
}

func writeStyledSpan(b *bytes.Buffer, p palette, ps *paletteStyleCache, s span) {
	if s.text == "" {
		return
	}
	if (!s.bold && s.color == nil) || p == noColor {
		b.WriteString(s.text)
		return
	}
	if ps != nil {
		var w spanWrap
		switch {
		case s.bold && s.color == nil:
			w = ps.bold
		case !s.bold && s.color == muted:
			w = ps.muted
		case s.bold && s.color == azure:
			w = ps.azureBold
		case !s.bold && s.color == green:
			w = ps.green
		case !s.bold && s.color == amber:
			w = ps.amber
		default:
			w = buildSpanWrap(p, s.color, s.bold)
		}
		b.WriteString(w.pre)
		b.WriteString(s.text)
		b.WriteString(w.suf)
		return
	}
	style := ansi.Style{}
	if s.bold {
		style = style.Bold()
	}
	if s.color != nil {
		style = style.ForegroundColor(p.convert(s.color))
	}
	b.WriteString(p.apply(style, s.text))
}

func spanColumns(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] >= 0x7f {
			return ansi.StringWidth(s)
		}
	}
	return len(s)
}

func writeTrimmedLine(out *bytes.Buffer, s string) {
	end := len(s)
	for end > 0 && s[end-1] == ' ' {
		end--
	}
	out.WriteString(s[:end])
	out.WriteByte('\n')
}

func writeTrimmedBytes(out *bytes.Buffer, b []byte) {
	end := len(b)
	for end > 0 && b[end-1] == ' ' {
		end--
	}
	out.Write(b[:end])
	out.WriteByte('\n')
}

type welcomeRenderBufs struct {
	out  bytes.Buffer
	line bytes.Buffer
}

var welcomeOutBufPool = sync.Pool{
	New: func() any {
		b := &welcomeRenderBufs{}
		b.out.Grow(4096)
		b.line.Grow(256)
		return b
	},
}

type welcomeLineWriter struct {
	out     *bytes.Buffer
	lineBuf *bytes.Buffer
	t       terminal
	ps      *paletteStyleCache
	vis     int
}

func (lw *welcomeLineWriter) start() {
	lw.lineBuf.Reset()
	lw.lineBuf.WriteString(margin)
	lw.vis = len(margin)
}

func (lw *welcomeLineWriter) finish() {
	if lw.t.rich && lw.vis > lw.t.width {
		// A line that wraps would tear the banner apart.
		writeTrimmedLine(lw.out, ansi.Truncate(lw.lineBuf.String(), lw.t.width, "…"))
		return
	}
	writeTrimmedBytes(lw.out, lw.lineBuf.Bytes())
}

func (lw *welcomeLineWriter) wrapFor(c color.Color, bold bool) spanWrap {
	if lw.t.colors == noColor {
		return spanWrap{}
	}
	if lw.ps != nil {
		switch {
		case bold && c == nil:
			return lw.ps.bold
		case !bold && c == muted:
			return lw.ps.muted
		case bold && c == azure:
			return lw.ps.azureBold
		case !bold && c == green:
			return lw.ps.green
		case !bold && c == amber:
			return lw.ps.amber
		}
	}
	return buildSpanWrap(lw.t.colors, c, bold)
}

func (lw *welcomeLineWriter) label(name string) {
	lw.start()
	lbl := padRightLabel(name)
	lw.vis += len(lbl)
	w := lw.wrapFor(muted, false)
	lw.lineBuf.WriteString(w.pre)
	lw.lineBuf.WriteString(lbl)
	lw.lineBuf.WriteString(w.suf)
}

func (lw *welcomeLineWriter) plain(s string) {
	if s == "" {
		return
	}
	lw.vis += spanColumns(s)
	lw.lineBuf.WriteString(s)
}

func (lw *welcomeLineWriter) plainASCIIBytes(b []byte) {
	if len(b) == 0 {
		return
	}
	lw.vis += len(b)
	lw.lineBuf.Write(b)
}

func (lw *welcomeLineWriter) plainStrBytes(a string, b []byte) {
	if a == "" && len(b) == 0 {
		return
	}
	lw.vis += spanColumns(a) + spanColumnsBytes(b)
	lw.lineBuf.WriteString(a)
	lw.lineBuf.Write(b)
}

func (lw *welcomeLineWriter) styled(c color.Color, bold bool, s string) {
	if s == "" {
		return
	}
	lw.vis += spanColumns(s)
	w := lw.wrapFor(c, bold)
	lw.lineBuf.WriteString(w.pre)
	lw.lineBuf.WriteString(s)
	lw.lineBuf.WriteString(w.suf)
}

func (lw *welcomeLineWriter) styled2(c color.Color, bold bool, a, b string) {
	if a == "" && b == "" {
		return
	}
	lw.vis += spanColumns(a) + spanColumns(b)
	w := lw.wrapFor(c, bold)
	lw.lineBuf.WriteString(w.pre)
	lw.lineBuf.WriteString(a)
	lw.lineBuf.WriteString(b)
	lw.lineBuf.WriteString(w.suf)
}

func (lw *welcomeLineWriter) note(s string)                   { lw.styled(muted, false, s) }
func (lw *welcomeLineWriter) note2(a, b string)               { lw.styled2(muted, false, a, b) }
func (lw *welcomeLineWriter) bold(s string)                   { lw.styled(nil, true, s) }
func (lw *welcomeLineWriter) command(s string)                { lw.styled(azure, true, s) }
func (lw *welcomeLineWriter) colored(c color.Color, s string) { lw.styled(c, false, s) }
func (lw *welcomeLineWriter) sign(c color.Color, s string) {
	if !lw.t.rich {
		return
	}
	lw.styled2(c, false, s, " ")
}

func (lw *welcomeLineWriter) emitSpans(spans []span) {
	lw.start()
	for _, s := range spans {
		if s.text == "" {
			continue
		}
		lw.vis += spanColumns(s.text)
		writeStyledSpan(lw.lineBuf, lw.t.colors, lw.ps, s)
	}
	lw.finish()
}

func spanColumnsBytes(b []byte) int {
	for i := 0; i < len(b); i++ {
		if b[i] < 0x20 || b[i] >= 0x7f {
			return ansi.StringWidth(string(b))
		}
	}
	return len(b)
}

func render(w io.Writer, st Status, t terminal) {
	ps := getPaletteStyles(t.colors)

	var banner []string
	if t.rich && t.height >= bannerHeight {
		banner = bannerLines(t.width-2*len(margin), t.colors)
	}
	headerLines := 2
	if banner != nil {
		headerLines = len(banner) + 1
	}
	leading := 0
	if t.rich {
		leading = 1
	}
	cmds := buildCommands(st.Providers)
	cmdWidth, cmdWords := 0, 0
	for i := range cmds {
		cmdWidth = max(cmdWidth, len(cmds[i][0]))
		cmdWords = max(cmdWords, len(cmds[i][1]))
	}
	narrowCmds := t.rich && t.width < len(margin)+cmdWidth+3+cmdWords
	choiceLineCount := len(cmds)
	if narrowCmds {
		choiceLineCount *= 2
	}
	// The lines around the status, with the space between the parts and the prompt that follows.
	statusRoom := t.height - (leading + headerLines + 1) - choiceLineCount - 3

	bufs := welcomeOutBufPool.Get().(*welcomeRenderBufs)
	out := &bufs.out
	lineBuf := &bufs.line
	out.Reset()
	defer func() {
		if out.Cap() <= 64*1024 && lineBuf.Cap() <= 8*1024 {
			out.Reset()
			lineBuf.Reset()
			welcomeOutBufPool.Put(bufs)
		}
	}()

	lw := welcomeLineWriter{out: out, lineBuf: lineBuf, t: t, ps: ps}

	if t.rich {
		out.WriteByte('\n')
	}
	if banner != nil {
		for _, bLine := range banner {
			out.WriteString(margin)
			writeTrimmedLine(out, bLine)
		}
		lw.start()
		lw.plain(tagline)
		lw.note2("  ", st.Version)
		lw.finish()
	} else {
		lw.start()
		lw.bold("Kaji")
		lw.note2(" ", st.Version)
		lw.finish()
		lw.start()
		lw.note(tagline)
		lw.finish()
	}
	out.WriteByte('\n')
	emitStatus(&lw, st, statusRoom)
	out.WriteByte('\n')
	for i := range cmds {
		if narrowCmds {
			lw.start()
			lw.command(cmds[i][0])
			lw.finish()
			lw.start()
			lw.note2(margin, cmds[i][1])
			lw.finish()
			continue
		}
		lw.start()
		lw.command(cmds[i][0])
		lw.plain(welcomePadSpaces(cmdWidth - len(cmds[i][0]) + 3))
		lw.plain(cmds[i][1])
		lw.finish()
	}
	if t.rich {
		out.WriteByte('\n')
	}
	_, _ = w.Write(out.Bytes())
}

func welcomePadSpaces(n int) string {
	if n <= 0 {
		return ""
	}
	if n <= len(welcomeSpaces) {
		return welcomeSpaces[:n]
	}
	return strings.Repeat(" ", n)
}

func providerLineCount(p *Providers) int {
	if p == nil {
		return 1
	}
	if len(p.Failing) > 0 {
		return 2
	}
	return 1
}

// appendWhere appends " on port <port>" or " at <address>" to dst without allocating when clean.
func appendWhere(dst []byte, st Status) []byte {
	if st.Address == "" {
		return dst
	}
	address := clean(st.Address)
	if host, port, err := net.SplitHostPort(address); err == nil && !st.Remote {
		if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
			dst = append(dst, " on port "...)
			return append(dst, port...)
		}
	}
	dst = append(dst, " at "...)
	return append(dst, address...)
}

// emitStatus writes the daemon, host, and provider status lines directly via lw.
func emitStatus(lw *welcomeLineWriter, st Status, room int) {
	var atBuf [128]byte
	at := appendWhere(atBuf[:0], st)
	switch st.Daemon {
	case daemonStopped:
		lw.label("Daemon")
		lw.sign(amber, "○")
		lw.plain("not running")
		lw.finish()
		lw.label("Start it")
		lw.command("kaji daemon start")
		lw.finish()
		lw.label("At login")
		lw.command("kaji daemon service install")
		lw.finish()
		return
	case daemonSilent:
		lw.label("Daemon")
		lw.sign(amber, "●")
		lw.plainStrBytes("does not answer", at)
		lw.finish()
		lw.label("Check it")
		lw.command("kaji status")
		lw.finish()
		return
	case daemonUnreachable:
		lw.label("Daemon")
		lw.sign(amber, "●")
		lw.plainStrBytes("cannot be reached", at)
		lw.finish()
		lw.label("")
		lw.plain(clean(st.Problem))
		lw.finish()
		lw.label("Check it")
		lw.command("kaji status")
		lw.finish()
		return
	}
	lw.label("Daemon")
	lw.sign(green, "●")
	lw.plainStrBytes("running", at)
	if st.DaemonVersion != "" && st.DaemonVersion != st.Version {
		lw.styled2(amber, false, ", with version ", clean(st.DaemonVersion))
	}
	lw.finish()
	emitHostLines(lw, st, room-1-providerLineCount(st.Providers))
	emitProviderLines(lw, st.Providers)
}

func appendRunningCol(dst []byte, n int) []byte {
	var buf [32]byte
	digits := strconv.AppendInt(buf[:0], int64(n), 10)
	for pad := 3 - len(digits); pad > 0; pad-- {
		dst = append(dst, ' ')
	}
	dst = append(dst, digits...)
	return append(dst, " running"...)
}

func appendCPUPercent(dst []byte, pct float64) []byte {
	rounded := int(pct + 0.5)
	if pct < 0 {
		rounded = int(pct - 0.5)
	}
	var buf [16]byte
	digits := strconv.AppendInt(buf[:0], int64(rounded), 10)
	for pad := 3 - len(digits); pad > 0; pad-- {
		dst = append(dst, ' ')
	}
	dst = append(dst, digits...)
	return append(dst, '%')
}

func emitHostLines(lw *welcomeLineWriter, st Status, room int) {
	h := st.Hosts
	if h == nil {
		lw.label("Hosts")
		lw.plain("no answer yet")
		lw.note("  kaji cluster load asks again")
		lw.finish()
		return
	}
	var hdrBuf [96]byte
	hb := hdrBuf[:0]
	hb = strconv.AppendInt(hb, int64(h.Online), 10)
	if h.Online != h.Total {
		hb = append(hb, " of "...)
		hb = strconv.AppendInt(hb, int64(h.Total), 10)
	}
	hb = append(hb, " online, "...)
	hb = strconv.AppendInt(hb, int64(h.Running), 10)
	if h.Running == 1 {
		hb = append(hb, " session running"...)
	} else {
		hb = append(hb, " sessions running"...)
	}
	lw.label("Hosts")
	lw.plainASCIIBytes(hb)
	if h.Next == "" {
		lw.colored(amber, ", none has room")
	}
	lw.finish()

	list := h.List
	if lw.t.rich && (lw.t.width < tableWidth || len(list) > room-1) {
		for _, line := range hostFlow(list, lw.t, max(1, room-1)) {
			lw.emitSpans(line)
		}
		return
	}
	var nameStack [16]string
	var widthStack [16]int
	var hostNames []string
	var hostWidths []int
	if len(list) <= len(nameStack) {
		hostNames = nameStack[:len(list)]
		hostWidths = widthStack[:len(list)]
	} else {
		hostNames = make([]string, len(list))
		hostWidths = make([]int, len(list))
	}
	names := 0
	for i := range list {
		name := hostName(list[i])
		w := spanColumns(name)
		hostNames[i] = name
		hostWidths[i] = w
		if w > names {
			names = w
		}
	}
	var cpuBuf [16]byte
	var runBuf [32]byte
	for i := range list {
		host := list[i]
		lw.label("")
		lw.plain(hostNames[i])
		lw.plain(welcomePadSpaces(names - hostWidths[i] + 2))
		if host.Online {
			lw.note("CPU ")
			c := color.Color(green)
			filled := 0
			var pctBytes []byte
			if host.CPU != nil {
				pctBytes = appendCPUPercent(cpuBuf[:0], *host.CPU)
				filled = min(meterWidth, max(0, int(*host.CPU*meterWidth/100+0.5)))
				if *host.CPU >= 80 {
					c = amber
				}
			}
			if lw.t.rich {
				if filled > 0 {
					w := lw.wrapFor(c, false)
					lw.vis += filled
					lw.lineBuf.WriteString(w.pre)
					lw.lineBuf.WriteString(meterFilled[filled])
					lw.lineBuf.WriteString(w.suf)
				}
				rem := meterWidth - filled
				w := lw.wrapFor(muted, false)
				lw.vis += rem + 1
				lw.lineBuf.WriteString(w.pre)
				lw.lineBuf.WriteString(meterEmpty[rem])
				lw.lineBuf.WriteString(w.suf)
			}
			if host.CPU != nil {
				lw.plainASCIIBytes(pctBytes)
			} else {
				lw.plain("   -")
			}
			lw.plainASCIIBytes(appendRunningCol(runBuf[:0], host.Running))
		}
		if w1, w2, w3, n, c := hostNoteParts(host, st.Remote); n > 0 {
			w := lw.wrapFor(c, false)
			lw.lineBuf.WriteString(w.pre)
			if host.Online {
				lw.lineBuf.WriteString("  ")
				lw.vis += 2
			}
			lw.lineBuf.WriteString(w1)
			lw.vis += len(w1)
			if n >= 2 {
				lw.lineBuf.WriteString(", ")
				lw.lineBuf.WriteString(w2)
				lw.vis += 2 + len(w2)
			}
			if n >= 3 {
				lw.lineBuf.WriteString(", ")
				lw.lineBuf.WriteString(w3)
				lw.vis += 2 + len(w3)
			}
			lw.lineBuf.WriteString(w.suf)
		}
		lw.finish()
	}
}

// hostFlow names the hosts one after the other in at most room lines, for a window that is too low or too narrow for a table.
func hostFlow(list []Host, t terminal, room int) [][]span {
	width := t.width - len(margin) - labelWidth
	var lines [][]span
	var line []span
	used := 0
	for i, h := range list {
		words, c := hostNote(Host{Reason: h.Reason, Next: h.Next}, false)
		if words == "" {
			words = "no reading"
			if h.CPU != nil {
				words = fmt.Sprintf("CPU %.0f%%", *h.CPU)
			}
		}
		name, comma, reserve := hostName(h)+" ", "", 0
		if i < len(list)-1 {
			comma = ", "
			if len(lines) == room-1 {
				// For the number of those that are left out.
				reserve = 4
			}
		}
		size := ansi.StringWidth(name + words + strings.TrimSpace(comma))
		if used > 0 && used+size+reserve > width {
			if len(lines) == room-1 {
				line = append(line, note(fmt.Sprintf("+%d", len(list)-i)))
				break
			}
			lines, line, used = append(lines, labeled("", line...)), nil, 0
		}
		line = append(line, plain(name), colored(c, words), note(comma))
		used += size + 1
	}
	if len(line) > 0 {
		lines = append(lines, labeled("", line...))
	}
	return lines
}

func hostName(h Host) string {
	s := clean(h.Name)
	if len(s) <= 18 && spanColumns(s) <= 18 {
		return s
	}
	return ansi.Truncate(s, 18, "...")
}

var (
	meterFilled = [meterWidth + 1]string{"", "━", "━━", "━━━", "━━━━", "━━━━━", "━━━━━━"}
	meterEmpty  = [meterWidth + 1]string{" ", "─ ", "── ", "─── ", "──── ", "───── ", "────── "}
)

// hostNoteParts returns the note parts for a host without concatenating into a temporary string.
func hostNoteParts(h Host, remote bool) (w1, w2, w3 string, n int, c color.Color) {
	c = color.Color(muted)
	var reason string
	switch h.Reason {
	case "":
	case protocol.PlacementOffline:
		reason = "offline"
	case protocol.PlacementNoAnswer:
		reason = "no answer"
	case protocol.PlacementOutdated:
		reason = "needs an update"
	case protocol.PlacementSessions:
		reason = "sessions full"
	case protocol.PlacementCPU:
		reason = "CPU full"
	case protocol.PlacementMemory:
		reason = "memory full"
	case protocol.PlacementDisk:
		reason = "disk full"
	case protocol.PlacementNoSlot:
		reason = "no free slot"
	case protocol.PlacementDraining:
		reason = "restarting"
	default:
		reason = "takes no work"
	}
	if h.Reason != "" {
		c = amber
	}
	add := func(w string) {
		switch n {
		case 0:
			w1 = w
		case 1:
			w2 = w
		case 2:
			w3 = w
		}
		n++
	}
	if reason != "" {
		add(reason)
	}
	if h.Next {
		add("next in line")
		c = green
	}
	if h.Own && !remote {
		add("this computer")
	}
	return w1, w2, w3, n, c
}

// hostNote says what is special about a host.
func hostNote(h Host, remote bool) (string, color.Color) {
	w1, w2, w3, n, c := hostNoteParts(h, remote)
	switch n {
	case 0:
		return "", c
	case 1:
		return w1, c
	case 2:
		return w1 + ", " + w2, c
	default:
		return w1 + ", " + w2 + ", " + w3, c
	}
}

func emitProviderLines(lw *welcomeLineWriter, p *Providers) {
	if p == nil {
		lw.label("Providers")
		lw.plain("no answer yet")
		lw.note("  kaji provider ls asks again")
		lw.finish()
		return
	}
	var countBuf [32]byte
	if len(p.Ready) == 0 {
		lw.label("Providers")
		lw.colored(amber, "none ready")
		lw.note(" to work, see ")
		lw.command("kaji provider ls")
		lw.finish()
	} else {
		cb := strconv.AppendInt(countBuf[:0], int64(len(p.Ready)), 10)
		cb = append(cb, " ready"...)
		lw.label("Providers")
		lw.plainASCIIBytes(cb)
		lw.writeNoteFit("  ", "", p.Ready, len(cb)+2)
		lw.finish()
	}
	if len(p.Failing) > 0 {
		cb := strconv.AppendInt(countBuf[:0], int64(len(p.Failing)), 10)
		cb = append(cb, " failing"...)
		const help = "kaji provider ls"
		lw.label("")
		w := lw.wrapFor(amber, false)
		lw.vis += len(cb)
		lw.lineBuf.WriteString(w.pre)
		lw.lineBuf.Write(cb)
		lw.lineBuf.WriteString(w.suf)
		lw.writeNoteFit("  ", "  ", p.Failing, len(cb)+len(help)+4)
		lw.command(help)
		lw.finish()
	}
}

// writeNoteFit writes prefix + fit(names, t, taken) + suffix styled as muted directly into lw.lineBuf without allocating.
func (lw *welcomeLineWriter) writeNoteFit(prefix, suffix string, names []string, taken int) {
	w := lw.wrapFor(muted, false)
	lw.lineBuf.WriteString(w.pre)
	lw.lineBuf.WriteString(prefix)
	lw.vis += len(prefix)
	room := lw.t.width - len(margin) - labelWidth - taken
	used := 0
	var remBuf [16]byte
	for i, name := range names {
		c := clean(name)
		cw := spanColumns(c)
		sep := 0
		if i > 0 {
			sep = 2
		}
		restWidth := 0
		if rem := len(names) - i - 1; rem > 0 {
			restWidth = 3
			for x := rem; x >= 10; x /= 10 {
				restWidth++
			}
		}
		if lw.t.rich && i > 0 && used+sep+cw+restWidth > room {
			rb := append(remBuf[:0], " +"...)
			rb = strconv.AppendInt(rb, int64(len(names)-i), 10)
			lw.lineBuf.Write(rb)
			lw.vis += len(rb)
			break
		}
		if i > 0 {
			lw.lineBuf.WriteString(", ")
		}
		lw.lineBuf.WriteString(c)
		used += sep + cw
		lw.vis += sep + cw
	}
	lw.lineBuf.WriteString(suffix)
	lw.vis += len(suffix)
	lw.lineBuf.WriteString(w.suf)
}

// clean takes control sequences out of text that comes from elsewhere, such as the name of a host.
func clean(s string) string {
	cleanASCII := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c != 0x7f && c != 0xc2 {
			continue
		}
		if c < 0x20 || c == 0x7f {
			cleanASCII = false
			break
		}
		if i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9f {
			cleanASCII = false
			break
		}
	}
	if cleanASCII {
		return s
	}
	if strings.IndexByte(s, '\x1b') >= 0 || strings.IndexByte(s, 0xc2) >= 0 {
		s = ansi.Strip(s)
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}
