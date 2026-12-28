// Package fieldcheck finds the fields that a hand-written comparison leaves out.
package fieldcheck

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// EveryField fails t for each field of T, at any depth, whose change equal does not see. A row that compares equal although a field changed keeps showing the old value. except names the fields left out on purpose, such as "Session.Epoch", with everything in them.
func EveryField[T any](t *testing.T, equal func(a, b T) bool, except ...string) {
	t.Helper()
	typ := reflect.TypeFor[T]()
	left := map[string]bool{}
	for name, seen := range changes(equal) {
		if seen {
			continue
		}
		if i := slices.IndexFunc(except, func(e string) bool { return name == e || strings.HasPrefix(name, e+".") }); i >= 0 {
			left[except[i]] = true
			continue
		}
		t.Errorf("a changed %s of %s compares equal", name, typ)
	}
	for _, e := range except {
		if !left[e] {
			t.Errorf("%s of %s is an exception, but its change is seen", e, typ)
		}
	}
}

// OnlyFields is for a row that shows a small part of T: equal sees a change of each of fields, and of no other.
func OnlyFields[T any](t *testing.T, equal func(a, b T) bool, fields ...string) {
	t.Helper()
	all := changes(equal)
	for name, seen := range all {
		if seen != slices.Contains(fields, name) {
			t.Errorf("a changed %s of %s: seen is %v", name, reflect.TypeFor[T](), seen)
		}
	}
	for _, name := range fields {
		if _, ok := all[name]; !ok {
			t.Errorf("%s has no field %s", reflect.TypeFor[T](), name)
		}
	}
}

// changes tells for each field of T, at any depth, whether equal sees a change of it.
func changes[T any](equal func(a, b T) bool) map[string]bool {
	typ := reflect.TypeFor[T]()
	out := map[string]bool{}
	for _, path := range fieldPaths(typ, nil, map[reflect.Type]bool{}) {
		var a, b T
		setField(reflect.ValueOf(&a).Elem(), path, false)
		setField(reflect.ValueOf(&b).Elem(), path, true)
		var name []string
		for at, i := typ, 0; i < len(path); i++ {
			for at.Kind() == reflect.Pointer || at.Kind() == reflect.Slice {
				at = at.Elem()
			}
			name = append(name, at.Field(path[i]).Name)
			at = at.Field(path[i]).Type
		}
		out[strings.Join(name, ".")] = !equal(a, b)
	}
	return out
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
		out = append(out, fieldPaths(typ.Field(i).Type, append(at[:len(at):len(at)], i), seen)...)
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
		f := v.Field(path[0])
		if !f.CanSet() {
			f = reflect.NewAt(f.Type(), f.Addr().UnsafePointer()).Elem()
		}
		setField(f, path[1:], changed)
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
	case reflect.Array:
		setField(v.Index(0), nil, true)
	case reflect.Interface:
		v.Set(reflect.ValueOf("x"))
	case reflect.Func:
		v.Set(reflect.MakeFunc(v.Type(), func([]reflect.Value) []reflect.Value { return nil }))
	}
}
