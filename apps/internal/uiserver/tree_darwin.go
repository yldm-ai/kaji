//go:build darwin && !ios

package uiserver

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/yldm-ai/kaji/packages/client/uilink"
)

// The limits of kaji ui tree.
const (
	maxDepth    = 100
	maxElements = 10000
)

var errTooLarge = errors.New("the window has too many controls to list")

var sel = objc.RegisterName

// unignored is NSAccessibilityUnignoredChildren: it puts the children of an element that only groups others in its place, as other programs see it.
var unignored = sync.OnceValues(func() (func(objc.ID) objc.ID, error) {
	lib, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, err
	}
	var fn func(objc.ID) objc.ID
	purego.RegisterLibFunc(&fn, lib, "NSAccessibilityUnignoredChildren")
	return fn, nil
})

// onMain runs fn on the main thread, where AppKit has to be asked.
func onMain(fn func()) {
	block := objc.NewBlock(func(objc.Block) { fn() })
	objc.ID(objc.GetClass("NSOperationQueue")).Send(sel("mainQueue")).Send(sel("addOperationWithBlock:"), block)
	block.Release()
}

type rect struct{ X, Y, Width, Height float64 }

type (
	nsPoint struct{ X, Y float64 }
	nsSize  struct{ Width, Height float64 }
)

func nsString(s string) objc.ID {
	return objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), s)
}

func isA(v objc.ID, class string) bool {
	c := objc.GetClass(class)
	return v != 0 && c != 0 && objc.Send[bool](v, sel("isKindOfClass:"), c)
}

func goString(v objc.ID) string {
	if isA(v, "NSNumber") {
		v = v.Send(sel("stringValue"))
	}
	if !isA(v, "NSString") {
		return ""
	}
	return objc.Send[string](v, sel("UTF8String"))
}

func answers(v objc.ID, method string) bool {
	return v != 0 && objc.Send[bool](v, sel("respondsToSelector:"), sel(method))
}

func each(list objc.ID, fn func(int, objc.ID) error) error {
	if !isA(list, "NSArray") {
		return nil
	}
	for i := range objc.Send[uint](list, sel("count")) {
		if err := fn(int(i), list.Send(sel("objectAtIndex:"), i)); err != nil {
			return err
		}
	}
	return nil
}

// readTree lists the controls of a window of this app as AppKit describes them to other programs. It runs on the main thread.
func readTree(number int, values bool) ([]uilink.Element, error) {
	children, err := unignored()
	if err != nil {
		return nil, err
	}
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(sel("new"))
	defer pool.Send(sel("drain"))
	window := objc.ID(objc.GetClass("NSApplication")).Send(sel("sharedApplication")).Send(sel("windowWithWindowNumber:"), number)
	if window == 0 {
		return nil, errNoWindow
	}
	frame := objc.Send[rect](window, sel("frame"))
	var out []uilink.Element
	var walk func(objc.ID, string, int) error
	walk = func(ref objc.ID, path string, depth int) error {
		if depth > maxDepth || len(out) >= maxElements {
			return errTooLarge
		}
		// A page in a web view belongs to another process, which must not hold up the main thread.
		if isA(ref, "NSAccessibilityRemoteUIElement") {
			return nil
		}
		attr := attributes(ref)
		text := func(method, name string) string {
			if answers(ref, method) {
				if s := goString(ref.Send(sel(method))); s != "" && s != "AXUnknown" {
					return s
				}
			}
			return goString(attr(name))
		}
		on := func(method, name string) bool {
			if v := attr(name); isA(v, "NSNumber") {
				return objc.Send[bool](v, sel("boolValue"))
			}
			return answers(ref, method) && objc.Send[bool](ref, sel(method))
		}
		e := uilink.Element{Path: path, Role: text("accessibilityRole", "AXRole"), ID: identifier(ref)}
		e.Name = cmp.Or(text("accessibilityTitle", "AXTitle"), text("accessibilityLabel", "AXDescription"), text("accessibilityPlaceholderValue", "AXPlaceholderValue"))
		if pos, size := attr("AXPosition"), attr("AXSize"); isA(pos, "NSValue") && isA(size, "NSValue") {
			p, s := objc.Send[nsPoint](pos, sel("pointValue")), objc.Send[nsSize](size, sel("sizeValue"))
			// AppKit counts from the bottom of the screen.
			e.Bounds = uilink.Bounds{X: p.X - frame.X, Y: frame.Y + frame.Height - p.Y - s.Height, Width: s.Width, Height: s.Height}
		}
		// A window or group that does not name the attribute has no such state, though its method says that it is off.
		if isA(attr("AXEnabled"), "NSNumber") || e.Role != "AXWindow" && e.Role != "AXGroup" {
			e.Disabled = !on("isAccessibilityEnabled", "AXEnabled")
		}
		e.Focused = on("isAccessibilityFocused", "AXFocused")
		e.Selected = on("isAccessibilitySelected", "AXSelected")
		e.Expanded = on("isAccessibilityExpanded", "AXExpanded")
		if values && !slices.Contains([]string{e.Role, text("accessibilitySubrole", "AXSubrole")}, "AXSecureTextField") {
			e.Value = text("accessibilityValue", "AXValue")
		}
		e.Actions = actions(ref)
		out = append(out, e)
		list := attr("AXChildren")
		if !isA(list, "NSArray") {
			return nil
		}
		return each(children(list), func(i int, child objc.ID) error {
			return walk(child, path+"."+strconv.Itoa(i), depth+1)
		})
	}
	return out, walk(window, "0", 0)
}

// offers reports whether ref has a method of its own for an action and allows it now. All views inherit one that does nothing.
func offers(ref objc.ID, method string) bool {
	if !answers(ref, method) || !objc.Send[bool](ref, sel("isAccessibilitySelectorAllowed:"), sel(method)) {
		return false
	}
	own := objc.Send[uintptr](ref, sel("methodForSelector:"), sel(method))
	for _, class := range []string{"NSView", "NSAccessibilityElement"} {
		if own == objc.Send[uintptr](objc.ID(objc.GetClass(class)), sel("instanceMethodForSelector:"), sel(method)) {
			return false
		}
	}
	return true
}

// actions names what ref can do. Controls of AppKit name it themselves, and for those of NSGo macOS goes by their methods.
func actions(ref objc.ID) []string {
	var out []string
	_ = each(ref.Send(sel("accessibilityActionNames")), func(_ int, name objc.ID) error {
		out = append(out, goString(name))
		return nil
	})
	if out != nil {
		return out
	}
	for _, name := range []string{"Press", "Increment", "Decrement", "Cancel", "Confirm", "ShowMenu"} {
		if offers(ref, "accessibilityPerform"+name) {
			out = append(out, "AX"+name)
		}
	}
	return out
}

// identifier asks ref itself, because its attribute names leave the identifier out. A cell has that of its control.
func identifier(ref objc.ID) string {
	read := func(v objc.ID) string {
		if !answers(v, "accessibilityIdentifier") {
			return ""
		}
		return goString(v.Send(sel("accessibilityIdentifier")))
	}
	if own := read(ref); own != "" || !answers(ref, "controlView") {
		return own
	}
	return read(ref.Send(sel("controlView")))
}

// attributes returns how to read the accessibility attributes of ref. Those it does not name are left alone, as a control may throw an exception for them.
func attributes(ref objc.ID) func(name string) objc.ID {
	names := ref.Send(sel("accessibilityAttributeNames"))
	return func(name string) objc.ID {
		key := nsString(name)
		if !isA(names, "NSArray") || !objc.Send[bool](names, sel("containsObject:"), key) {
			return 0
		}
		return ref.Send(sel("accessibilityAttributeValue:"), key)
	}
}
