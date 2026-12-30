package client

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The read loop names the fields of a message that it reads, so one that is forgotten there reaches no caller.
func TestReadLoopReadsEveryFieldOfAMessage(t *testing.T) {
	var sent protocol.SessionMessage
	want := reflect.ValueOf(&sent).Elem()
	for i := range want.NumField() {
		switch f := want.Field(i); f.Kind() {
		case reflect.String:
			f.SetString("the " + want.Type().Field(i).Name)
		case reflect.Bool:
			f.SetBool(true)
		case reflect.Slice:
			f.SetBytes([]byte(`{"a":1}`))
		default:
			t.Fatalf("this test has no value for a %s, the type of %s", f.Type(), want.Type().Field(i).Name)
		}
	}
	payload, err := json.Marshal(sent)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	dec := readLoopDecoder{handlers: &EventHandlers{}}
	if err := jsonUnmarshal(raw, &dec); err != nil {
		t.Fatal(err)
	}
	got := reflect.ValueOf(dec.sm)
	for i := range want.NumField() {
		if !reflect.DeepEqual(got.Field(i).Interface(), want.Field(i).Interface()) {
			t.Errorf("%s is read as %v, not %v", want.Type().Field(i).Name, got.Field(i), want.Field(i))
		}
	}
}
