//go:build !js && !ios && !android

package rollout

import (
	"testing"
)

func TestFormatAndParseResultParity(t *testing.T) {
	cases := []Result{
		{Outcome: Rolled, From: "0.2.0.1", Version: "0.2.0.2", Detail: "healthy"},
		{Outcome: Failed, Detail: `quote "here" <tag> & slash \ line`},
		{Outcome: Waiting, Detail: "中文 detail — café"},
	}
	for _, want := range cases {
		line := FormatResult(want)
		got, err := ParseResult("banner line\n" + line + "\ntrailing\n")
		if err != nil {
			t.Fatalf("ParseResult(%q) err = %v", line, err)
		}
		if got != want {
			t.Fatalf("ParseResult(%q) = %+v, want %+v", line, got, want)
		}
	}
	// Escaped unicode and unknown fields.
	got, err := ParseResult(resultPrefix + `{"outcome":"rolled","version":"v\u0031","extra":123}`)
	if err != nil || got.Outcome != Rolled || got.Version != "v1" {
		t.Fatalf("escaped/extra parse = %+v, %v", got, err)
	}
	// Invalid JSON must error.
	if _, err := ParseResult(resultPrefix + `{bad`); err == nil {
		t.Fatal("expected error for malformed JSON")
	}
}
