package protocol

import (
	"regexp"
	"strings"
)

// keyShapes are access keys that say by their shape what they are. The second group is the key, the first what stands before it: nothing that belongs to a longer word, or an escape of JSON.
var keyShapes = regexp.MustCompile(`(^|[^A-Za-z0-9_-]|\\[nrt]|\\u[0-9a-f]{4})(` + strings.Join([]string{
	`sk-[A-Za-z0-9_-]{20,}`,                                            // OpenAI, Anthropic, OpenRouter and others that follow them
	`[sr]k_(?:live|test)_[A-Za-z0-9]{16,}`,                             // Stripe
	`xox[abeoprs]-[A-Za-z0-9-]{12,}`,                                   // Slack
	`gh[opsur]_[A-Za-z0-9]{30,}`,                                       // GitHub
	`github_pat_[A-Za-z0-9_]{30,}`,                                     // GitHub
	`glpat-[A-Za-z0-9_-]{20,}`,                                         // GitLab
	`lin_api_[A-Za-z0-9]{16,}`,                                         // Linear
	`(?:AKIA|ASIA)[0-9A-Z]{16}`,                                        // AWS
	`AIza[A-Za-z0-9_-]{35}`,                                            // Google
	`npm_[A-Za-z0-9]{36}`,                                              // npm
	`hf_[A-Za-z0-9]{30,}`,                                              // Hugging Face
	`[0-9]{8,10}:AA[A-Za-z0-9_-]{33}`,                                  // Telegram bots
	`eyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{16,}`, // JSON web tokens
}, "|") + `)`)

// privateKeys are PEM private keys, with real line ends or those of JSON.
var privateKeys = regexp.MustCompile(`(-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----)(?:[A-Za-z0-9+/=\s]|\\[nr])+(-----END [A-Z0-9 ]*PRIVATE KEY-----)`)

// The names MaskKeys gives what it takes out (RedactedMarker).
const (
	MaskedKey        = "ACCESS_KEY"
	MaskedPrivateKey = "PRIVATE_KEY"
)

// MaskKeys replaces access keys and private keys that show by their shape with RedactedMarker, in text that leaves Kaji. It takes plain text and JSON, which stays valid. A key without a known shape, such as a password, passes: saved secrets are what the daemon knows by value.
func MaskKeys(text string) string {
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

// randomPart reports whether s has a run of letters and digits as keys do. A name that starts like a key, such as a style class, is made of short words.
func randomPart(s string) bool {
	run, digit := 0, false
	for _, c := range []byte(s) {
		if c == '-' || c == '_' {
			run, digit = 0, false
			continue
		}
		run++
		digit = digit || c >= '0' && c <= '9'
		if run >= 12 && digit {
			return true
		}
	}
	return false
}
