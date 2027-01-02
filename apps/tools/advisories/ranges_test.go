package main

import "testing"

// affects compares like OSV-Scanner does with the ranges of a record.
func affects(spans []span, version string) bool {
	for _, s := range spans {
		if s.low != "0" && compare(version, s.low) < 0 {
			continue
		}
		if c := compare(version, s.high); s.high == "" || c < 0 || c == 0 && s.last {
			return true
		}
	}
	return false
}

func TestParseRange(t *testing.T) {
	for _, test := range []struct {
		text, patched string
		in, out       []string
	}{
		{"<= 2.11.1", "2.11.2", []string{"0.1.0", "2.11.1"}, []string{"2.11.2"}},
		{"< 2.3.0", "2.3.0", []string{"2.2.9", "2.3.0-rc.1"}, []string{"2.3.0"}},
		{"<=v2.0.0-beta.28", "", []string{"1.55.0", "2.0.0-beta.28"}, []string{"2.0.0-beta.29", "2.0.0"}},
		{"< 0.0.0-20261229025949-248a43a2084f", "", []string{"0.0.0-20261001000000-000000000000"}, []string{"0.0.0-20261229025949-248a43a2084f"}},
		{"= 2.11.1", "", []string{"2.11.1"}, []string{"2.11.0", "2.11.2"}},
		{"2.11.1", "", []string{"2.11.1"}, []string{"2.11.0", "2.11.2"}},
		{"v1.4.14, v1.4.15", "v1.4.16", []string{"1.4.14", "1.4.15"}, []string{"1.4.13", "1.4.16"}},
		{"19.1.5 19.2.0", "", []string{"19.1.5", "19.2.0"}, []string{"19.1.6"}},
		{">= 4.0.0, < 4.4.0", "4.4.0", []string{"4.0.0", "4.3.9"}, []string{"3.9.9", "4.4.0"}},
		{">= 6.0.0 < 6.2.9, >= 7.0.0 < 7.5.16", "", []string{"6.2.8", "7.5.15"}, []string{"5.9.9", "6.2.9", "7.5.16"}},
		{"< 5.2.8, >= 6.0.0 < 6.2.7", "", []string{"5.2.7", "6.1.0"}, []string{"5.2.8", "6.2.7"}},
		{">= 7.0.0, < 7.29.0; >= 8.0.0, < 8.9.0", "", []string{"7.28.0", "8.8.0"}, []string{"7.29.0", "8.9.0"}},
		{"<5.7.3 || >=6.0.0 <6.3.2", "", []string{"5.7.2", "6.3.1"}, []string{"5.7.3", "6.3.2"}},
		{"7.0.0 < 7.29.0", "", []string{"7.0.0", "7.28.9"}, []string{"6.9.9", "7.29.0"}},
		{"< 6.24.0; 7.0.0 < 7.24.0  ", "", []string{"6.23.0", "7.1.0"}, []string{"6.24.0", "7.24.0"}},
		{"8.0.0-alpha.0 - 8.1.2", "8.1.3", []string{"8.0.0-alpha.0", "8.0.0", "8.1.2"}, []string{"7.9.0", "8.1.3"}},
		{"<7.26.10, 8.0.0-alpha.0 - 8.0.0-alpha.16", "", []string{"7.26.9", "8.0.0-alpha.16"}, []string{"7.26.10", "8.0.0-alpha.17"}},
		{"=< 5.8.1", "", []string{"5.8.1"}, []string{"5.8.2"}},
		{"≤ 3.4.1 ", "", []string{"3.4.1"}, []string{"3.4.2"}},
		{"≥ 1.2.0, < 1.3.0", "", []string{"1.2.0"}, []string{"1.1.0", "1.3.0"}},
		{"> 7.0.0 < 7.18.2", "", []string{"7.0.1"}, []string{"6.9.9", "7.18.2"}},
		{"*", "", []string{"0.0.1", "99.0.0"}, nil},
		{"All versions", "", []string{"0.0.1", "99.0.0"}, nil},
		// The lowest patched version above the lower bound ends an open range.
		{">= 2.0.0", "1.9.4, 2.5.0, v2.4.1", []string{"2.0.0", "2.4.0"}, []string{"1.9.9", "2.4.1"}},
		{">= 2.0.0", "1.9.4", []string{"2.0.0", "99.0.0"}, []string{"1.9.9"}},
		{">= 2.0.0", "None", []string{"99.0.0"}, nil},
		// A version without all its parts stands for everything below it.
		{"<= 1.6", "", []string{"1.6.0", "1.6.9"}, []string{"1.7.0"}},
		{"2", "", []string{"2.0.0", "2.9.9"}, []string{"1.9.9", "3.0.0"}},
		{"< 2.0", "", []string{"1.9.9"}, []string{"2.0.0"}},
	} {
		spans, ok := parseRange(test.text, test.patched)
		if !ok {
			t.Errorf("%q cannot be read", test.text)
		}
		for _, v := range test.in {
			if !affects(spans, v) {
				t.Errorf("%q with the patched versions %q does not affect %s: %+v", test.text, test.patched, v, spans)
			}
		}
		for _, v := range test.out {
			if affects(spans, v) {
				t.Errorf("%q with the patched versions %q affects %s: %+v", test.text, test.patched, v, spans)
			}
		}
	}
}

func TestParseRangeRefusesWhatItCannotRead(t *testing.T) {
	for _, text := range []string{
		"", " ", ";", "N/A", "latest", "^1.2.0", "~1.2.0", "28.2.x, 28.3.0", "1.2.3.4", "1.2.3rc1", "!= 1.2.0", "before 1.2.0",
		">=3.9.0, <=3.9.9; 3.9.9 tested",
		"<= 20.10.26, <= 23.0.7",
		">=2.0.15, 3.0.0 - 3.114.16",
		">= 2.0.0, 2.1.0",
		">= 2.0.0, < 1.0.0",
		">= 2.0.0, < 2.0.0",
		"1.0.0-2.0.0",
		"01.2.3",
	} {
		if spans, ok := parseRange(text, "1.0.0"); ok {
			t.Errorf("%q is read as %+v", text, spans)
		}
	}
}
