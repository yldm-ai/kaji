package screens

import (
	"reflect"
	"testing"
	"time"

	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	everyField(t, EqualWorkspace)
	everyField(t, EqualSessionSnapshot)
	everyField(t, EqualBoardCard)
	everyField(t, EqualBot)
	everyField(t, EqualBotGroup)
	everyField(t, EqualBotItem)
	everyField(t, EqualBotGroupMessage)
	everyField(t, EqualBotSuggestion)
	everyField(t, EqualBotConnector)
	everyField(t, EqualBotAccessRule)
	everyField(t, EqualTimelineRow)
	everyField(t, EqualSlotCard)
	everyField(t, EqualControlRow)
	everyField(t, equalUsageSnapshot)
	everyField(t, companydata.EqualProject)
	everyField(t, companydata.EqualHomeProject)
	everyField(t, companydata.EqualHomeDispatch)
}

func everyField[T any](t *testing.T, equal func(a, b T) bool) {
	t.Helper()
	typ := reflect.TypeFor[T]()
	for _, path := range fieldPaths(typ, nil, map[reflect.Type]bool{}) {
		var a, b T
		setField(reflect.ValueOf(&a).Elem(), path, false)
		setField(reflect.ValueOf(&b).Elem(), path, true)
		if equal(a, b) {
			name := typ.String()
			for at, i := typ, 0; i < len(path); i++ {
				for at.Kind() == reflect.Pointer || at.Kind() == reflect.Slice {
					at = at.Elem()
				}
				name += "." + at.Field(path[i]).Name
				at = at.Field(path[i]).Type
			}
			t.Errorf("a changed %s compares equal", name)
		}
	}
}

func fieldPaths(typ reflect.Type, at []int, seen map[reflect.Type]bool) [][]int {
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct || typ == reflect.TypeFor[time.Time]() || seen[typ] {
		return [][]int{at}
	}
	seen[typ] = true
	defer delete(seen, typ)
	var out [][]int
	for i := range typ.NumField() {
		if typ.Field(i).IsExported() {
			out = append(out, fieldPaths(typ.Field(i).Type, append(at[:len(at):len(at)], i), seen)...)
		}
	}
	return out
}

// setField makes everything that leads to the field, and gives it a value when changed.
func setField(v reflect.Value, path []int, changed bool) {
	switch v.Kind() {
	case reflect.Pointer:
		if len(path) == 0 && !changed {
			return
		}
		v.Set(reflect.New(v.Type().Elem()))
		setField(v.Elem(), path, changed)
		return
	case reflect.Slice:
		if len(path) == 0 && !changed {
			return
		}
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		setField(v.Index(0), path, changed)
		return
	}
	if len(path) > 0 {
		setField(v.Field(path[0]), path[1:], changed)
		return
	}
	if !changed {
		return
	}
	if v.Type() == reflect.TypeFor[time.Time]() {
		v.Set(reflect.ValueOf(time.Unix(1000, 0)))
		return
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1)
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		m.SetMapIndex(reflect.Zero(v.Type().Key()), reflect.Zero(v.Type().Elem()))
		v.Set(m)
	case reflect.Interface:
		v.Set(reflect.ValueOf("x"))
	}
}
