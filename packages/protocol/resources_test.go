package protocol

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

// ParseMachineStatus names the fields that it reads, so one that is forgotten there stays unknown on every client.
func TestParseMachineStatusReadsEveryField(t *testing.T) {
	var sent MachineStatus
	want := reflect.ValueOf(&sent).Elem()
	setEveryField(t, want)
	raw, err := json.Marshal(sent)
	if err != nil {
		t.Fatal(err)
	}
	status, err := ParseMachineStatus(raw)
	if err != nil {
		t.Fatal(err)
	}
	got := reflect.ValueOf(status)
	for i := range want.NumField() {
		if !reflect.DeepEqual(got.Field(i).Interface(), want.Field(i).Interface()) {
			t.Errorf("%s of %s is not read", want.Type().Field(i).Name, raw)
		}
	}
}

// setEveryField gives v, and all that it holds, a value that is not zero.
func setEveryField(t *testing.T, v reflect.Value) {
	t.Helper()
	if v.Type() == reflect.TypeFor[time.Time]() {
		v.Set(reflect.ValueOf(time.Date(2026, 12, 30, 9, 0, 0, 5, time.UTC)))
		return
	}
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(7)
	case reflect.Uint64:
		v.SetUint(7)
	case reflect.Float64:
		v.SetFloat(1.25)
	case reflect.String:
		v.SetString("text")
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		setEveryField(t, v.Elem())
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		setEveryField(t, v.Index(0))
	case reflect.Struct:
		for i := range v.NumField() {
			setEveryField(t, v.Field(i))
		}
	default:
		t.Fatalf("this test has no value for a %s", v.Type())
	}
}
