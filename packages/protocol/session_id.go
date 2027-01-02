package protocol

import "strings"

const (
	sessionIDKind = "se-"
	// sessionIDHostMax keeps the IDs short enough for file names, Git refs and tables.
	sessionIDHostMax = 40
)

// SessionIDPrefix is what the IDs of the sessions start with that the computer called host makes: "build-server-se-" for "Build Server". IDs are parts of Git refs, paths and commands that people paste into a shell, so only ASCII letters, digits and dashes of the name stay. A name without any leaves the plain "se-".
func SessionIDPrefix(host string) string {
	var b strings.Builder
	dash := false
	for _, c := range strings.ToLower(host) {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			dash = b.Len() > 0
			continue
		}
		if b.Len() >= sessionIDHostMax {
			break
		}
		if dash {
			b.WriteByte('-')
			dash = false
		}
		b.WriteRune(c)
	}
	if b.Len() == 0 {
		return sessionIDKind
	}
	return b.String() + "-" + sessionIDKind
}

// IsSessionID reports whether ref has the form of a session ID, with the name of a computer or, as older ones, without.
func IsSessionID(ref string) bool {
	return strings.HasPrefix(ref, sessionIDKind) || strings.Contains(ref, "-"+sessionIDKind)
}

// ShortSessionID is id without the name of its computer and the "se-": the part that tells the sessions of one computer apart.
func ShortSessionID(id string) string {
	if i := strings.LastIndex(id, "-"+sessionIDKind); i >= 0 {
		return id[i+1+len(sessionIDKind):]
	}
	return strings.TrimPrefix(id, sessionIDKind)
}

// SessionIDMatches reports whether ref is the start of id, or of its short form with or without the "se-".
func SessionIDMatches(id, ref string) bool {
	if ref == "" {
		return false
	}
	if strings.HasPrefix(id, ref) {
		return true
	}
	short := strings.TrimPrefix(ref, sessionIDKind)
	return short != "" && strings.HasPrefix(ShortSessionID(id), short)
}
