package protocol

import (
	"bytes"
	"regexp"
	"strings"
	"sync"

	"github.com/cloudflare/ahocorasick"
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

// keyAnchorPatterns lists the minimal literal substrings required by every branch of
// keyShapes, privateKeys, keyBegins, and privateKeyBegins. If none appear in a text,
// no access key, PEM private key, or partial trailing key prefix can match.
var keyAnchorPatterns = []string{
	"sk-",
	"k_live_",
	"k_test_",
	"xox",
	"gho_",
	"ghp_",
	"ghs_",
	"ghu_",
	"ghr_",
	"github_pat_",
	"glpat-",
	"lin_api_",
	"AKIA",
	"ASIA",
	"AIza",
	"npm_",
	"hf_",
	":AA",
	"eyJ",
	"-----BEGIN ",
}

var (
	maskedKeyMarker      = RedactedMarker(MaskedKey)
	maskedPrivateKeyRepl = "${1}" + RedactedMarker(MaskedPrivateKey) + "${2}"
	privateKeyBytes      = []byte("PRIVATE KEY-----")
	isKeyLetterByte      = buildKeyLetterTable()
	keyAnchorMaxLen      = maxPatternLen(keyAnchorPatterns)
	keyAnchorMatcher     = sync.OnceValue(func() *ahocorasick.Matcher {
		return ahocorasick.NewStringMatcher(keyAnchorPatterns)
	})
)

func maxPatternLen(patterns []string) int {
	m := 0
	for _, p := range patterns {
		if len(p) > m {
			m = len(p)
		}
	}
	return m
}

// ahocorasickContainsString reports whether m matches any pattern in s with zero heap allocations
// and without unsafe, copying into tiered stack buffers (with chunk overlap for long strings).
func ahocorasickContainsString(m *ahocorasick.Matcher, s string, maxPatLen int) bool {
	if len(s) == 0 {
		return false
	}
	if len(s) <= 256 {
		var buf [256]byte
		n := copy(buf[:], s)
		return m.Contains(buf[:n])
	}
	if len(s) <= 2048 {
		var buf [2048]byte
		n := copy(buf[:], s)
		return m.Contains(buf[:n])
	}
	const chunkSize = 4096
	var buf [chunkSize]byte
	step := chunkSize - max(maxPatLen-1, 0)
	for off := 0; off < len(s); off += step {
		end := min(off+chunkSize, len(s))
		n := copy(buf[:], s[off:end])
		if m.Contains(buf[:n]) {
			return true
		}
		if end == len(s) {
			break
		}
	}
	return false
}

// ahocorasickContainsStringFoldASCII reports whether m (built from lowercase ASCII patterns)
// matches any pattern in s case-insensitively on ASCII bytes, with zero heap allocations.
func ahocorasickContainsStringFoldASCII(m *ahocorasick.Matcher, s string, maxPatLen int) bool {
	if len(s) == 0 {
		return false
	}
	lowerCopy := func(dst []byte, src string) int {
		for i := 0; i < len(src); i++ {
			c := src[i]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			dst[i] = c
		}
		return len(src)
	}
	if len(s) <= 256 {
		var buf [256]byte
		n := lowerCopy(buf[:], s)
		return m.Contains(buf[:n])
	}
	const chunkSize = 4096
	var buf [chunkSize]byte
	step := chunkSize - max(maxPatLen-1, 0)
	for off := 0; off < len(s); off += step {
		end := min(off+chunkSize, len(s))
		n := lowerCopy(buf[:], s[off:end])
		if m.Contains(buf[:n]) {
			return true
		}
		if end == len(s) {
			break
		}
	}
	return false
}

func containsKeyAnchor(s string) bool {
	return ahocorasickContainsString(keyAnchorMatcher(), s, keyAnchorMaxLen)
}

func buildKeyLetterTable() [256]bool {
	var t [256]bool
	for i := 0; i < len(keyLetters); i++ {
		t[keyLetters[i]] = true
	}
	return t
}

// MaskKeys replaces access keys and private keys that show by their shape with RedactedMarker, in text that leaves Kaji. It takes plain text and JSON, which stays valid. A key without a known shape, such as a password, passes: saved secrets are what the daemon knows by value.
func MaskKeys(text string) string {
	if !containsKeyAnchor(text) {
		return text
	}
	if strings.Contains(text, "PRIVATE KEY-----") {
		text = privateKeys.ReplaceAllString(text, maskedPrivateKeyRepl)
	}
	return maskKeyShapes(text)
}

// MaskKeysBytes is MaskKeys on a byte slice, returning data unchanged with zero allocations when no access key or private key is present.
func MaskKeysBytes(data []byte) []byte {
	if len(data) == 0 || !keyAnchorMatcher().Contains(data) {
		return data
	}
	hasPEM := bytes.Contains(data, privateKeyBytes)
	if !hasPEM && !keyShapes.Match(data) {
		return data
	}
	s := string(data)
	masked := s
	if hasPEM {
		masked = privateKeys.ReplaceAllString(masked, maskedPrivateKeyRepl)
	}
	masked = maskKeyShapes(masked)
	if masked == s {
		return data
	}
	return []byte(masked)
}

func maskKeyShapes(text string) string {
	matches := keyShapes.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return text
	}
	var b strings.Builder
	last := 0
	changed := false
	for _, at := range matches {
		key := text[at[4]:at[5]]
		if rest, ok := strings.CutPrefix(key, "sk-"); ok && !randomPart(rest) {
			continue
		}
		if !changed {
			b.Grow(len(text))
			changed = true
		}
		b.WriteString(text[last:at[4]])
		b.WriteString(maskedKeyMarker)
		last = at[5]
	}
	if !changed {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

// randomPart reports whether s has a run of letters and digits as keys do. A name that starts like a key, such as a style class, is made of short words.
func randomPart(s string) bool {
	run, digit := 0, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '-' || c == '_' {
			run, digit = 0, false
			continue
		}
		run++
		digit = digit || (c >= '0' && c <= '9')
		if run >= 12 && digit {
			return true
		}
	}
	return false
}

// keyBegins and privateKeyBegins find a key that the end of a text cuts, before MaskKeys knows it by its shape.
var (
	keyBegins        = regexp.MustCompile(`(?:^|[.:])((?:sk-|[sr]k_(?:live|test)_|xox[abeoprs]-|gh[opsur]_|github_pat_|glpat-|lin_api_|AKIA|ASIA|AIza|npm_|hf_|[0-9]{8,10}:AA|eyJ)[A-Za-z0-9_.-]*)$`)
	privateKeyBegins = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*(?:-{0,4}|PRIVATE KEY-----[A-Za-z0-9+/=\s]*(?:-{0,5}|-----(?:E|EN|END|END [A-Z0-9 ]*-{0,4})))$`)
)

// MaskGrowingText is MaskKeys for a text that is still being written. A word at its end that may become a key, and a private key without its last line, are left out until the rest is there.
func MaskGrowingText(text string) string {
	if !containsKeyAnchor(text) {
		return text
	}
	if at := strings.LastIndex(text, "-----BEGIN "); at >= 0 && privateKeyBegins.MatchString(text[at:]) {
		text = text[:at]
	}
	word := len(text)
	for word > 0 && isKeyLetterByte[text[word-1]] {
		word--
	}
	if tail := text[word:]; len(tail) >= 3 && containsKeyAnchor(tail) {
		if at := keyBegins.FindStringSubmatchIndex(tail); at != nil {
			text = text[:word+at[2]]
		}
	}
	return MaskKeys(text)
}

const keyLetters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-.:"
