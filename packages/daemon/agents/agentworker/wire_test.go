package agentworker

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
)

// A field of the request that the wire leaves out is silently zero in the worker, where almost every turn runs.
func TestEveryFieldOfARequestReachesTheWorker(t *testing.T) {
	// Text-only turns run in the daemon, and only the daemon asks whether a turn is detachable.
	stays := []string{"TextOnly", "Instructions", "Detachable"}
	for _, field := range reflect.VisibleFields(reflect.TypeFor[providers.TurnRequest]()) {
		switch field.Type.Kind() {
		case reflect.Func, reflect.Chan, reflect.Interface:
			continue // callbacks become log entries
		}
		if slices.Contains(stays, field.Name) {
			continue
		}
		var req providers.TurnRequest
		fill(reflect.ValueOf(&req).Elem().FieldByIndex(field.Index))
		data, err := json.Marshal(requestToWire(req))
		if err != nil {
			t.Fatal(err)
		}
		var wire wireRequest
		if err := json.Unmarshal(data, &wire); err != nil {
			t.Fatal(err)
		}
		if got := reflect.ValueOf(wire.request()).FieldByIndex(field.Index); got.IsZero() {
			t.Errorf("%s does not reach the worker", field.Name)
		}
	}
}

// fill gives v a value that is not zero.
func fill(v reflect.Value) {
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.String:
		v.SetString("x")
	case reflect.Int, reflect.Int64:
		v.SetInt(1)
	case reflect.Float64:
		v.SetFloat(1)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Field(i).CanSet() {
				fill(v.Field(i))
			}
		}
	}
}
