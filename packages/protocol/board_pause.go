package protocol

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	dayMinutes = 24 * 60
	// maxPauseRanges bounds how many ranges pause hours have.
	maxPauseRanges = 24
)

// pauseRange is one range of pause hours in minutes of the day, [from, to). One that ends before it starts runs past midnight.
type pauseRange struct{ from, to int }

// pauseSigns puts what input methods write for the signs of a range into the usual ones.
var pauseSigns = strings.NewReplacer("：", ":", "–", "-", "—", "-", "－", "-", "−", "-", "~", "-", "～", "-", "〜", "-", "，", ",", "、", ",", ";", ",", "；", ",", "\n", ",")

var (
	pauseDash  = regexp.MustCompile(`\s*-\s*`)
	pauseEntry = regexp.MustCompile(`^(\d{1,2})(?::(\d{2}))?-(\d{1,2})(?::(\d{2}))?$`)
)

// NormalizePauseHours reads the hours of the day in which a board's auto-run starts nothing, such as "14-18, 22:30-6", and returns them as BoardAutoRun.Pause holds them. Empty means none.
func NormalizePauseHours(s string) (string, error) {
	var rangeBuf [maxPauseRanges]pauseRange
	ranges, err := parsePauseHoursInto(s, &rangeBuf)
	if err != nil {
		return "", err
	}
	if len(ranges) == 0 {
		return "", nil
	}
	var outBuf [maxPauseRanges*13 - 2]byte
	out := outBuf[:0]
	for i, r := range ranges {
		if i > 0 {
			out = append(out, ',', ' ')
		}
		fh, fm := r.from/60, r.from%60
		th, tm := r.to/60, r.to%60
		out = append(out,
			byte('0'+fh/10), byte('0'+fh%10), ':', byte('0'+fm/10), byte('0'+fm%10),
			'-',
			byte('0'+th/10), byte('0'+th%10), ':', byte('0'+tm/10), byte('0'+tm%10),
		)
	}
	return string(out), nil
}

func isPauseASCIISep(c byte) bool {
	return c == ',' || c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ';'
}

func parsePauseClockASCII(s string, i int) (minutes int, next int, ok bool) {
	n := len(s)
	if i >= n || s[i] < '0' || s[i] > '9' {
		return 0, i, false
	}
	h := int(s[i] - '0')
	i++
	if i < n && s[i] >= '0' && s[i] <= '9' {
		h = h*10 + int(s[i]-'0')
		i++
	}
	m := 0
	if i < n && s[i] == ':' {
		i++
		if i+2 > n || s[i] < '0' || s[i] > '9' || s[i+1] < '0' || s[i+1] > '9' {
			return 0, i, false
		}
		m = int(s[i]-'0')*10 + int(s[i+1]-'0')
		i += 2
	}
	if h > 24 || m > 59 || (h == 24 && m > 0) {
		return 0, i, false
	}
	return (h*60 + m) % dayMinutes, i, true
}

func coversWholeDay(ranges []pauseRange) bool {
	if len(ranges) < 2 {
		return false
	}
	var segsBuf [maxPauseRanges * 2]pauseRange
	segs := segsBuf[:0]
	for _, r := range ranges {
		if r.from < r.to {
			segs = append(segs, r)
		} else {
			segs = append(segs, pauseRange{r.from, dayMinutes}, pauseRange{0, r.to})
		}
	}
	slices.SortFunc(segs, func(a, b pauseRange) int {
		if a.from != b.from {
			return a.from - b.from
		}
		return a.to - b.to
	})
	if segs[0].from > 0 {
		return false
	}
	reach := segs[0].to
	for _, seg := range segs[1:] {
		if seg.from > reach {
			return false
		}
		if seg.to > reach {
			reach = seg.to
		}
		if reach >= dayMinutes {
			return true
		}
	}
	return reach >= dayMinutes
}

// parsePauseHoursASCII parses pure-ASCII pause specs without regexes or heap allocations.
// Returns ok=false on non-ASCII or malformed inputs so the caller falls back to parsePauseHoursSlow for exact error messages.
func parsePauseHoursASCII(s string, buf *[maxPauseRanges]pauseRange) ([]pauseRange, bool) {
	out := buf[:0]
	n := len(s)
	i := 0
	for i < n {
		for i < n && isPauseASCIISep(s[i]) {
			i++
		}
		if i >= n {
			break
		}
		from, next, ok := parsePauseClockASCII(s, i)
		if !ok {
			return nil, false
		}
		i = next
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r') {
			i++
		}
		if i >= n || (s[i] != '-' && s[i] != '~') {
			return nil, false
		}
		i++
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r') {
			i++
		}
		to, next, ok := parsePauseClockASCII(s, i)
		if !ok || from == to {
			return nil, false
		}
		i = next
		if i < n && !isPauseASCIISep(s[i]) {
			return nil, false
		}
		if len(out) >= maxPauseRanges {
			return nil, false
		}
		out = append(out, pauseRange{from, to})
	}
	if coversWholeDay(out) {
		return nil, false
	}
	return out, true
}

func parsePauseHoursInto(s string, buf *[maxPauseRanges]pauseRange) ([]pauseRange, error) {
	if out, ok := parsePauseHoursASCII(s, buf); ok {
		return out, nil
	}
	return parsePauseHoursSlow(s)
}

func parsePauseHoursSlow(s string) ([]pauseRange, error) {
	s = strings.Map(func(r rune) rune {
		if r >= '０' && r <= '９' {
			return '0' + r - '０'
		}
		return r
	}, pauseSigns.Replace(s))
	var out []pauseRange
	for _, part := range strings.FieldsFunc(pauseDash.ReplaceAllString(s, "-"), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\r' || r == '　' }) {
		m := pauseEntry.FindStringSubmatch(part)
		if m == nil {
			return nil, fmt.Errorf("%q is not a range of hours, which looks like 14:00-18:00", part)
		}
		from, ok := clockMinutes(m[1], m[2])
		to, okTo := clockMinutes(m[3], m[4])
		if !ok || !okTo || from == to {
			return nil, fmt.Errorf("%q is not a range of hours, which looks like 14:00-18:00", part)
		}
		out = append(out, pauseRange{from, to})
	}
	if len(out) > maxPauseRanges {
		return nil, fmt.Errorf("pause hours have at most %d ranges", maxPauseRanges)
	}
	if coversWholeDay(out) {
		return nil, fmt.Errorf("the pause hours cover the whole day; turn auto-run off instead")
	}
	return out, nil
}

// clockMinutes is the minute of the day of a clock time, where 24:00 is midnight.
func clockMinutes(hour, minute string) (int, bool) {
	h, _ := strconv.Atoi(hour)
	m, _ := strconv.Atoi(minute)
	if h > 24 || m > 59 || h == 24 && m > 0 {
		return 0, false
	}
	return (h*60 + m) % dayMinutes, true
}

// PauseEnd is when auto-run may start cards again, for a time at within the pause hours, which are read in at's time zone. It is zero outside of them.
func (a BoardAutoRun) PauseEnd(at time.Time) time.Time {
	if a.Pause == "" {
		return time.Time{}
	}
	var rangeBuf [maxPauseRanges]pauseRange
	ranges, err := parsePauseHoursInto(a.Pause, &rangeBuf)
	if err != nil {
		return time.Time{}
	}
	var end time.Time
	// Ranges can meet or overlap, so the end of one may lie in the next. They leave some time of the day free, which ends the walk.
	for t, moved := at, true; moved; {
		moved = false
		now := t.Hour()*60 + t.Minute()
		for _, r := range ranges {
			days := 0
			switch {
			case r.from < r.to:
				if now < r.from || now >= r.to {
					continue
				}
			case now >= r.from:
				days = 1
			case now >= r.to:
				continue
			}
			next := time.Date(t.Year(), t.Month(), t.Day()+days, r.to/60, r.to%60, 0, 0, t.Location())
			if next.After(t) {
				t, end, moved = next, next, true
				break
			}
		}
	}
	return end
}
