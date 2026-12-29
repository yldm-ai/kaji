package chatview

import (
	"reflect"
	"strings"

	"github.com/nsgo-dev/nsgo/base/textview"
)

var imageType = reflect.TypeFor[textview.Image]()

func containsImgTag(s string) bool {
	for i := 0; i < len(s); {
		rel := strings.IndexByte(s[i:], '<')
		if rel < 0 {
			return false
		}
		at := i + rel
		if at+4 <= len(s) && strings.EqualFold(s[at:at+4], "<img") {
			return true
		}
		i = at + 1
	}
	return false
}

// Images are the images Markdown shows, in its order.
func Images(markdown string) []textview.Image {
	if !strings.Contains(markdown, "![") && !containsImgTag(markdown) {
		return nil
	}
	var out []textview.Image
	// Images stand in any block or inline that holds others, so this follows every one of them rather than naming each kind.
	var walk func(reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Interface, reflect.Pointer:
			if !v.IsNil() {
				walk(v.Elem())
			}
		case reflect.Slice:
			for i := range v.Len() {
				walk(v.Index(i))
			}
		case reflect.Struct:
			if v.Type() == imageType {
				out = append(out, v.Interface().(textview.Image))
				return
			}
			for i := range v.NumField() {
				if v.Type().Field(i).IsExported() {
					walk(v.Field(i))
				}
			}
		}
	}
	walk(reflect.ValueOf(textview.Parse(markdown).Blocks))
	return out
}
