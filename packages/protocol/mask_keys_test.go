package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMaskKeys(t *testing.T) {
	body := strings.Repeat("a1B2c3D4e5", 5)
	keys := []string{
		"sk-" + body, "sk-ant-api03-" + body, "sk-proj-" + body[:20] + "-" + body[:15], "sk_live_" + body, "xoxb-1234567890-" + body[:12], "ghp_" + body[:36], "github_pat_" + body, "glpat-" + body[:20],
		"lin_api_" + body, "AKIA" + "ABCDEFGH12345678", "AIza" + body[:35], "npm_" + body[:36], "hf_" + body[:34], "1234567890:AA" + body[:33], "eyJ" + body[:20] + ".eyJ" + body[:20] + "." + body[:30],
	}
	marker := RedactedMarker(MaskedKey)
	for _, key := range keys {
		for _, around := range [][2]string{{"", ""}, {"export TOKEN=", "\nnext"}, {"(\"", "\")"}, {"two\n", " words"}} {
			if got, want := MaskKeys(around[0]+key+around[1]), around[0]+marker+around[1]; got != want {
				t.Errorf("MaskKeys(%q) = %q, want %q", around[0]+key+around[1], got, want)
			}
		}
		// In JSON a line end before a key is a backslash and a letter, and "<" a code.
		data, _ := json.Marshal(map[string]string{"text": "first\n" + key + "\n<" + key + ">"})
		var back map[string]string
		if err := json.Unmarshal([]byte(MaskKeys(string(data))), &back); err != nil || back["text"] != "first\n"+marker+"\n<"+marker+">" {
			t.Errorf("in JSON: %q, %v", back["text"], err)
		}
	}
	if got := MaskKeys(keys[0] + " " + keys[5]); got != marker+" "+marker {
		t.Errorf("two in a row: %q", got)
	}
	pem := "-----BEGIN RSA PRIVATE KEY-----\n" + body + "\n" + body + "==\n-----END RSA PRIVATE KEY-----"
	want := "Here:\n-----BEGIN RSA PRIVATE KEY-----" + RedactedMarker(MaskedPrivateKey) + "-----END RSA PRIVATE KEY-----\nDone"
	if got := MaskKeys("Here:\n" + pem + "\nDone"); got != want {
		t.Errorf("a private key: %q", got)
	}
	data, _ := json.Marshal(pem)
	if got := MaskKeys(string(data)); strings.Contains(got, body) || !json.Valid([]byte(got)) {
		t.Errorf("a private key in JSON: %s", got)
	}
	for _, text := range []string{
		"", "The class sk-loading-indicator-with-a-long-name-2 spins", "Set your password: something", "task-" + body, "commit 3f786850e387550fdab836ed7e6dc881de23001b", "-----BEGIN PUBLIC KEY-----\n" + body + "\n-----END PUBLIC KEY-----", "ghp_ is how they start",
	} {
		if got := MaskKeys(text); got != text {
			t.Errorf("MaskKeys(%q) = %q", text, got)
		}
	}
}

// TestMaskGrowingText writes texts a letter at a time, as an agent does.
func TestMaskGrowingText(t *testing.T) {
	body := strings.Repeat("a1B2c3D4e5", 5)
	pem := "-----BEGIN PRIVATE KEY-----\n" + body + "\n" + body + "==\n-----END PRIVATE KEY-----"
	for _, key := range []string{"sk-ant-api03-" + body, "ghp_" + body[:36], "AKIAABCDEFGH12345678", "1234567890:AA" + body[:33], "eyJ" + body[:20] + ".eyJ" + body[:20] + "." + body[:30], pem} {
		text := "Use KEY=" + key + " and go on。"
		for n := range len(text) + 1 {
			got := MaskGrowingText(text[:n])
			// Six letters of a key say nothing, and are the most that is seen of one.
			for _, part := range []string{body[:7], "ABCDEFG", "1234567890:AA"} {
				if strings.Contains(got, part) {
					t.Fatalf("%q shows %q of the key", got, part)
				}
			}
		}
		if got, want := MaskGrowingText(text), MaskKeys(text); got != want || got == text {
			t.Errorf("a whole text: %q, want %q", got, want)
		}
	}
	for _, text := range []string{"", "The class is", "Wait for the end.", "-----BEGIN CERTIFICATE-----\n" + body, "A heading\n-----", "天気", "The word sk- begins"} {
		if got := MaskGrowingText(text); got != text {
			t.Errorf("MaskGrowingText(%q) = %q", text, got)
		}
	}
}

func TestMaskKeysChunkBoundaries(t *testing.T) {
	body := strings.Repeat("a1B2c3D4e5", 5)
	marker := RedactedMarker(MaskedKey)
	pem := "-----BEGIN RSA PRIVATE KEY-----\n" + body + "\n-----END RSA PRIVATE KEY-----"
	pemWant := "-----BEGIN RSA PRIVATE KEY-----" + RedactedMarker(MaskedPrivateKey) + "-----END RSA PRIVATE KEY-----"

	// Place anchors straddling 256B, 2048B, and 4096B stack/chunk boundaries.
	keys := []struct {
		raw  string
		want string
	}{
		{"sk-" + body[:24], marker},
		{"rk_test_" + body[:20], marker},
		{"github_pat_" + body[:32], marker},
		{"1234567890:AA" + body[:33], marker},
		{pem, pemWant},
	}
	for _, boundary := range []int{256, 2048, 4096} {
		for offset := -12; offset <= 4; offset += 2 {
			padLen := boundary + offset
			if padLen < 1 {
				continue
			}
			pad := strings.Repeat("x", padLen-1) + " "
			for _, tc := range keys {
				in := pad + tc.raw + " tail"
				want := pad + tc.want + " tail"
				if got := MaskKeys(in); got != want {
					t.Fatalf("MaskKeys boundary=%d offset=%d: did not mask %q", boundary, offset, tc.raw[:min(len(tc.raw), 16)])
				}
				if got := string(MaskKeysBytes([]byte(in))); got != want {
					t.Fatalf("MaskKeysBytes boundary=%d offset=%d: did not mask %q", boundary, offset, tc.raw[:min(len(tc.raw), 16)])
				}
			}
			// Growing trailing partial prefix straddling chunk boundary.
			growIn := pad + "github_pat_abc"
			if got := MaskGrowingText(growIn); got != pad {
				t.Fatalf("MaskGrowingText boundary=%d offset=%d: got suffix %q, want trimmed", boundary, offset, got[max(0, len(got)-20):])
			}
		}
	}
}
