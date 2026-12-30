//go:build darwin && !ios

package uiserver

import (
	"cmp"
	"errors"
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

type actionSpec struct {
	sel     objc.SEL
	axName  string
	viewIMP uintptr
	elemIMP uintptr
}

type objcCache struct {
	selMainQueue                     objc.SEL
	selAddOperationWithBlock         objc.SEL
	selStringWithUTF8String          objc.SEL
	selRetain                        objc.SEL
	selIsKindOfClass                 objc.SEL
	selStringValue                   objc.SEL
	selUTF8String                    objc.SEL
	selRespondsToSelector            objc.SEL
	selCount                         objc.SEL
	selObjectAtIndex                 objc.SEL
	selNew                           objc.SEL
	selDrain                         objc.SEL
	selSharedApplication             objc.SEL
	selWindowWithWindowNumber        objc.SEL
	selFrame                         objc.SEL
	selBoolValue                     objc.SEL
	selPointValue                    objc.SEL
	selSizeValue                     objc.SEL
	selAccessibilityRole             objc.SEL
	selAccessibilityTitle            objc.SEL
	selAccessibilityLabel            objc.SEL
	selAccessibilityPlaceholderValue objc.SEL
	selIsAccessibilityEnabled        objc.SEL
	selIsAccessibilityFocused        objc.SEL
	selIsAccessibilitySelected       objc.SEL
	selIsAccessibilityExpanded       objc.SEL
	selAccessibilitySubrole          objc.SEL
	selAccessibilityValue            objc.SEL
	selAccessibilityActionNames      objc.SEL
	selAccessibilityIdentifier       objc.SEL
	selControlView                   objc.SEL
	selAccessibilityAttributeNames   objc.SEL
	selContainsObject                objc.SEL
	selAccessibilityAttributeValue   objc.SEL
	selIsAccessibilitySelectorAllow  objc.SEL
	selMethodForSelector             objc.SEL
	selInstanceMethodForSelector     objc.SEL

	clsNSOperationQueue               objc.Class
	clsNSString                       objc.Class
	clsNSNumber                       objc.Class
	clsNSArray                        objc.Class
	clsNSValue                        objc.Class
	clsNSAutoreleasePool              objc.Class
	clsNSApplication                  objc.Class
	clsNSAccessibilityRemoteUIElement objc.Class

	keyAXRole             objc.ID
	keyAXTitle            objc.ID
	keyAXDescription      objc.ID
	keyAXPlaceholderValue objc.ID
	keyAXPosition         objc.ID
	keyAXSize             objc.ID
	keyAXEnabled          objc.ID
	keyAXFocused          objc.ID
	keyAXSelected         objc.ID
	keyAXExpanded         objc.ID
	keyAXSubrole          objc.ID
	keyAXValue            objc.ID
	keyAXChildren         objc.ID

	actions [6]actionSpec
}

var (
	ocOnce sync.Once
	oc     objcCache
)

func initObjCCache() *objcCache {
	ocOnce.Do(func() {
		oc.selMainQueue = sel("mainQueue")
		oc.selAddOperationWithBlock = sel("addOperationWithBlock:")
		oc.selStringWithUTF8String = sel("stringWithUTF8String:")
		oc.selRetain = sel("retain")
		oc.selIsKindOfClass = sel("isKindOfClass:")
		oc.selStringValue = sel("stringValue")
		oc.selUTF8String = sel("UTF8String")
		oc.selRespondsToSelector = sel("respondsToSelector:")
		oc.selCount = sel("count")
		oc.selObjectAtIndex = sel("objectAtIndex:")
		oc.selNew = sel("new")
		oc.selDrain = sel("drain")
		oc.selSharedApplication = sel("sharedApplication")
		oc.selWindowWithWindowNumber = sel("windowWithWindowNumber:")
		oc.selFrame = sel("frame")
		oc.selBoolValue = sel("boolValue")
		oc.selPointValue = sel("pointValue")
		oc.selSizeValue = sel("sizeValue")
		oc.selAccessibilityRole = sel("accessibilityRole")
		oc.selAccessibilityTitle = sel("accessibilityTitle")
		oc.selAccessibilityLabel = sel("accessibilityLabel")
		oc.selAccessibilityPlaceholderValue = sel("accessibilityPlaceholderValue")
		oc.selIsAccessibilityEnabled = sel("isAccessibilityEnabled")
		oc.selIsAccessibilityFocused = sel("isAccessibilityFocused")
		oc.selIsAccessibilitySelected = sel("isAccessibilitySelected")
		oc.selIsAccessibilityExpanded = sel("isAccessibilityExpanded")
		oc.selAccessibilitySubrole = sel("accessibilitySubrole")
		oc.selAccessibilityValue = sel("accessibilityValue")
		oc.selAccessibilityActionNames = sel("accessibilityActionNames")
		oc.selAccessibilityIdentifier = sel("accessibilityIdentifier")
		oc.selControlView = sel("controlView")
		oc.selAccessibilityAttributeNames = sel("accessibilityAttributeNames")
		oc.selContainsObject = sel("containsObject:")
		oc.selAccessibilityAttributeValue = sel("accessibilityAttributeValue:")
		oc.selIsAccessibilitySelectorAllow = sel("isAccessibilitySelectorAllowed:")
		oc.selMethodForSelector = sel("methodForSelector:")
		oc.selInstanceMethodForSelector = sel("instanceMethodForSelector:")

		oc.clsNSOperationQueue = objc.GetClass("NSOperationQueue")
		oc.clsNSString = objc.GetClass("NSString")
		oc.clsNSNumber = objc.GetClass("NSNumber")
		oc.clsNSArray = objc.GetClass("NSArray")
		oc.clsNSValue = objc.GetClass("NSValue")
		oc.clsNSAutoreleasePool = objc.GetClass("NSAutoreleasePool")
		oc.clsNSApplication = objc.GetClass("NSApplication")
		oc.clsNSAccessibilityRemoteUIElement = objc.GetClass("NSAccessibilityRemoteUIElement")

		retainKey := func(s string) objc.ID {
			return objc.ID(oc.clsNSString).Send(oc.selStringWithUTF8String, s).Send(oc.selRetain)
		}
		oc.keyAXRole = retainKey("AXRole")
		oc.keyAXTitle = retainKey("AXTitle")
		oc.keyAXDescription = retainKey("AXDescription")
		oc.keyAXPlaceholderValue = retainKey("AXPlaceholderValue")
		oc.keyAXPosition = retainKey("AXPosition")
		oc.keyAXSize = retainKey("AXSize")
		oc.keyAXEnabled = retainKey("AXEnabled")
		oc.keyAXFocused = retainKey("AXFocused")
		oc.keyAXSelected = retainKey("AXSelected")
		oc.keyAXExpanded = retainKey("AXExpanded")
		oc.keyAXSubrole = retainKey("AXSubrole")
		oc.keyAXValue = retainKey("AXValue")
		oc.keyAXChildren = retainKey("AXChildren")

		clsNSView := objc.ID(objc.GetClass("NSView"))
		clsNSAccElem := objc.ID(objc.GetClass("NSAccessibilityElement"))
		names := [6]string{"Press", "Increment", "Decrement", "Cancel", "Confirm", "ShowMenu"}
		for i, name := range names {
			s := sel("accessibilityPerform" + name)
			var viewIMP, elemIMP uintptr
			if clsNSView != 0 {
				viewIMP = objc.Send[uintptr](clsNSView, oc.selInstanceMethodForSelector, s)
			}
			if clsNSAccElem != 0 {
				elemIMP = objc.Send[uintptr](clsNSAccElem, oc.selInstanceMethodForSelector, s)
			}
			oc.actions[i] = actionSpec{
				sel:     s,
				axName:  "AX" + name,
				viewIMP: viewIMP,
				elemIMP: elemIMP,
			}
		}
	})
	return &oc
}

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
	c := initObjCCache()
	block := objc.NewBlock(func(objc.Block) { fn() })
	objc.ID(c.clsNSOperationQueue).Send(c.selMainQueue).Send(c.selAddOperationWithBlock, block)
	block.Release()
}

type rect struct{ X, Y, Width, Height float64 }

type (
	nsPoint struct{ X, Y float64 }
	nsSize  struct{ Width, Height float64 }
)

func nsString(s string) objc.ID {
	c := initObjCCache()
	return objc.ID(c.clsNSString).Send(c.selStringWithUTF8String, s)
}

func isClass(v objc.ID, cls objc.Class, selKind objc.SEL) bool {
	return v != 0 && cls != 0 && objc.Send[bool](v, selKind, cls)
}

func goString(c *objcCache, v objc.ID) string {
	if v == 0 {
		return ""
	}
	if isClass(v, c.clsNSString, c.selIsKindOfClass) {
		return objc.Send[string](v, c.selUTF8String)
	}
	if isClass(v, c.clsNSNumber, c.selIsKindOfClass) {
		v = v.Send(c.selStringValue)
		if isClass(v, c.clsNSString, c.selIsKindOfClass) {
			return objc.Send[string](v, c.selUTF8String)
		}
	}
	return ""
}

func answersSel(c *objcCache, v objc.ID, method objc.SEL) bool {
	return v != 0 && objc.Send[bool](v, c.selRespondsToSelector, method)
}

func attrVal(c *objcCache, ref, attrNames objc.ID, hasAttrNames bool, key objc.ID) objc.ID {
	if !hasAttrNames || !objc.Send[bool](attrNames, c.selContainsObject, key) {
		return 0
	}
	return ref.Send(c.selAccessibilityAttributeValue, key)
}

func textVal(c *objcCache, ref, attrNames objc.ID, hasAttrNames bool, method objc.SEL, key objc.ID) string {
	if answersSel(c, ref, method) {
		if s := goString(c, ref.Send(method)); s != "" && s != "AXUnknown" {
			return s
		}
	}
	return goString(c, attrVal(c, ref, attrNames, hasAttrNames, key))
}

func boolVal(c *objcCache, ref, attrNames objc.ID, hasAttrNames bool, method objc.SEL, key objc.ID) bool {
	if v := attrVal(c, ref, attrNames, hasAttrNames, key); isClass(v, c.clsNSNumber, c.selIsKindOfClass) {
		return objc.Send[bool](v, c.selBoolValue)
	}
	return answersSel(c, ref, method) && objc.Send[bool](ref, method)
}

// readTree lists the controls of a window of this app as AppKit describes them to other programs. It runs on the main thread.
func readTree(number int, values bool) ([]uilink.Element, error) {
	children, err := unignored()
	if err != nil {
		return nil, err
	}
	c := initObjCCache()
	pool := objc.ID(c.clsNSAutoreleasePool).Send(c.selNew)
	defer pool.Send(c.selDrain)
	window := objc.ID(c.clsNSApplication).Send(c.selSharedApplication).Send(c.selWindowWithWindowNumber, number)
	if window == 0 {
		return nil, errNoWindow
	}
	frame := objc.Send[rect](window, c.selFrame)
	out := make([]uilink.Element, 0, 64)
	var walk func(objc.ID, string, int) error
	walk = func(ref objc.ID, path string, depth int) error {
		if depth > maxDepth || len(out) >= maxElements {
			return errTooLarge
		}
		// A page in a web view belongs to another process, which must not hold up the main thread.
		if isClass(ref, c.clsNSAccessibilityRemoteUIElement, c.selIsKindOfClass) {
			return nil
		}
		attrNames := ref.Send(c.selAccessibilityAttributeNames)
		hasAttrNames := isClass(attrNames, c.clsNSArray, c.selIsKindOfClass)

		e := uilink.Element{
			Path: path,
			Role: textVal(c, ref, attrNames, hasAttrNames, c.selAccessibilityRole, c.keyAXRole),
			ID:   identifier(c, ref),
		}
		e.Name = cmp.Or(
			textVal(c, ref, attrNames, hasAttrNames, c.selAccessibilityTitle, c.keyAXTitle),
			textVal(c, ref, attrNames, hasAttrNames, c.selAccessibilityLabel, c.keyAXDescription),
			textVal(c, ref, attrNames, hasAttrNames, c.selAccessibilityPlaceholderValue, c.keyAXPlaceholderValue),
		)
		if pos := attrVal(c, ref, attrNames, hasAttrNames, c.keyAXPosition); isClass(pos, c.clsNSValue, c.selIsKindOfClass) {
			if size := attrVal(c, ref, attrNames, hasAttrNames, c.keyAXSize); isClass(size, c.clsNSValue, c.selIsKindOfClass) {
				p, s := objc.Send[nsPoint](pos, c.selPointValue), objc.Send[nsSize](size, c.selSizeValue)
				// AppKit counts from the bottom of the screen.
				e.Bounds = uilink.Bounds{X: p.X - frame.X, Y: frame.Y + frame.Height - p.Y - s.Height, Width: s.Width, Height: s.Height}
			}
		}
		// A window or group that does not name the attribute has no such state, though its method says that it is off.
		if enabledAttr := attrVal(c, ref, attrNames, hasAttrNames, c.keyAXEnabled); isClass(enabledAttr, c.clsNSNumber, c.selIsKindOfClass) {
			e.Disabled = !objc.Send[bool](enabledAttr, c.selBoolValue)
		} else if e.Role != "AXWindow" && e.Role != "AXGroup" {
			e.Disabled = !(answersSel(c, ref, c.selIsAccessibilityEnabled) && objc.Send[bool](ref, c.selIsAccessibilityEnabled))
		}
		e.Focused = boolVal(c, ref, attrNames, hasAttrNames, c.selIsAccessibilityFocused, c.keyAXFocused)
		e.Selected = boolVal(c, ref, attrNames, hasAttrNames, c.selIsAccessibilitySelected, c.keyAXSelected)
		e.Expanded = boolVal(c, ref, attrNames, hasAttrNames, c.selIsAccessibilityExpanded, c.keyAXExpanded)
		if values && e.Role != "AXSecureTextField" && textVal(c, ref, attrNames, hasAttrNames, c.selAccessibilitySubrole, c.keyAXSubrole) != "AXSecureTextField" {
			e.Value = textVal(c, ref, attrNames, hasAttrNames, c.selAccessibilityValue, c.keyAXValue)
		}
		e.Actions = actions(c, ref)
		out = append(out, e)
		list := attrVal(c, ref, attrNames, hasAttrNames, c.keyAXChildren)
		if !isClass(list, c.clsNSArray, c.selIsKindOfClass) {
			return nil
		}
		unignoredList := children(list)
		if !isClass(unignoredList, c.clsNSArray, c.selIsKindOfClass) {
			return nil
		}
		count := objc.Send[uint](unignoredList, c.selCount)
		for i := range count {
			child := unignoredList.Send(c.selObjectAtIndex, i)
			if err := walk(child, path+"."+strconv.Itoa(int(i)), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return out, walk(window, "0", 0)
}

// offers reports whether ref has a method of its own for an action and allows it now. All views inherit one that does nothing.
func offers(c *objcCache, ref objc.ID, spec actionSpec) bool {
	if !answersSel(c, ref, spec.sel) || !objc.Send[bool](ref, c.selIsAccessibilitySelectorAllow, spec.sel) {
		return false
	}
	own := objc.Send[uintptr](ref, c.selMethodForSelector, spec.sel)
	if (spec.viewIMP != 0 && own == spec.viewIMP) || (spec.elemIMP != 0 && own == spec.elemIMP) {
		return false
	}
	return true
}

// actions names what ref can do. Controls of AppKit name it themselves, and for those of NSGo macOS goes by their methods.
func actions(c *objcCache, ref objc.ID) []string {
	list := ref.Send(c.selAccessibilityActionNames)
	if isClass(list, c.clsNSArray, c.selIsKindOfClass) {
		if count := objc.Send[uint](list, c.selCount); count > 0 {
			out := make([]string, count)
			for i := range count {
				out[i] = goString(c, list.Send(c.selObjectAtIndex, i))
			}
			return out
		}
	}
	var out []string
	for _, spec := range c.actions {
		if offers(c, ref, spec) {
			out = append(out, spec.axName)
		}
	}
	return out
}

// identifier asks ref itself, because its attribute names leave the identifier out. A cell has that of its control.
func identifier(c *objcCache, ref objc.ID) string {
	if answersSel(c, ref, c.selAccessibilityIdentifier) {
		if own := goString(c, ref.Send(c.selAccessibilityIdentifier)); own != "" {
			return own
		}
	}
	if !answersSel(c, ref, c.selControlView) {
		return ""
	}
	cv := ref.Send(c.selControlView)
	if !answersSel(c, cv, c.selAccessibilityIdentifier) {
		return ""
	}
	return goString(c, cv.Send(c.selAccessibilityIdentifier))
}
