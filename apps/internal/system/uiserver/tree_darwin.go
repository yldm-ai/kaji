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
	selInstancesRespondToSelector    objc.SEL

	clsNSObject                       objc.Class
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

	// Pre-registered typed objc_msgSend entry points avoid objc.Send[T]'s per-call reflect.MakeFunc overhead.
	sendID0      func(objc.ID, objc.SEL) objc.ID
	sendID1ID    func(objc.ID, objc.SEL, objc.ID) objc.ID
	sendID1Uint  func(objc.ID, objc.SEL, uint) objc.ID
	sendID1Int   func(objc.ID, objc.SEL, int) objc.ID
	sendID1Str   func(objc.ID, objc.SEL, string) objc.ID
	sendBool0    func(objc.ID, objc.SEL) bool
	sendBool1Cls func(objc.ID, objc.SEL, objc.Class) bool
	sendBool1Sel func(objc.ID, objc.SEL, objc.SEL) bool
	sendBool1ID  func(objc.ID, objc.SEL, objc.ID) bool
	sendUint0    func(objc.ID, objc.SEL) uint
	sendPtr1Sel  func(objc.ID, objc.SEL, objc.SEL) uintptr
	sendStr0     func(objc.ID, objc.SEL) string
	sendPoint0   func(objc.ID, objc.SEL) nsPoint
	sendSize0    func(objc.ID, objc.SEL) nsSize
}

const (
	selBitRole uint16 = 1 << iota
	selBitTitle
	selBitLabel
	selBitPlaceholder
	selBitEnabled
	selBitFocused
	selBitSelected
	selBitExpanded
	selBitSubrole
	selBitValue
	selBitIdentifier
	selBitControlView
)

type classCaps struct {
	isRemoteUI bool
	isNSObject bool
	selMask    uint16
	actionMask uint8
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
		oc.selInstancesRespondToSelector = sel("instancesRespondToSelector:")

		oc.clsNSObject = objc.GetClass("NSObject")
		oc.clsNSOperationQueue = objc.GetClass("NSOperationQueue")
		oc.clsNSString = objc.GetClass("NSString")
		oc.clsNSNumber = objc.GetClass("NSNumber")
		oc.clsNSArray = objc.GetClass("NSArray")
		oc.clsNSValue = objc.GetClass("NSValue")
		oc.clsNSAutoreleasePool = objc.GetClass("NSAutoreleasePool")
		oc.clsNSApplication = objc.GetClass("NSApplication")
		oc.clsNSAccessibilityRemoteUIElement = objc.GetClass("NSAccessibilityRemoteUIElement")

		if libobjc, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_GLOBAL|purego.RTLD_NOW); err == nil {
			if msgSendSym, err := purego.Dlsym(libobjc, "objc_msgSend"); err == nil {
				purego.RegisterFunc(&oc.sendID0, msgSendSym)
				purego.RegisterFunc(&oc.sendID1ID, msgSendSym)
				purego.RegisterFunc(&oc.sendID1Uint, msgSendSym)
				purego.RegisterFunc(&oc.sendID1Int, msgSendSym)
				purego.RegisterFunc(&oc.sendID1Str, msgSendSym)
				purego.RegisterFunc(&oc.sendBool0, msgSendSym)
				purego.RegisterFunc(&oc.sendBool1Cls, msgSendSym)
				purego.RegisterFunc(&oc.sendBool1Sel, msgSendSym)
				purego.RegisterFunc(&oc.sendBool1ID, msgSendSym)
				purego.RegisterFunc(&oc.sendUint0, msgSendSym)
				purego.RegisterFunc(&oc.sendPtr1Sel, msgSendSym)
				purego.RegisterFunc(&oc.sendStr0, msgSendSym)
				purego.RegisterFunc(&oc.sendPoint0, msgSendSym)
				purego.RegisterFunc(&oc.sendSize0, msgSendSym)
			}
		}

		retainKey := func(s string) objc.ID {
			return oc.sendID0(oc.sendID1Str(objc.ID(oc.clsNSString), oc.selStringWithUTF8String, s), oc.selRetain)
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
				viewIMP = oc.sendPtr1Sel(clsNSView, oc.selInstanceMethodForSelector, s)
			}
			if clsNSAccElem != 0 {
				elemIMP = oc.sendPtr1Sel(clsNSAccElem, oc.selInstanceMethodForSelector, s)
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
	c.sendID0(objc.ID(c.clsNSOperationQueue), c.selMainQueue).Send(c.selAddOperationWithBlock, block)
	block.Release()
}

type rect struct{ X, Y, Width, Height float64 }

type (
	nsPoint struct{ X, Y float64 }
	nsSize  struct{ Width, Height float64 }
)

func nsString(s string) objc.ID {
	c := initObjCCache()
	return c.sendID1Str(objc.ID(c.clsNSString), c.selStringWithUTF8String, s)
}

func isClass(c *objcCache, v objc.ID, cls objc.Class) bool {
	return v != 0 && cls != 0 && c.sendBool1Cls(v, c.selIsKindOfClass, cls)
}

func goString(c *objcCache, v objc.ID) string {
	if v == 0 {
		return ""
	}
	if isClass(c, v, c.clsNSString) {
		return c.sendStr0(v, c.selUTF8String)
	}
	if isClass(c, v, c.clsNSNumber) {
		v = c.sendID0(v, c.selStringValue)
		if isClass(c, v, c.clsNSString) {
			return c.sendStr0(v, c.selUTF8String)
		}
	}
	return ""
}

func answersSel(c *objcCache, v objc.ID, method objc.SEL) bool {
	return v != 0 && c.sendBool1Sel(v, c.selRespondsToSelector, method)
}

func answersCap(c *objcCache, v objc.ID, caps classCaps, bit uint16, method objc.SEL) bool {
	if caps.isNSObject {
		return caps.selMask&bit != 0
	}
	return answersSel(c, v, method)
}

func attrVal(c *objcCache, ref, attrNames objc.ID, hasAttrNames bool, key objc.ID) objc.ID {
	if !hasAttrNames || !c.sendBool1ID(attrNames, c.selContainsObject, key) {
		return 0
	}
	return c.sendID1ID(ref, c.selAccessibilityAttributeValue, key)
}

func textVal(c *objcCache, ref objc.ID, caps classCaps, attrNames objc.ID, hasAttrNames bool, bit uint16, method objc.SEL, key objc.ID) string {
	if answersCap(c, ref, caps, bit, method) {
		if s := goString(c, c.sendID0(ref, method)); s != "" && s != "AXUnknown" {
			return s
		}
	}
	return goString(c, attrVal(c, ref, attrNames, hasAttrNames, key))
}

func boolVal(c *objcCache, ref objc.ID, caps classCaps, attrNames objc.ID, hasAttrNames bool, bit uint16, method objc.SEL, key objc.ID) bool {
	if v := attrVal(c, ref, attrNames, hasAttrNames, key); isClass(c, v, c.clsNSNumber) {
		return c.sendBool0(v, c.selBoolValue)
	}
	return answersCap(c, ref, caps, bit, method) && c.sendBool0(ref, method)
}

func lookupClassCaps(c *objcCache, cache map[objc.Class]classCaps, ref objc.ID) classCaps {
	cls := ref.Class()
	if cls != 0 {
		if caps, ok := cache[cls]; ok {
			return caps
		}
	}
	var caps classCaps
	caps.isRemoteUI = isClass(c, ref, c.clsNSAccessibilityRemoteUIElement)
	if !caps.isRemoteUI && cls != 0 && isClass(c, ref, c.clsNSObject) {
		caps.isNSObject = true
		clsID := objc.ID(cls)
		check := func(s objc.SEL, bit uint16) {
			if c.sendBool1Sel(clsID, c.selInstancesRespondToSelector, s) {
				caps.selMask |= bit
			}
		}
		check(c.selAccessibilityRole, selBitRole)
		check(c.selAccessibilityTitle, selBitTitle)
		check(c.selAccessibilityLabel, selBitLabel)
		check(c.selAccessibilityPlaceholderValue, selBitPlaceholder)
		check(c.selIsAccessibilityEnabled, selBitEnabled)
		check(c.selIsAccessibilityFocused, selBitFocused)
		check(c.selIsAccessibilitySelected, selBitSelected)
		check(c.selIsAccessibilityExpanded, selBitExpanded)
		check(c.selAccessibilitySubrole, selBitSubrole)
		check(c.selAccessibilityValue, selBitValue)
		check(c.selAccessibilityIdentifier, selBitIdentifier)
		check(c.selControlView, selBitControlView)
		for i, spec := range c.actions {
			if !c.sendBool1Sel(clsID, c.selInstancesRespondToSelector, spec.sel) {
				continue
			}
			own := c.sendPtr1Sel(clsID, c.selInstanceMethodForSelector, spec.sel)
			if (spec.viewIMP != 0 && own == spec.viewIMP) || (spec.elemIMP != 0 && own == spec.elemIMP) {
				continue
			}
			caps.actionMask |= 1 << uint(i)
		}
	}
	if cls != 0 {
		cache[cls] = caps
	}
	return caps
}

func childPath(parent string, i uint) string {
	var buf [64]byte
	out := buf[:0]
	if len(parent)+1+20 > len(buf) {
		out = make([]byte, 0, len(parent)+12)
	}
	out = append(out, parent...)
	out = append(out, '.')
	out = strconv.AppendUint(out, uint64(i), 10)
	return string(out)
}

// readTree lists the controls of a window of this app as AppKit describes them to other programs. It runs on the main thread.
func readTree(number int, values bool) ([]uilink.Element, error) {
	children, err := unignored()
	if err != nil {
		return nil, err
	}
	c := initObjCCache()
	pool := c.sendID0(objc.ID(c.clsNSAutoreleasePool), c.selNew)
	defer c.sendID0(pool, c.selDrain)
	appObj := c.sendID0(objc.ID(c.clsNSApplication), c.selSharedApplication)
	window := c.sendID1Int(appObj, c.selWindowWithWindowNumber, number)
	if window == 0 {
		return nil, errNoWindow
	}
	frame := objc.Send[rect](window, c.selFrame)
	out := make([]uilink.Element, 0, 64)
	capsCache := make(map[objc.Class]classCaps, 16)
	var walk func(objc.ID, string, int) error
	walk = func(ref objc.ID, path string, depth int) error {
		if depth > maxDepth || len(out) >= maxElements {
			return errTooLarge
		}
		caps := lookupClassCaps(c, capsCache, ref)
		// A page in a web view belongs to another process, which must not hold up the main thread.
		if caps.isRemoteUI {
			return nil
		}
		attrNames := c.sendID0(ref, c.selAccessibilityAttributeNames)
		hasAttrNames := isClass(c, attrNames, c.clsNSArray)

		e := uilink.Element{
			Path: path,
			Role: textVal(c, ref, caps, attrNames, hasAttrNames, selBitRole, c.selAccessibilityRole, c.keyAXRole),
			ID:   identifier(c, capsCache, ref, caps),
		}
		e.Name = cmp.Or(
			textVal(c, ref, caps, attrNames, hasAttrNames, selBitTitle, c.selAccessibilityTitle, c.keyAXTitle),
			textVal(c, ref, caps, attrNames, hasAttrNames, selBitLabel, c.selAccessibilityLabel, c.keyAXDescription),
			textVal(c, ref, caps, attrNames, hasAttrNames, selBitPlaceholder, c.selAccessibilityPlaceholderValue, c.keyAXPlaceholderValue),
		)
		if pos := attrVal(c, ref, attrNames, hasAttrNames, c.keyAXPosition); isClass(c, pos, c.clsNSValue) {
			if size := attrVal(c, ref, attrNames, hasAttrNames, c.keyAXSize); isClass(c, size, c.clsNSValue) {
				p, s := c.sendPoint0(pos, c.selPointValue), c.sendSize0(size, c.selSizeValue)
				// AppKit counts from the bottom of the screen.
				e.Bounds = uilink.Bounds{X: p.X - frame.X, Y: frame.Y + frame.Height - p.Y - s.Height, Width: s.Width, Height: s.Height}
			}
		}
		// A window or group that does not name the attribute has no such state, though its method says that it is off.
		if enabledAttr := attrVal(c, ref, attrNames, hasAttrNames, c.keyAXEnabled); isClass(c, enabledAttr, c.clsNSNumber) {
			e.Disabled = !c.sendBool0(enabledAttr, c.selBoolValue)
		} else if e.Role != "AXWindow" && e.Role != "AXGroup" {
			e.Disabled = !(answersCap(c, ref, caps, selBitEnabled, c.selIsAccessibilityEnabled) && c.sendBool0(ref, c.selIsAccessibilityEnabled))
		}
		e.Focused = boolVal(c, ref, caps, attrNames, hasAttrNames, selBitFocused, c.selIsAccessibilityFocused, c.keyAXFocused)
		e.Selected = boolVal(c, ref, caps, attrNames, hasAttrNames, selBitSelected, c.selIsAccessibilitySelected, c.keyAXSelected)
		e.Expanded = boolVal(c, ref, caps, attrNames, hasAttrNames, selBitExpanded, c.selIsAccessibilityExpanded, c.keyAXExpanded)
		if values && e.Role != "AXSecureTextField" && textVal(c, ref, caps, attrNames, hasAttrNames, selBitSubrole, c.selAccessibilitySubrole, c.keyAXSubrole) != "AXSecureTextField" {
			e.Value = textVal(c, ref, caps, attrNames, hasAttrNames, selBitValue, c.selAccessibilityValue, c.keyAXValue)
		}
		e.Actions = actions(c, ref, caps)
		out = append(out, e)
		list := attrVal(c, ref, attrNames, hasAttrNames, c.keyAXChildren)
		if !isClass(c, list, c.clsNSArray) {
			return nil
		}
		unignoredList := children(list)
		if !isClass(c, unignoredList, c.clsNSArray) {
			return nil
		}
		count := c.sendUint0(unignoredList, c.selCount)
		for i := range count {
			child := c.sendID1Uint(unignoredList, c.selObjectAtIndex, i)
			if err := walk(child, childPath(path, i), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return out, walk(window, "0", 0)
}

// offers reports whether ref has a method of its own for an action and allows it now. All views inherit one that does nothing.
func offers(c *objcCache, ref objc.ID, spec actionSpec) bool {
	if !answersSel(c, ref, spec.sel) || !c.sendBool1Sel(ref, c.selIsAccessibilitySelectorAllow, spec.sel) {
		return false
	}
	own := c.sendPtr1Sel(ref, c.selMethodForSelector, spec.sel)
	if (spec.viewIMP != 0 && own == spec.viewIMP) || (spec.elemIMP != 0 && own == spec.elemIMP) {
		return false
	}
	return true
}

// actions names what ref can do. Controls of AppKit name it themselves, and for those of NSGo macOS goes by their methods.
func actions(c *objcCache, ref objc.ID, caps classCaps) []string {
	list := c.sendID0(ref, c.selAccessibilityActionNames)
	if isClass(c, list, c.clsNSArray) {
		if count := c.sendUint0(list, c.selCount); count > 0 {
			out := make([]string, count)
			for i := range count {
				out[i] = goString(c, c.sendID1Uint(list, c.selObjectAtIndex, i))
			}
			return out
		}
	}
	var out []string
	if caps.isNSObject {
		mask := caps.actionMask
		if mask == 0 {
			return nil
		}
		for i, spec := range c.actions {
			if mask&(1<<uint(i)) != 0 && c.sendBool1Sel(ref, c.selIsAccessibilitySelectorAllow, spec.sel) {
				out = append(out, spec.axName)
			}
		}
		return out
	}
	for _, spec := range c.actions {
		if offers(c, ref, spec) {
			out = append(out, spec.axName)
		}
	}
	return out
}

// identifier asks ref itself, because its attribute names leave the identifier out. A cell has that of its control.
func identifier(c *objcCache, capsCache map[objc.Class]classCaps, ref objc.ID, caps classCaps) string {
	if answersCap(c, ref, caps, selBitIdentifier, c.selAccessibilityIdentifier) {
		if own := goString(c, c.sendID0(ref, c.selAccessibilityIdentifier)); own != "" {
			return own
		}
	}
	if !answersCap(c, ref, caps, selBitControlView, c.selControlView) {
		return ""
	}
	cv := c.sendID0(ref, c.selControlView)
	if cv == 0 {
		return ""
	}
	cvCaps := lookupClassCaps(c, capsCache, cv)
	if !answersCap(c, cv, cvCaps, selBitIdentifier, c.selAccessibilityIdentifier) {
		return ""
	}
	return goString(c, c.sendID0(cv, c.selAccessibilityIdentifier))
}
