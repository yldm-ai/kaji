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

// commands are the few that matter at the start, and the one that lists the rest. The first names a provider, because kaji run without one uses the demo agent.
func commands(p *Providers) [][2]string {
	provider := "claude"
	// A longer name would push the explanations out of the window.
	if p != nil && p.Use != "" && len(p.Use) <= 20 {
		provider = p.Use
	}
	return [][2]string{
		{"kaji run --provider " + provider + ` "fix the bug"`, "Give an agent a task"},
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
func command(s string) span                { return span{text: s, color: azure, bold: true} }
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

func render(w io.Writer, st Status, t terminal) {
	ps := getPaletteStyles(t.colors)
	paintInto := func(dst *bytes.Buffer, spans []span) int {
		dst.Reset()
		dst.WriteString(margin)
		vis := len(margin)
		for _, s := range spans {
			if s.text == "" {
				continue
			}
			vis += spanColumns(s.text)
			writeStyledSpan(dst, t.colors, ps, s)
		}
		return vis
	}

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
	choices := commandLines(commands(st.Providers), t)
	// The lines around the status, with the space between the parts and the prompt that follows.
	statusLines := status(st, t, t.height-(leading+headerLines+1)-len(choices)-3)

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

	emitSpans := func(spans []span) {
		vis := paintInto(lineBuf, spans)
		if t.rich && vis > t.width {
			// A line that wraps would tear the banner apart.
			writeTrimmedLine(out, ansi.Truncate(lineBuf.String(), t.width, "…"))
			return
		}
		writeTrimmedBytes(out, lineBuf.Bytes())
	}

	if t.rich {
		out.WriteByte('\n')
	}
	if banner != nil {
		for _, bLine := range banner {
			out.WriteString(margin)
			writeTrimmedLine(out, bLine)
		}
		emitSpans([]span{plain(tagline), note("  " + st.Version)})
	} else {
		emitSpans([]span{{text: "Kaji", bold: true}, note(" " + st.Version)})
		emitSpans([]span{note(tagline)})
	}
	out.WriteByte('\n')
	for _, line := range statusLines {
		emitSpans(line)
	}
	out.WriteByte('\n')
	for _, line := range choices {
		emitSpans(line)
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

func commandLines(commands [][2]string, t terminal) [][]span {
	width, words := 0, 0
	for _, c := range commands {
		width, words = max(width, len(c[0])), max(words, len(c[1]))
	}
	lines := make([][]span, 0, len(commands))
	for _, c := range commands {
		// A narrow window has no room for the explanations beside the commands.
		if t.rich && t.width < len(margin)+width+3+words {
			lines = append(lines, []span{command(c[0])}, []span{note(margin + c[1])})
			continue
		}
		lines = append(lines, []span{command(c[0]), plain(welcomePadSpaces(width - len(c[0]) + 3)), plain(c[1])})
	}
	return lines
}

// status puts the state into words, in about room lines if the terminal is that low.
func status(st Status, t terminal, room int) [][]span {
	sign := func(c color.Color, s string) span {
		if !t.rich {
			return span{}
		}
		return colored(c, s+" ")
	}
	at := ""
	if st.Address != "" {
		at = " " + where(st)
	}
	var lines [][]span
	switch st.Daemon {
	case daemonStopped:
		return append(lines,
			labeled("Daemon", sign(amber, "○"), plain("not running")),
			labeled("Start it", command("kaji daemon start")),
			labeled("At login", command("kaji daemon service install")),
		)
	case daemonSilent:
		return append(lines,
			labeled("Daemon", sign(amber, "●"), plain("does not answer"+at)),
			labeled("Check it", command("kaji status")),
		)
	case daemonUnreachable:
		return append(lines,
			labeled("Daemon", sign(amber, "●"), plain("cannot be reached"+at)),
			labeled("", plain(clean(st.Problem))),
			labeled("Check it", command("kaji status")),
		)
	}
	running := labeled("Daemon", sign(green, "●"), plain("running"+at))
	if st.DaemonVersion != "" && st.DaemonVersion != st.Version {
		running = append(running, colored(amber, ", with version "+clean(st.DaemonVersion)))
	}
	lines = append(lines, running)
	providers := providerLines(st.Providers, t)
	lines = append(lines, hostLines(st, t, room-len(lines)-len(providers))...)
	return append(lines, providers...)
}

// where says how the daemon is reached. A daemon that listens on every address has none to name.
func where(st Status) string {
	address := clean(st.Address)
	if host, port, err := net.SplitHostPort(address); err == nil && !st.Remote {
		if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
			return "on port " + port
		}
	}
	return "at " + address
}

func formatRunningCol(n int) string {
	var buf [32]byte
	digits := strconv.AppendInt(buf[:0], int64(n), 10)
	var out [32]byte
	p := 0
	for pad := 3 - len(digits); pad > 0; pad-- {
		out[p] = ' '
		p++
	}
	p += copy(out[p:], digits)
	p += copy(out[p:], " running")
	return string(out[:p])
}

func formatCPUPercent(pct float64) string {
	rounded := int(pct + 0.5)
	if pct < 0 {
		rounded = int(pct - 0.5)
	}
	var buf [16]byte
	digits := strconv.AppendInt(buf[:0], int64(rounded), 10)
	var out [16]byte
	p := 0
	for pad := 3 - len(digits); pad > 0; pad-- {
		out[p] = ' '
		p++
	}
	p += copy(out[p:], digits)
	out[p] = '%'
	return string(out[:p+1])
}

func hostLines(st Status, t terminal, room int) [][]span {
	h := st.Hosts
	if h == nil {
		return [][]span{labeled("Hosts", plain("no answer yet"), note("  kaji cluster load asks again"))}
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
	firstLine := make([]span, 0, 3)
	firstLine = append(firstLine, note(padRightLabel("Hosts")), plain(string(hb)))
	if h.Next == "" {
		firstLine = append(firstLine, colored(amber, ", none has room"))
	}
	list := h.List
	if t.rich && (t.width < tableWidth || len(list) > room-1) {
		flow := hostFlow(list, t, max(1, room-1))
		lines := make([][]span, 1+len(flow))
		lines[0] = firstLine
		copy(lines[1:], flow)
		return lines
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
	for i, host := range list {
		name := hostName(host)
		w := spanColumns(name)
		hostNames[i] = name
		hostWidths[i] = w
		if w > names {
			names = w
		}
	}
	lines := make([][]span, 1, 1+len(list))
	lines[0] = firstLine
	for i, host := range list {
		name := hostNames[i]
		line := make([]span, 0, 10)
		line = append(line, note(padRightLabel("")), plain(name), plain(welcomePadSpaces(names-hostWidths[i]+2)))
		if host.Online {
			line = appendCPU(line, host, t)
			line = append(line, plain(formatRunningCol(host.Running)))
		}
		if words, c := hostNote(host, st.Remote); words != "" {
			if host.Online {
				line = append(line, colored(c, "  "+words))
			} else {
				line = append(line, colored(c, words))
			}
		}
		lines = append(lines, line)
	}
	return lines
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

// appendCPU appends the fixed-width CPU column spans to dst.
func appendCPU(dst []span, h Host, t terminal) []span {
	dst = append(dst, note("CPU "))
	percent, c := "   -", color.Color(green)
	filled := 0
	if h.CPU != nil {
		percent = formatCPUPercent(*h.CPU)
		filled = min(meterWidth, max(0, int(*h.CPU*meterWidth/100+0.5)))
		if *h.CPU >= 80 {
			c = amber
		}
	}
	if t.rich {
		dst = append(dst, colored(c, meterFilled[filled]), note(meterEmpty[meterWidth-filled]))
	}
	return append(dst, plain(percent))
}

// hostNote says what is special about a host.
func hostNote(h Host, remote bool) (string, color.Color) {
	c := color.Color(muted)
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
	var w1, w2, w3 string
	n := 0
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

func providerLines(p *Providers, t terminal) [][]span {
	if p == nil {
		return [][]span{labeled("Providers", plain("no answer yet"), note("  kaji provider ls asks again"))}
	}
	var lines [][]span
	if len(p.Ready) == 0 {
		lines = append(lines, labeled("Providers", colored(amber, "none ready"), note(" to work, see "), command("kaji provider ls")))
	} else {
		count := strconv.Itoa(len(p.Ready)) + " ready"
		lines = append(lines, labeled("Providers", plain(count), note("  "+fit(p.Ready, t, len(count)+2))))
	}
	if len(p.Failing) > 0 {
		count := strconv.Itoa(len(p.Failing)) + " failing"
		const help = "kaji provider ls"
		lines = append(lines, labeled("", colored(amber, count), note("  "+fit(p.Failing, t, len(count)+len(help)+4)+"  "), command(help)))
	}
	return lines
}

// fit joins as many names as have room beside the taken columns and counts the rest.
func fit(names []string, t terminal, taken int) string {
	if len(names) == 0 {
		return ""
	}
	room := t.width - len(margin) - labelWidth - taken
	var b strings.Builder
	est := len(names) * 12
	b.Grow(est)
	used := 0
	for i, name := range names {
		c := clean(name)
		cw := spanColumns(c)
		sep := 0
		if i > 0 {
			sep = 2
		}
		restWidth := 0
		if rem := len(names) - i - 1; rem > 0 {
			// " +" + decimal digits
			restWidth = 2 + 1
			for x := rem; x >= 10; x /= 10 {
				restWidth++
			}
		}
		if t.rich && i > 0 && used+sep+cw+restWidth > room {
			b.WriteString(" +")
			b.WriteString(strconv.Itoa(len(names) - i))
			return b.String()
		}
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(c)
		used += sep + cw
	}
	return b.String()
}

// clean takes control sequences out of text that comes from elsewhere, such as the name of a host.
func clean(s string) string {
	cleanASCII := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c < 0x7f {
			continue
		}
		if c < 0x20 || c == 0x7f {
			cleanASCII = false
			break
		}
		if c == 0xc2 && i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9f {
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
