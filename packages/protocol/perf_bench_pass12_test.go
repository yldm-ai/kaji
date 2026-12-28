package protocol

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

func BenchmarkPass12MaskKeys_CleanText(b *testing.B) {
	text := strings.Repeat("The agent ran go test ./... across packages/daemon/server and verified all 42 test cases passed without warnings.\n", 8)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := MaskKeys(text); len(got) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass12MaskKeys_CleanJSONFrame(b *testing.B) {
	raw, err := json.Marshal(SessionStreamEvent{
		SessionID: "se-pass12-1",
		Type:      StreamTimeline,
		Delta:     "Refactored the connection pool to reuse pooled encoders and avoid per-frame allocations.",
		Row: &TimelineRow{
			Sequence: 42,
			Item: TimelineItem{
				Type:      TimelineAssistantMessage,
				ID:        "msg-42",
				Text:      strings.Repeat("Implementing fast path validation and streaming updates across daemon handlers. ", 6),
				Streaming: true,
			},
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	text := string(raw)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := MaskKeys(text); len(got) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass12MaskKeys_WithKeys(b *testing.B) {
	body := strings.Repeat("a1B2c3D4e5", 5)
	text := "export OPENAI_API_KEY=sk-proj-" + body[:20] + "-" + body[:15] + "\nexport GH_TOKEN=ghp_" + body[:36] + "\nnormal trailing text without secrets\n"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := MaskKeys(text); len(got) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass12MaskGrowingText_Clean(b *testing.B) {
	text := strings.Repeat("Streaming assistant response chunk with code paths like packages/daemon/server/event_hooks.go. ", 6) + "continuing"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := MaskGrowingText(text); len(got) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass12MaskGrowingText_TrailingPrefix(b *testing.B) {
	text := strings.Repeat("Configuring environment variables for deployment target. ", 6) + "OPENAI_KEY=sk-proj-abc123"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := MaskGrowingText(text); len(got) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass12ParseSessionRef(b *testing.B) {
	refs := []string{
		"se-0192abc123456789",
		"srv-west-01/se-0192abc123456789",
		"  srv.prod_02/se-999  ",
		"bad/ref/extra",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _ = ParseSessionRef(refs[i&3])
	}
}

func BenchmarkPass12ValidSecretName(b *testing.B) {
	names := []string{"OPENAI_API_KEY", "GITHUB_TOKEN_2", "bad-name", "1INVALID"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ValidSecretName(names[i&3])
	}
}

func BenchmarkPass12PromptValidateAndSelection(b *testing.B) {
	p := SavedPrompt{
		Name: "review-selected-diff",
		Body: "Review the following code on {{branch}}:\n\n{{selection}}\n\nFocus on correctness and concurrency.",
		Fields: []PromptField{
			{Name: "focus_area", Type: PromptFieldText},
			{Name: "strict_mode", Type: PromptFieldBool},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := p.Validate(); err != nil {
			b.Fatal(err)
		}
		if !p.UsesSelection() {
			b.Fatal("expected selection")
		}
	}
}

func BenchmarkPass12ValidateReviewCheckName(b *testing.B) {
	names := []string{"security-audit", "go_race.check-1", "-invalid", "a"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ValidateReviewCheckName(names[i&3])
	}
}

func refMaskKeysBaseline(text string) string {
	if strings.Contains(text, "PRIVATE KEY-----") {
		text = privateKeys.ReplaceAllString(text, "${1}"+RedactedMarker(MaskedPrivateKey)+"${2}")
	}
	return keyShapes.ReplaceAllStringFunc(text, func(m string) string {
		at := keyShapes.FindStringSubmatchIndex(m)
		before, key := m[:at[4]], m[at[4]:]
		if rest, ok := strings.CutPrefix(key, "sk-"); ok && !randomPart(rest) {
			return m
		}
		return before + RedactedMarker(MaskedKey)
	})
}

func refMaskGrowingTextBaseline(text string) string {
	if at := strings.LastIndex(text, "-----BEGIN "); at >= 0 && privateKeyBegins.MatchString(text[at:]) {
		text = text[:at]
	}
	word := strings.LastIndexFunc(text, func(r rune) bool { return !strings.ContainsRune(keyLetters, r) })
	if word >= 0 {
		_, size := utf8.DecodeRuneInString(text[word:])
		word += size
	}
	word = max(word, 0)
	if at := keyBegins.FindStringSubmatchIndex(text[word:]); at != nil {
		text = text[:word+at[2]]
	}
	return refMaskKeysBaseline(text)
}

func BenchmarkPass12MaskKeys_CleanText_Before(b *testing.B) {
	text := strings.Repeat("The agent ran go test ./... across packages/daemon/server and verified all 42 test cases passed without warnings.\n", 8)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := refMaskKeysBaseline(text); len(got) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass12MaskKeys_CleanJSONFrame_Before(b *testing.B) {
	raw, err := json.Marshal(SessionStreamEvent{
		SessionID: "se-pass12-1",
		Type:      StreamTimeline,
		Delta:     "Refactored the connection pool to reuse pooled encoders and avoid per-frame allocations.",
		Row: &TimelineRow{
			Sequence: 42,
			Item: TimelineItem{
				Type:      TimelineAssistantMessage,
				ID:        "msg-42",
				Text:      strings.Repeat("Implementing fast path validation and streaming updates across daemon handlers. ", 6),
				Streaming: true,
			},
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	text := string(raw)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := refMaskKeysBaseline(text); len(got) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass12MaskKeys_WithKeys_Before(b *testing.B) {
	body := strings.Repeat("a1B2c3D4e5", 5)
	text := "export OPENAI_API_KEY=sk-proj-" + body[:20] + "-" + body[:15] + "\nexport GH_TOKEN=ghp_" + body[:36] + "\nnormal trailing text without secrets\n"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := refMaskKeysBaseline(text); len(got) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass12MaskGrowingText_Clean_Before(b *testing.B) {
	text := strings.Repeat("Streaming assistant response chunk with code paths like packages/daemon/server/event_hooks.go. ", 6) + "continuing"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := refMaskGrowingTextBaseline(text); len(got) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass12MaskGrowingText_TrailingPrefix_Before(b *testing.B) {
	text := strings.Repeat("Configuring environment variables for deployment target. ", 6) + "OPENAI_KEY=sk-proj-abc123"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := refMaskGrowingTextBaseline(text); len(got) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass12ParseSessionRef_Before(b *testing.B) {
	re := regexp.MustCompile(`^([A-Za-z0-9_.-]+)(?:/([A-Za-z0-9_.-]+))?$`)
	refs := []string{
		"se-0192abc123456789",
		"srv-west-01/se-0192abc123456789",
		"  srv.prod_02/se-999  ",
		"bad/ref/extra",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = re.FindStringSubmatch(strings.TrimSpace(refs[i&3]))
	}
}

func BenchmarkPass12ValidSecretName_Before(b *testing.B) {
	re := regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	names := []string{"OPENAI_API_KEY", "GITHUB_TOKEN_2", "bad-name", "1INVALID"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = re.MatchString(names[i&3])
	}
}

func BenchmarkPass12PromptValidateAndSelection_Before(b *testing.B) {
	reName := regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)
	reField := regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,47}$`)
	reSel := regexp.MustCompile(`\{\{[^{}]*\b` + PromptVarSelection + `\b[^{}]*\}\}`)
	p := SavedPrompt{
		Name: "review-selected-diff",
		Body: "Review the following code on {{branch}}:\n\n{{selection}}\n\nFocus on correctness and concurrency.",
		Fields: []PromptField{
			{Name: "focus_area", Type: PromptFieldText},
			{Name: "strict_mode", Type: PromptFieldBool},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !reName.MatchString(p.Name) {
			b.Fatal("bad")
		}
		seen := map[string]bool{}
		for _, f := range p.Fields {
			if !reField.MatchString(f.Name) || seen[f.Name] {
				b.Fatal("bad")
			}
			seen[f.Name] = true
		}
		if !reSel.MatchString(p.Body) {
			b.Fatal("expected selection")
		}
	}
}

func BenchmarkPass12ValidateReviewCheckName_Before(b *testing.B) {
	re := regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	names := []string{"security-audit", "go_race.check-1", "-invalid", "a"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = re.MatchString(names[i&3])
	}
}

func TestPass12MaskKeysParity(t *testing.T) {
	refMaskKeys := func(text string) string {
		if strings.Contains(text, "PRIVATE KEY-----") {
			text = privateKeys.ReplaceAllString(text, "${1}"+RedactedMarker(MaskedPrivateKey)+"${2}")
		}
		return keyShapes.ReplaceAllStringFunc(text, func(m string) string {
			at := keyShapes.FindStringSubmatchIndex(m)
			before, key := m[:at[4]], m[at[4]:]
			if rest, ok := strings.CutPrefix(key, "sk-"); ok && !randomPart(rest) {
				return m
			}
			return before + RedactedMarker(MaskedKey)
		})
	}

	body := strings.Repeat("a1B2c3D4e5", 5)
	samples := []string{
		"",
		"ordinary text without any secrets or tokens",
		"sk-loading-indicator-with-a-long-name-2",
		"sk-" + body[:20],
		"sk-" + body[:19],
		"sk_live_" + body[:16],
		"rk_test_" + body[:16],
		"xoxb-" + body[:12],
		"xoxz-" + body[:20],
		"ghp_" + body[:30],
		"gho_" + body[:29],
		"github_pat_" + body[:30],
		"glpat-" + body[:20],
		"lin_api_" + body[:16],
		"AKIAABCDEFGH12345678",
		"ASIA1234567890ABCDEF",
		"AIza" + body[:35],
		"npm_" + body[:36],
		"hf_" + body[:30],
		"12345678:AA" + body[:33],
		"1234567890:AA" + body[:33],
		"eyJ" + body[:10] + ".eyJ" + body[:10] + "." + body[:16],
		"eyJ" + body[:10] + ".eyJ" + body[:10] + "." + body[:15],
		"prefix\\nsk-" + body[:24] + "\\u003cghp_" + body[:30] + "\\u003e",
		"-----BEGIN RSA PRIVATE KEY-----\n" + body + "\n-----END RSA PRIVATE KEY-----",
		"-----BEGIN PRIVATE KEY-----\\n" + body + "\\n-----END PRIVATE KEY----- and sk-" + body[:24],
		"prefix.sk-abc",
		"prefix:12345678:AA123",
		"prefix.ghp_abc",
		"日本語テスト sk-" + body[:20] + " 終わり",
	}

	for _, s := range samples {
		want := refMaskKeys(s)
		if got := MaskKeys(s); got != want {
			t.Errorf("MaskKeys(%q) = %q, want %q", s, got, want)
		}
		raw := []byte(s)
		gotBytes := MaskKeysBytes(raw)
		if string(gotBytes) != want {
			t.Errorf("MaskKeysBytes(%q) = %q, want %q", s, gotBytes, want)
		}
		if want == s && len(raw) > 0 && &gotBytes[0] != &raw[0] {
			// Clean inputs without anchors should return the original slice unchanged.
			if !bytes.Equal(gotBytes, raw) {
				t.Errorf("MaskKeysBytes(%q) mutated slice", s)
			}
		}
		for cut := 0; cut <= len(s); cut += max(1, len(s)/17) {
			sub := s[:cut]
			wantGrow := sub
			if at := strings.LastIndex(wantGrow, "-----BEGIN "); at >= 0 && privateKeyBegins.MatchString(wantGrow[at:]) {
				wantGrow = wantGrow[:at]
			}
			w := strings.LastIndexFunc(wantGrow, func(r rune) bool { return !strings.ContainsRune(keyLetters, r) })
			if w >= 0 {
				_, size := utf8.DecodeRuneInString(wantGrow[w:])
				w += size
			}
			w = max(w, 0)
			if at := keyBegins.FindStringSubmatchIndex(wantGrow[w:]); at != nil {
				wantGrow = wantGrow[:w+at[2]]
			}
			wantGrow = refMaskKeys(wantGrow)
			if gotGrow := MaskGrowingText(sub); gotGrow != wantGrow {
				t.Errorf("MaskGrowingText(%q) = %q, want %q", sub, gotGrow, wantGrow)
			}
		}
	}
}

func TestPass12ValidatorsParity(t *testing.T) {
	refSessionRef := regexp.MustCompile(`^([A-Za-z0-9_.-]+)(?:/([A-Za-z0-9_.-]+))?$`)
	for _, s := range []string{"", "se-1", "srv-1/se-1", " srv.1/se_2 ", "a/b/c", "/se-1", "srv/", "bad space", "se@1", "日本語"} {
		srv, sid, ok := ParseSessionRef(s)
		m := refSessionRef.FindStringSubmatch(strings.TrimSpace(s))
		wantOK := m != nil
		var wantSrv, wantSID string
		if wantOK {
			if m[2] == "" {
				wantSID = m[1]
			} else {
				wantSrv, wantSID = m[1], m[2]
			}
		}
		if ok != wantOK || srv != wantSrv || sid != wantSID {
			t.Errorf("ParseSessionRef(%q) = (%q,%q,%v), want (%q,%q,%v)", s, srv, sid, ok, wantSrv, wantSID, wantOK)
		}
		mPart := refSessionRef.FindStringSubmatch(s)
		wantPart := mPart != nil && mPart[2] == ""
		if got := ValidSessionRefPart(s); got != wantPart {
			t.Errorf("ValidSessionRefPart(%q) = %v, want %v", s, got, wantPart)
		}
	}

	refSecret := regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	for _, s := range []string{"", "A", "_", "OPENAI_API_KEY", "1ABC", "abc", "A-B", "A_1"} {
		if got, want := ValidSecretName(s), refSecret.MatchString(s); got != want {
			t.Errorf("ValidSecretName(%q) = %v, want %v", s, got, want)
		}
	}

	refPromptName := regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)
	for _, s := range []string{"", "a", "review-1", "-bad", "Bad", strings.Repeat("a", 48), strings.Repeat("a", 49)} {
		if got, want := (ValidatePromptName(s) == nil), refPromptName.MatchString(s); got != want {
			t.Errorf("ValidatePromptName(%q) ok=%v, want %v", s, got, want)
		}
	}

	refSelection := regexp.MustCompile(`\{\{[^{}]*\b` + PromptVarSelection + `\b[^{}]*\}\}`)
	for _, body := range []string{
		"",
		"plain selection without braces",
		"{{selection}}",
		"{{{selection}}}",
		"{{#if selection}}yes{{/if}}",
		"{{my_selection}}",
		"{{selection_extra}}",
		"{{branch}} and {{ selection }}",
		"{{unclosed selection",
		"{{outer {{selection}} inner}}",
	} {
		p := SavedPrompt{Body: body}
		if got, want := p.UsesSelection(), refSelection.MatchString(body); got != want {
			t.Errorf("UsesSelection(%q) = %v, want %v", body, got, want)
		}
	}

	refCheck := regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	for _, s := range []string{"", "a", "go_race.check-1", "_bad", ".bad", "-bad", strings.Repeat("x", 64), strings.Repeat("x", 65)} {
		if got, want := (ValidateReviewCheckName(s) == nil), refCheck.MatchString(s); got != want {
			t.Errorf("ValidateReviewCheckName(%q) ok=%v, want %v", s, got, want)
		}
	}
}
