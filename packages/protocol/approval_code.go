package protocol

import (
	"regexp"
	"strings"
	"time"
)

// Approvals outside of Kaji: a sign-in of another program, such as gh auth login, shows a short code that somebody confirms on a web page while the program waits.

var (
	// approvalCodeShape is a code as such sign-ins show it: two or three groups of capitals and digits.
	approvalCodeShape = regexp.MustCompile(`\b[A-Z0-9]{3,5}(?:-[A-Z0-9]{3,5}){1,2}\b`)
	// approvalCodeLabel is a code without groups that is named as one.
	approvalCodeLabel = regexp.MustCompile(`(?i:\b(?:device|user|one-time|verification|approval|pairing|confirmation)[ -]code(?:\s+is)?)\W{0,6}([A-Z0-9]{6,10})\b`)
	approvalWord      = regexp.MustCompile(`(?i)\bcodes?\b|验证码|授权码|设备码`)
	approvalLink      = regexp.MustCompile(`https?://\S+`)
	approvalPage      = regexp.MustCompile(`(?i)https?://\S*(?:device|activate|authorize|oauth|login|signin|sign-in)\S*`)
)

// ApprovalCode returns the code that text asks somebody to confirm elsewhere, empty when there is none. A code counts only near the word, so that the number of a ticket or a model is none.
func ApprovalCode(text string) string {
	if !approvalWord.MatchString(text) {
		return ""
	}
	if m := approvalCodeLabel.FindStringSubmatch(text); m != nil && strings.ContainsAny(m[1], "0123456789") {
		return m[1]
	}
	// A link can have such a group in it too.
	return approvalCodeShape.FindString(approvalLink.ReplaceAllString(text, " "))
}

// PendingApproval returns what a session says at the end of its reply when it waits for somebody to confirm a code on a web page, which is mostly no question, and the code. Both are empty without one.
func PendingApproval(reply string) (ask, code string) {
	tail := strings.TrimSpace(reply)
	// The code may stand in a block of its own, with a sentence after it.
	if r := []rune(tail); len(r) > maxNeedText {
		tail = string(r[len(r)-maxNeedText:])
	}
	if !approvalPage.MatchString(tail) {
		return "", ""
	}
	if code = ApprovalCode(tail); code == "" {
		return "", ""
	}
	return oneLine(tail, maxNeedText), code
}

// signInOver is what a session needs when the sign-in that waited for a code is over and nothing makes the session go on.
const signInOver = "The sign-in that waited for a code has ended. Write to the session so that it goes on."

// CodesOver returns p without the codes that somebody was asked to confirm until the given time, after the command that waited for them ended: they were confirmed or ran out, and are worth nothing any more.
func (p *SessionProgress) CodesOver(until time.Time) *SessionProgress {
	return p.withoutNeeds(func(n SessionNeed) bool { return n.Code != "" && !n.Since.After(until) })
}

// SignInOver returns p with the need that somebody writes to the session, whose agent does not hear by itself that the sign-in ended.
func (p *SessionProgress) SignInOver(now time.Time) *SessionProgress {
	p = p.CodesOver(now)
	if p.NeedsSince() != nil {
		// It asks for something else too, whose answer makes it go on.
		return p
	}
	next := *p.Asked(signInOver, false, now)
	next.Needs[0].Kind = NeedInput
	return &next
}

// HeardOfSignIn returns p without the need of SignInOver, after the agent went on by itself.
func (p *SessionProgress) HeardOfSignIn() *SessionProgress {
	return p.withoutNeeds(func(n SessionNeed) bool { return n.Text == signInOver })
}
