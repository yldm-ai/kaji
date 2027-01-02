package main

import (
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/mod/semver"
)

// span is a range of affected versions, without the "v". An empty high leaves it open, and last says that high itself is affected.
type span struct {
	low, high string
	last      bool
}

const version = `v?(\d+(?:\.\d+){0,2}(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?)`

var (
	bound       = regexp.MustCompile(`(<=|>=|==|<|>|=)?\s*` + version)
	hyphenRange = regexp.MustCompile(version + `\s+-\s+` + version)
	bareLow     = regexp.MustCompile(`(^|,)\s*` + version + `\s*<`)
	everything  = regexp.MustCompile(`(?i)^(\*|all( versions)?)$`)
	alternative = regexp.MustCompile(`\|\||;`)
	// "1.0.0-2.0.0" is a range to whoever wrote it, and a prerelease to semver.
	versionAsPrerelease = regexp.MustCompile(`-v?\d+\.\d+(\.\d+)?$`)
	operators           = strings.NewReplacer("≤", "<=", "≥", ">=", "=<", "<=", "=>", ">=")
)

// parseRange reads the affected versions of an advisory, which are free text. It returns false for whatever it does not understand completely; the caller must then take every version as affected.
func parseRange(text, patched string) ([]span, bool) {
	text = strings.TrimSpace(operators.Replace(text))
	if everything.MatchString(text) {
		return []span{{low: "0"}}, true
	}
	var spans []span
	for _, alt := range alternative.Split(text, -1) {
		if strings.TrimSpace(alt) == "" {
			continue
		}
		found, ok := parseAlternative(alt, patched)
		if !ok {
			return nil, false
		}
		spans = append(spans, found...)
	}
	return spans, len(spans) > 0
}

func parseAlternative(text, patched string) ([]span, bool) {
	text = hyphenRange.ReplaceAllString(text, ">=$1 <=$2")
	text = bareLow.ReplaceAllString(text, "$1>=$2 <")
	if strings.Trim(bound.ReplaceAllString(text, ""), " ,\t\r\n") != "" {
		return nil, false
	}
	var spans []span
	low, upper := "", false
	for _, m := range bound.FindAllStringSubmatch(text, -1) {
		op, v := m[1], m[2]
		if !semver.IsValid("v"+v) || versionAsPrerelease.MatchString(v) {
			return nil, false
		}
		switch op {
		case ">", ">=":
			if low != "" {
				return nil, false
			}
			low = v // OSV has no exclusive lower bound, so ">" reports one version too many.
		case "<", "<=":
			// Two upper bounds in a row, such as "<= 20.10.26, <= 23.0.7", leave open where the second range begins.
			if low == "" && upper {
				return nil, false
			}
			s := span{low: low, high: v}
			if op == "<=" {
				s.high, s.last = lastOf(v)
			}
			if low == "" {
				s.low = "0" // In OSV this is before every version, also before 0.0.0-alpha.
			} else if c := compare(s.high, low); c < 0 || c == 0 && !s.last {
				return nil, false
			}
			spans = append(spans, s)
			low, upper = "", true
		default:
			if low != "" {
				return nil, false
			}
			high, last := lastOf(v)
			spans = append(spans, span{low: v, high: high, last: last})
		}
	}
	if low != "" {
		spans = append(spans, span{low: low, high: firstPatched(patched, low)})
	}
	return spans, true
}

// lastOf is the end of a range up to and including v. For a version without all its parts, such as 1.6, this is everything before 1.7.
func lastOf(v string) (high string, last bool) {
	parts := strings.Split(v, ".")
	if len(parts) > 2 {
		return v, true
	}
	n, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil {
		return "", false
	}
	parts[len(parts)-1] = strconv.Itoa(n + 1)
	return strings.Join(append(parts, "0", "0")[:3], ".") + "-0", false
}

// firstPatched is the lowest version above low in the patched versions, or "" when there is none.
func firstPatched(patched, low string) string {
	first := ""
	for _, m := range bound.FindAllStringSubmatch(patched, -1) {
		v := m[2]
		if strings.Contains(v, ".") && semver.IsValid("v"+v) && compare(v, low) > 0 && (first == "" || compare(v, first) < 0) {
			first = v
		}
	}
	return first
}

func compare(a, b string) int { return semver.Compare("v"+a, "v"+b) }
