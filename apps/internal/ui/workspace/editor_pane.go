package workspace

import (
	"hash/maphash"
	"regexp"
	"unicode/utf8"

	"github.com/elastic/go-freelru"
)

var findPatternCache = func() *freelru.SyncedLRU[string, *regexp.Regexp] {
	seed := maphash.MakeSeed()
	lru, err := freelru.NewSynced[string, *regexp.Regexp](128, func(k string) uint32 {
		return uint32(maphash.String(seed, k))
	})
	if err != nil {
		panic(err)
	}
	return lru
}()

// FindPattern matches the find bar's query as the bar counts it, literally and ignoring case.
func FindPattern(q string) *regexp.Regexp {
	if re, ok := findPatternCache.Get(q); ok {
		return re
	}
	re := regexp.MustCompile("(?i)" + regexp.QuoteMeta(q))
	findPatternCache.Add(q, re)
	return re
}

func IsASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func AsciiLowerByte(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}
