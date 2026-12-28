package client

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// jsonDocs writes JSON for a type the way a daemon would, with now and then something a newer, an older or a broken one could send.
type jsonDocs struct {
	*rand.Rand
	// odd is one in how many values is unusual.
	odd int
}

func (d jsonDocs) unusual() bool { return d.IntN(d.odd) == 0 }

func (d jsonDocs) pick(of ...string) string { return of[d.IntN(len(of))] }

func (d jsonDocs) space() string {
	if d.unusual() {
		return d.pick(" ", "\n", "\t", "\r\n", "  ")
	}
	return ""
}

func (d jsonDocs) str() string {
	if d.unusual() {
		return d.pick(`"\u0041"`, `"\u65e5\u672c"`, `"\ud83d\ude00"`, `"\ud83d"`, `"\ude00x"`, "\"a\xffb\"", "\"\xe6\x97\"", "\"\xed\xa0\x80\"", "\"a\nb\"", "\"\x00\"", `"\x"`, `"\`, `"`, `null`, `7`, `true`, `{}`, `[]`, `"\u12"`, "\"\u2028\"")
	}
	var b strings.Builder
	b.WriteByte('"')
	for range d.IntN(4) {
		b.WriteString(d.pick("se-1", "timeline", "tool_call", "running", "shell", "completed", "tail", "idle", "ready", "text", "warning", "日本語のテスト", "中文，测试。", "😀", `\n`, `\r\n`, `\"`, `\\`, `\/`, `\b`, `\f`, `\t`, "<b>&", " ", "é", strings.Repeat("long ", 150)))
	}
	b.WriteByte('"')
	return b.String()
}

func (d jsonDocs) number() string {
	if d.unusual() {
		return d.pick("01", "-01", "00", "-", "+1", "1.0", "1.5", "1e3", "1E3", ".5", "9223372036854775807", "9223372036854775808", "9223372036854775809", "-9223372036854775808", "-9223372036854775809", "92233720368547758070", "18446744073709551616", "255", "256", "-1", `"7"`, "null", "true", "0x10", "1_000")
	}
	return d.pick("0", "7", "-0", "12", "1798365600000")
}

func (d jsonDocs) moment() string {
	if d.unusual() {
		return d.pick(`"2026-12-28T10:20:30+09:00"`, `"2026-02-30T10:20:30Z"`, `"2024-02-29T10:20:30Z"`, `"2026-02-29T10:20:30Z"`, `"2026-12-28T24:00:00Z"`, `"2026-12-28T10:20:60Z"`, `"2026-12-28t10:20:30z"`, `"2026-12-28T10:20:30.Z"`, `"2026-12-28T10:20:30,5Z"`, `"2026-12-28T10:20:30.1234567891Z"`, `"2026-12-28T1:20:30Z"`, `"0000-01-01T00:00:00Z"`, `"9999-12-31T23:59:59.999999999Z"`, `"2026-12-28 10:20:30Z"`, `"2026-13-01T00:00:00Z"`, `"2026-00-01T00:00:00Z"`, `""`, `null`, `7`, `"2026-12-28T10:20:3\u0030Z"`)
	}
	return d.pick(`"0001-01-01T00:00:00Z"`, `"2026-12-28T10:20:30Z"`, `"2026-12-28T10:20:30.5Z"`, `"2026-12-28T10:20:30.000006Z"`, `"2026-12-28T10:20:30.123456789Z"`)
}

func (d jsonDocs) value(t reflect.Type) string {
	if t == reflect.TypeFor[time.Time]() {
		return d.moment()
	}
	switch t.Kind() {
	case reflect.String:
		return d.str()
	case reflect.Bool:
		if d.unusual() {
			return d.pick("null", "True", "tru", `"true"`, "1", "truefalse")
		}
		return d.pick("true", "false")
	case reflect.Int, reflect.Int64, reflect.Uint8, reflect.Float64:
		return d.number()
	}
	if d.unusual() {
		return d.pick("null", "{}", "[]", `""`, "0", "nul")
	}
	switch t.Kind() {
	case reflect.Pointer:
		return d.value(t.Elem())
	case reflect.Slice:
		all := make([]string, d.IntN(4))
		for i := range all {
			all[i] = d.space() + d.value(t.Elem()) + d.space()
		}
		return "[" + strings.Join(all, ",") + "]"
	case reflect.Map:
		if t.Key().Kind() == reflect.String && t.Elem().Kind() == reflect.String {
			n := d.IntN(3)
			all := make([]string, n)
			for i := range all {
				all[i] = d.space() + d.str() + d.space() + ":" + d.space() + d.str() + d.space()
			}
			return "{" + strings.Join(all, ",") + "}"
		}
		return d.pick("{}", `{"a":1}`, "null")
	case reflect.Struct:
		return d.object(t)
	default:
		return d.pick("{}", `{"a":1}`, "null")
	}
}

func (d jsonDocs) object(t reflect.Type) string {
	var members []string
	member := func(key, value string) {
		members = append(members, d.space()+`"`+key+`"`+d.space()+":"+d.space()+value+d.space())
	}
	for i := range t.NumField() {
		f := t.Field(i)
		key, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		simple := f.Type.Kind() != reflect.Map && f.Type.Kind() != reflect.Interface
		switch f.Type {
		case reflect.TypeFor[*protocol.TimelineRow](), reflect.TypeFor[*protocol.ToolCallDetail](), reflect.TypeFor[*protocol.TerminalActivity](), reflect.TypeFor[*protocol.TimelineCursor](), reflect.TypeFor[[]protocol.TimelineRow](), reflect.TypeFor[[]int64](), reflect.TypeFor[*int]():
		default:
			simple = simple && f.Type.Kind() != reflect.Pointer && f.Type.Kind() != reflect.Slice
		}
		if !simple && d.IntN(150) != 0 || simple && d.IntN(3) == 0 {
			continue
		}
		member(key, d.value(f.Type))
		if d.unusual() {
			member(key, d.value(f.Type))
		}
		if d.IntN(4*d.odd) == 0 {
			member(strings.ToUpper(key), d.value(f.Type))
		}
	}
	if d.IntN(4*d.odd) == 0 {
		member("addedLater", d.pick("null", "{}", `"x"`, "[1,{}]"))
	}
	d.Shuffle(len(members), func(i, j int) { members[i], members[j] = members[j], members[i] })
	if d.IntN(4*d.odd) == 0 {
		return "{" + strings.Join(members, ",") + ",}"
	}
	return "{" + strings.Join(members, ",") + "}"
}

// likeJSON checks that fast either leaves raw to encoding/json or reads it as that does. It reports whether fast took raw.
func likeJSON[T any](t *testing.T, raw []byte, fast func([]byte, *T) bool) bool {
	t.Helper()
	var want, got T
	err := json.Unmarshal(raw, &want)
	// What was read may not change with the frame it came from.
	frame := bytes.Clone(raw)
	took := fast(frame, &got)
	for i := range frame {
		frame[i] = 'X'
	}
	if !took {
		var after T
		if (json.Unmarshal(raw, &got) == nil) != (err == nil) || json.Unmarshal(raw, &after) == nil && !reflect.DeepEqual(got, after) {
			t.Fatalf("what the fast reader left behind changes the result of encoding/json for %q", raw)
		}
		return false
	}
	if err != nil {
		t.Fatalf("the fast reader took %q, which encoding/json refuses: %v", raw, err)
	}
	if !reflect.DeepEqual(got, want) {
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(want)
		t.Fatalf("%q\n read as %s\n want    %s", raw, a, b)
	}
	return true
}

func readsLikeJSON[T any](t *testing.T, fast func([]byte, *T) bool) {
	typ := reflect.TypeFor[T]()
	t.Run(typ.Name(), func(t *testing.T) {
		// Each field on its own, also the ones that only encoding/json reads.
		for i := range typ.NumField() {
			usual := jsonDocs{rand.New(rand.NewPCG(1, uint64(i))), 1 << 30}
			key, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
			for range 50 {
				likeJSON(t, []byte(`{"`+key+`":`+usual.value(typ.Field(i).Type)+`}`), fast)
			}
		}
		took := 0
		const runs = 40000
		for n := range runs {
			d := jsonDocs{rand.New(rand.NewPCG(uint64(n), 2)), 5 + n%400}
			raw := []byte(d.value(typ))
			if n%5 == 0 && len(raw) > 0 {
				switch at := d.IntN(len(raw)); d.IntN(3) {
				case 0:
					raw = raw[:at]
				case 1:
					raw[at] = d.pick(`"`, "{", "}", ",", ":", "\\", "0", "\xff", " ")[0]
				default:
					raw = append(raw, d.pick(" ", "\n", "x", "{}", "\x00")...)
				}
			}
			if likeJSON(t, raw, fast) {
				took++
			}
		}
		if took < runs/10 {
			t.Errorf("the fast reader took only %d of %d", took, runs)
		}
	})
}

func TestFastReadersReadLikeEncodingJSON(t *testing.T) {
	readsLikeJSON(t, parseFastStreamEvent)
	readsLikeJSON(t, parseFastFetchTimelineResponse)
	readsLikeJSON(t, parseFastTerminalInfo)
	readsLikeJSON(t, parseFastFileUpdate)
	readsLikeJSON(t, parseFastCheckoutStatusEvent)
	readsLikeJSON(t, parseFastWorkspace)
	readsLikeJSON(t, parseFastSessionSnapshot)
	type sessionDeleted struct {
		SessionID string `json:"sessionId"`
	}
	readsLikeJSON(t, func(raw []byte, v *sessionDeleted) (ok bool) {
		id, ok := parseFastSessionDeleted(raw)
		if ok {
			v.SessionID = id
		}
		return ok
	})
}
