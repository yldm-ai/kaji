package state

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	// DefaultInterfaceSize is the interface size at which texts show at the sizes they are written with.
	DefaultInterfaceSize = 14
	// DefaultCodeSize is the code size of a user who chose none.
	DefaultCodeSize = 13
)

// InterfaceSizes and CodeSizes are the sizes to choose from, in points.
var (
	InterfaceSizes = []int{13, 14, 15, 16, 18, 20}
	CodeSizes      = []int{12, 13, 14, 15, 16, 18, 20}
)

// The actions that change the size of texts and of code together. Going back to the default sizes has no key, since mod+0 opens the fleet.
const (
	ActionTextLarger  = "text.larger"
	ActionTextSmaller = "text.smaller"
	ActionTextDefault = "text.default"
)

var textSizeShortcuts = []ShortcutAction{
	{ID: ActionTextLarger, Default: "mod+=", Group: ShortcutGroupGeneral, Run: func(s *AppState) bool { return s.StepTextSize(1) }},
	{ID: ActionTextSmaller, Default: "mod+-", Group: ShortcutGroupGeneral, Run: func(s *AppState) bool { return s.StepTextSize(-1) }},
	{ID: ActionTextDefault, Group: ShortcutGroupGeneral, Run: (*AppState).ResetTextSize},
}

// StepTextSize shows texts and code one size larger, or smaller when by is negative, and reports whether either changed.
func (s *AppState) StepTextSize(by int) bool {
	return s.setTextSizes(stepSize(InterfaceSizes, s.InterfaceSize.GetUntracked(), by), stepSize(CodeSizes, s.CodeSize.GetUntracked(), by))
}

// ResetTextSize goes back to the default sizes and reports whether either changed.
func (s *AppState) ResetTextSize() bool {
	return s.setTextSizes(DefaultInterfaceSize, DefaultCodeSize)
}

func (s *AppState) setTextSizes(text, code int) bool {
	changed := false
	if text != s.InterfaceSize.GetUntracked() {
		_ = s.InterfaceSize.Set(text)
		changed = true
	}
	if code != s.CodeSize.GetUntracked() {
		_ = s.CodeSize.Set(code)
		changed = true
	}
	return changed
}

// stepSize is the next of sizes above cur, or below it when by is negative, and cur when there is none.
func stepSize(sizes []int, cur, by int) int {
	at, found := slices.BinarySearch(sizes, cur)
	if by < 0 {
		at--
	} else if found {
		at++
	}
	if at < 0 || at >= len(sizes) {
		return cur
	}
	return sizes[at]
}

// InterfaceScale is how much larger than at DefaultInterfaceSize the user wants texts (tracked). It counts on top of the system's text size.
func (s *AppState) InterfaceScale() float32 {
	return float32(s.InterfaceSize.Get()) / DefaultInterfaceSize
}

// CodeFontSize is the font size to give a text of code so that it shows at the code size (tracked): every text is scaled by InterfaceScale, which the code size replaces. A terminal takes the code size itself, since its cells are drawn on a canvas that no text scale reaches.
func (s *AppState) CodeFontSize() core.Points {
	return core.Points(float32(s.CodeSize.Get()) / s.InterfaceScale())
}
