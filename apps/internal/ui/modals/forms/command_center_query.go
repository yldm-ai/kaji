package forms

import (
	"strings"
	"unicode/utf8"
)

// IsASCII reports whether s contains only 7-bit ASCII bytes, scanning 8 bytes at a time.
func IsASCII(s string) bool {
	i := 0
	for ; i+8 <= len(s); i += 8 {
		w := uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
			uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
		if w&0x8080808080808080 != 0 {
			return false
		}
	}
	for ; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// ToLowerFast lowercases s without allocating when s is already lowercase ASCII.
func ToLowerFast(s string) string {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= utf8.RuneSelf {
			return strings.ToLower(s)
		}
	}
	return s
}

// FindFoldAnchor picks the best non-letter byte index in a pre-lowercased ASCII needle for SIMD IndexByte anchoring, preferring non-space punctuation/digits over space. Returns -1 if all bytes are ASCII letters.
func FindFoldAnchor(lowerNeedle string) int {
	spaceIdx := -1
	for i := 0; i < len(lowerNeedle); i++ {
		b := lowerNeedle[i]
		if b < 'a' || b > 'z' {
			if b != ' ' {
				return i
			}
			if spaceIdx < 0 {
				spaceIdx = i
			}
		}
	}
	return spaceIdx
}

// ContainsFoldASCIIAnchored reports whether strings.Contains(strings.ToLower(s), lowerNeedle) for a pre-verified ASCII lowerNeedle with precomputed anchorIdx from FindFoldAnchor.
func ContainsFoldASCIIAnchored(s, lowerNeedle string, anchorIdx int) bool {
	n := len(lowerNeedle)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	if anchorIdx >= 0 {
		// lowerNeedle[anchorIdx] is a non-letter ASCII byte; no non-ASCII rune lowercases to it,
		// so IndexByte rejecting the anchor proves no match exists without pre-scanning s for ASCII.
		anchor := lowerNeedle[anchorIdx]
		tail := n - anchorIdx - 1
		searchStart := anchorIdx
		searchEnd := len(s) - tail
		for searchStart < searchEnd {
			off := strings.IndexByte(s[searchStart:searchEnd], anchor)
			if off < 0 {
				return false
			}
			start := searchStart + off - anchorIdx
			matched := true
			for j := 0; j < n; j++ {
				if j == anchorIdx {
					continue
				}
				b := s[start+j]
				if b >= utf8.RuneSelf {
					return strings.Contains(strings.ToLower(s), lowerNeedle)
				}
				nb := lowerNeedle[j]
				if nb >= 'a' && nb <= 'z' {
					if (b | 0x20) != nb {
						matched = false
						break
					}
				} else if b != nb {
					matched = false
					break
				}
			}
			if matched {
				return true
			}
			searchStart += off + 1
		}
		return false
	}
	// All needle bytes are ASCII letters 'a'..'z'.
	// Verify ASCII via 8-byte SWAR scan first so Unicode lowercasing collisions (e.g. U+212A -> 'k', U+0130 -> "i\u0307") fall back cleanly,
	// then use SIMD strings.IndexByte on the first letter's lower/upper case bytes.
	if !IsASCII(s) {
		return strings.Contains(strings.ToLower(s), lowerNeedle)
	}
	firstLo := lowerNeedle[0]
	firstHi := firstLo - ('a' - 'A')
	end := len(s) - n + 1
	loPos := strings.IndexByte(s[:end], firstLo)
	if n == 1 {
		return loPos >= 0 || strings.IndexByte(s[:end], firstHi) >= 0
	}
	if loPos < 0 {
		loPos = end
	}
	hiPos := strings.IndexByte(s[:end], firstHi)
	if hiPos < 0 {
		hiPos = end
	}
	for loPos < end || hiPos < end {
		var i int
		if loPos < hiPos {
			i = loPos
			if next := i + 1; next < end {
				if off := strings.IndexByte(s[next:end], firstLo); off >= 0 {
					loPos = next + off
				} else {
					loPos = end
				}
			} else {
				loPos = end
			}
		} else {
			i = hiPos
			if next := i + 1; next < end {
				if off := strings.IndexByte(s[next:end], firstHi); off >= 0 {
					hiPos = next + off
				} else {
					hiPos = end
				}
			} else {
				hiPos = end
			}
		}
		matched := true
		for j := 1; j < n; j++ {
			if (s[i+j] | 0x20) != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

// ContainsFoldLower reports whether strings.Contains(strings.ToLower(s), lowerNeedle), avoiding allocations for ASCII inputs.
func ContainsFoldLower(s, lowerNeedle string) bool {
	if len(lowerNeedle) == 0 {
		return true
	}
	if !IsASCII(lowerNeedle) {
		return strings.Contains(strings.ToLower(s), lowerNeedle)
	}
	return ContainsFoldASCIIAnchored(s, lowerNeedle, FindFoldAnchor(lowerNeedle))
}

// HasPrefixFoldLower reports whether strings.HasPrefix(strings.ToLower(s), lowerPrefix), avoiding allocations for ASCII inputs.
func HasPrefixFoldLower(s, lowerPrefix string) bool {
	n := len(lowerPrefix)
	if n == 0 {
		return true
	}
	if !IsASCII(lowerPrefix) || !IsASCII(s) {
		return strings.HasPrefix(strings.ToLower(s), lowerPrefix)
	}
	if len(s) < n {
		return false
	}
	for i := 0; i < n; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[i] {
			return false
		}
	}
	return true
}

// EqualFoldLower reports whether strings.ToLower(s) == lowerTarget, avoiding allocations for ASCII inputs.
func EqualFoldLower(s, lowerTarget string) bool {
	if !IsASCII(lowerTarget) || !IsASCII(s) {
		return strings.ToLower(s) == lowerTarget
	}
	if len(s) != len(lowerTarget) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerTarget[i] {
			return false
		}
	}
	return true
}
