//go:build !js

package cmdutil

import (
	"bytes"
	"fmt"
	"testing"
	"unicode"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"go.yaml.in/yaml/v3"
)

func TestPass18ToYAMLParityEdgeCases(t *testing.T) {
	var refWalk func(*jsontext.Decoder) (any, error)
	refWalk = func(d *jsontext.Decoder) (any, error) {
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
				v, err := refWalk(d)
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
				v, err := refWalk(d)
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
	refToYAML := func(v any) ([]byte, error) {
		raw, err := jsonv2.Marshal(v, jsonv1.DefaultOptionsV1())
		if err != nil {
			return nil, err
		}
		generic, err := refWalk(jsontext.NewDecoder(bytes.NewReader(raw)))
		if err != nil {
			return nil, err
		}
		return yaml.Marshal(generic)
	}

	cases := []any{
		map[string]any{},
		[]any{},
		nil,
		"",
		true,
		false,
		int64(-1 << 63),
		uint64(1<<64 - 1),
		makeBenchmarkSessions(10),
		map[string]any{
			"item2":    "two",
			"item10":   "ten",
			"item02":   "zero-two",
			"item002":  "zero-zero-two",
			"item1":    "one",
			"itemA":    "alpha",
			"a":        "lower",
			"A":        "upper",
			"_a":       "under",
			"10":       "num10",
			"2":        "num2",
			"0":        "zero",
			"00":       "zz",
			"01":       "z1",
			"1":        "one",
			"日本語2":     "jp2",
			"日本語10":    "jp10",
			"日本語":      "jp",
			"empty":    "",
			"spaces":   "   ",
			"colon":    "a: b",
			"hash":     "# comment",
			"dash":     "- item",
			"strTrue":  "true",
			"strFalse": "false",
			"strNull":  "null",
			"tilde":    "~",
			"strInt":   "42",
			"strNeg0":  "-0",
			"strFloat": "1.5",
			"date":     "2026-12-30",
			"b60a":     "1:20",
			"b60b":     "1:20.5",
			"b60c":     "+1:20:30",
			"b60d":     "-0:59",
			"b60e":     "1_0:05.2_5",
			"b60f":     "1:6",
			"notB60a":  "1:60",
			"notB60b":  "1:65",
			"notB60c":  "1:005",
			"notB60d":  ":20",
			"notB60e":  "1:",
			"oldY":     "y",
			"oldYes":   "Yes",
			"oldNo":    "no",
			"oldOn":    "ON",
			"oldOff":   "off",
			"nlStr":    "line1\nline2",
			"nlNum":    "42\n",
			"nlBool":   "yes\n",
			"sci":      1e20,
			"tiny":     1e-9,
			"nested": map[string]any{
				"emptyM": map[string]any{},
				"emptyS": []any{},
				"arr":    []any{1, "2", true, nil, map[string]any{"k": "v"}},
			},
		},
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

func TestPass18VisibleFastGraphicExhaustive(t *testing.T) {
	ranges := [][2]rune{
		{0x4E00, 0x9FFF},
		{0x3041, 0x3096},
		{0x30A1, 0x30FA},
		{0xAC00, 0xD7A3},
		{0xFF01, 0xFF60},
	}
	for _, rg := range ranges {
		for r := rg[0]; r <= rg[1]; r++ {
			if !unicode.IsGraphic(r) {
				t.Fatalf("U+%04X expected graphic", r)
			}
			s := string(r)
			if got := Visible(s); got != s {
				t.Fatalf("Visible(U+%04X) = %q, want %q", r, got, s)
			}
		}
	}
}
