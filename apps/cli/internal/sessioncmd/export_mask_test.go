//go:build !js

package sessioncmd

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The export looks at the fields of a row one by one to see whether it holds a key. A field that is added to a row and not to that list would leave Kaji with its keys.
func TestExportMasksAKeyInEveryField(t *testing.T) {
	const key = "ghp_1234567890abcdefghijklmnopqrstuvwxyz1234"
	fields := 0
	// put writes the key into each text that v can hold, one at a time, and calls check with it in place.
	var put func(path string, v reflect.Value, depth int, check func(path string))
	put = func(path string, v reflect.Value, depth int, check func(path string)) {
		if depth > 6 {
			return
		}
		was := reflect.New(v.Type()).Elem()
		was.Set(v)
		defer v.Set(was)
		switch v.Kind() {
		case reflect.String:
			v.SetString("token " + key)
			check(path)
		case reflect.Interface:
			v.Set(reflect.ValueOf("token " + key))
			check(path)
		case reflect.Pointer:
			v.Set(reflect.New(v.Type().Elem()))
			put(path, v.Elem(), depth+1, check)
		case reflect.Slice:
			if v.Type().Elem().Kind() == reflect.Uint8 {
				return
			}
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
			put(path+"[]", v.Index(0), depth+1, check)
		case reflect.Map:
			elem := reflect.New(v.Type().Elem()).Elem()
			name := reflect.New(v.Type().Key()).Elem()
			name.SetString("name")
			put(path+"{}", elem, depth+1, func(path string) {
				v.Set(reflect.MakeMap(v.Type()))
				v.SetMapIndex(name, elem)
				check(path)
			})
		case reflect.Struct:
			for i := range v.NumField() {
				if f := v.Type().Field(i); f.IsExported() && f.Tag.Get("json") != "-" {
					put(path+"."+f.Name, v.Field(i), depth+1, check)
				}
			}
		}
	}
	var conv protocol.ExportedConversation
	check := func(path string) {
		plain, err := json.Marshal(conv)
		if err != nil || !strings.Contains(string(plain), key) {
			return // the field does not leave Kaji, or not as text
		}
		fields++
		got, err := maskExportedConversation(conv)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			return
		}
		if out, err := json.Marshal(got); err != nil || strings.Contains(string(out), key) {
			t.Errorf("a key in %s is exported, %v", path, err)
		}
	}
	put("Session", reflect.ValueOf(&conv.Session).Elem(), 0, check)
	conv.Session = protocol.SessionSnapshot{}
	conv.Rows = make([]protocol.TimelineRow, 1)
	put("Row", reflect.ValueOf(&conv.Rows[0]).Elem(), 0, check)
	t.Logf("%d fields hold text", fields)
	if fields < 100 {
		t.Errorf("only %d fields were looked at", fields)
	}
}
