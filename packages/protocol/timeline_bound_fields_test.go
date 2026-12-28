package protocol

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// textFields calls visit with the path of every place in t that can hold text, and with a setter that builds what leads to it inside a value of type t.
func textFields(t reflect.Type, path string, set func(reflect.Value) reflect.Value, seen []reflect.Type, visit func(path string, set func(reflect.Value) reflect.Value)) {
	switch t.Kind() {
	case reflect.String, reflect.Interface:
		visit(path, set)
	case reflect.Pointer:
		textFields(t.Elem(), path, func(v reflect.Value) reflect.Value {
			p := set(v)
			if p.IsNil() {
				p.Set(reflect.New(t.Elem()))
			}
			return p.Elem()
		}, seen, visit)
	case reflect.Slice:
		textFields(t.Elem(), path+"[]", func(v reflect.Value) reflect.Value {
			s := set(v)
			s.Set(reflect.MakeSlice(t, 1, 1))
			return s.Index(0)
		}, seen, visit)
	case reflect.Map:
		visit(path+"{}", set)
	case reflect.Struct:
		for _, s := range seen {
			if s == t {
				return
			}
		}
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() || f.Tag.Get("json") == "-" {
				continue
			}
			textFields(f.Type, path+"."+f.Name, func(v reflect.Value) reflect.Value { return set(v).Field(i) }, append(seen[:len(seen):len(seen)], t), visit)
		}
	}
}

// Every text of a row counts and is cut, so a new field that timeline_bound.go does not know fails here.
func TestBoundTimelineItemCutsEveryText(t *testing.T) {
	text := strings.Repeat("long ", TimelineItemBudget/4)
	fields := 0
	textFields(reflect.TypeFor[TimelineItem](), "", func(v reflect.Value) reflect.Value { return v }, nil, func(path string, set func(reflect.Value) reflect.Value) {
		fields++
		for _, typ := range []TimelineItemType{TimelineToolCall, TimelineNotification} {
			item := TimelineItem{Type: typ}
			switch v := set(reflect.ValueOf(&item).Elem()); v.Kind() {
			case reflect.Map:
				v.Set(reflect.ValueOf(map[string]any{"key": text}))
			case reflect.Interface:
				v.Set(reflect.ValueOf(text))
			default:
				v.SetString(text)
			}
			budget := TimelineItemBudgetFor(item.Type)
			row := TimelineRow{Item: item}
			for how, got := range map[string]TimelineItem{"item": BoundTimelineItem(item), "row": BoundTimelineRowPtr(&row).Item} {
				raw, err := json.Marshal(got)
				if err != nil {
					t.Fatal(path, err)
				}
				if len(raw) > budget {
					t.Errorf("%s%s of a %s keeps %d bytes, over its budget of %d", how, path, typ, len(raw), budget)
				}
			}
		}
	})
	if fields < 80 {
		t.Errorf("only %d places for text were found", fields)
	}
}
