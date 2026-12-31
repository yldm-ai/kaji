//go:build !js

package cmdutil

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

func BenchmarkPlainTextCleanCJK(b *testing.B) {
	s := strings.Repeat("修复登录模块的问题并补充完整的集成测试用例，验证并发场景下的缓存一致性。\n", 8)
	b.SetBytes(int64(len(s)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := PlainText(s); len(out) != len(s) {
			b.Fatalf("unexpected len: %d", len(out))
		}
	}
}

func BenchmarkPlainTextANSI(b *testing.B) {
	s := strings.Repeat("\x1b[32mPASS\x1b[0m pkg/session/handler_test.go \x1b[2m(0.14s)\x1b[0m\n", 12)
	b.SetBytes(int64(len(s)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := PlainText(s); len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkColorsOnlyANSI(b *testing.B) {
	s := strings.Repeat("\x1b[1;32mOK\x1b[0m build step \x1b]0;title\x07done\x1b[2K\n", 10)
	b.SetBytes(int64(len(s)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := colorsOnly(s); len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkWriteTableCJKPadded(b *testing.B) {
	headers := []string{"ID", "TITLE", "STATUS"}
	rows := make([][]string, 200)
	for i := range rows {
		rows[i] = []string{
			fmt.Sprintf("se-%06d", i),
			fmt.Sprintf("修复登录模块 #%d", i),
			"running",
		}
	}
	var buf bytes.Buffer
	buf.Grow(16 * 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		writeTable(&buf, headers, rows)
	}
}

func TestPass16ToYAMLParity(t *testing.T) {
	refDecode := func(dec *jsontext.Decoder) (any, error) {
		var walk func(*jsontext.Decoder) (any, error)
		walk = func(d *jsontext.Decoder) (any, error) {
			tok, err := d.ReadToken()
			if err != nil {
				return nil, err
			}
			switch tok.Kind() {
			case '{':
				m := make(map[string]any)
				for d.PeekKind() != '}' {
					kt, err := d.ReadToken()
					if err != nil {
						return nil, err
					}
					key := kt.String()
					v, err := walk(d)
					if err != nil {
						return nil, err
					}
					m[key] = v
				}
				_, err := d.ReadToken()
				return m, err
			case '[':
				s := make([]any, 0)
				for d.PeekKind() != ']' {
					v, err := walk(d)
					if err != nil {
						return nil, err
					}
					s = append(s, v)
				}
				_, err := d.ReadToken()
				return s, err
			case '"':
				return tok.String(), nil
			case 't', 'f':
				return tok.Bool(), nil
			case 'n':
				return nil, nil
			case '0':
				if n, err := tok.Int(); err == nil {
					return n, nil
				}
				if n, err := tok.Uint(); err == nil {
					return n, nil
				}
				if f, err := tok.Float(); err == nil {
					return f, nil
				}
				return tok.String(), nil
			default:
				return nil, fmt.Errorf("unexpected %q", tok.Kind())
			}
		}
		return walk(dec)
	}
	refToYAML := func(v any) ([]byte, error) {
		raw, err := jsonv2.Marshal(v, jsonv1.DefaultOptionsV1())
		if err != nil {
			return nil, err
		}
		generic, err := refDecode(jsontext.NewDecoder(bytes.NewReader(raw)))
		if err != nil {
			return nil, err
		}
		return yaml.Marshal(generic)
	}

	cases := []any{
		makeBenchmarkSessions(5),
		map[string]any{
			"emptyMap":  map[string]any{},
			"emptyList": []any{},
			"nilVal":    nil,
			"boolT":     true,
			"boolF":     false,
			"oldBool1":  "yes",
			"oldBool2":  "NO",
			"oldBool3":  "on",
			"oldBool4":  "off",
			"base60":    "1:20.5",
			"notBase60": "12:34:56",
			"numStr":    "42",
			"multiline": "line1\nline2\n",
			"bigInt":    int64(9007199254740993),
			"negInt":    int64(-42),
			"maxUint":   uint64(1<<64 - 1),
			"floatVal":  0.25,
			"item10":    "ten",
			"item2":     "two",
			"_under":    "u",
		},
		[]any{},
		nil,
		"plain string",
	}
	for i, tc := range cases {
		got, err := ToYAML(tc)
		if err != nil {
			t.Fatalf("case %d ToYAML: %v", i, err)
		}
		want, err := refToYAML(tc)
		if err != nil {
			t.Fatalf("case %d refToYAML: %v", i, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("case %d YAML mismatch:\ngot:\n%s\nwant:\n%s", i, got, want)
		}
	}
}

func TestPass16AppendOneLineAndIsWindowsPath(t *testing.T) {
	for _, tc := range []struct {
		s   string
		max int
	}{
		{"", 10},
		{"hello world", 20},
		{"  hello\t\nworld   foo  ", 10},
		{"  日本語\tテスト  文字列  ", 6},
		{"non-empty", 0},
	} {
		want := OneLine(tc.s, tc.max)
		got := string(AppendOneLine([]byte("P:"), tc.s, tc.max))
		if got != "P:"+want {
			t.Errorf("AppendOneLine(%q, %d) = %q, want %q", tc.s, tc.max, got, "P:"+want)
		}
	}
	for _, tc := range []struct {
		p    string
		want bool
	}{
		{`C:\Users\dev`, true},
		{`d:/repo/kaji`, true},
		{`\\server\share`, true},
		{`/usr/local/bin`, false},
		{`relative/path`, false},
		{`1:\bad`, false},
		{`C:relative`, false},
		{``, false},
	} {
		if got := protocol.IsWindowsPath(tc.p); got != tc.want {
			t.Errorf("IsWindowsPath(%q) = %v, want %v", tc.p, got, tc.want)
		}
	}
}
