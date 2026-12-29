//go:build !js

package store

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/internal/fieldtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestFastCodecsKnowEveryField sets one field after another to verify store JSON codec parity with encoding/json on every field.
func TestFastCodecsKnowEveryField(t *testing.T) {
	fieldtest.Each(t, func(t *testing.T, v *protocol.TimelineItem) {
		sameCodec(t, v, encodeStoreTyped[protocol.TimelineItem], decodeStoreTyped[protocol.TimelineItem])
	})
	fieldtest.Each(t, func(t *testing.T, v *protocol.ToolCallDetail) {
		sameCodec(t, &protocol.TimelineItem{Type: protocol.TimelineToolCall, Detail: v}, encodeStoreTyped[protocol.TimelineItem], decodeStoreTyped[protocol.TimelineItem])
	})
	fieldtest.Each(t, func(t *testing.T, v *protocol.Workspace) {
		sameCodec(t, v, encodeStoreTyped[protocol.Workspace], decodeStoreTyped[protocol.Workspace])
	})
	fieldtest.Each(t, func(t *testing.T, v *protocol.SessionSnapshot) {
		sameCodec(t, v, encodeStoreTyped[protocol.SessionSnapshot], decodeStoreTyped[protocol.SessionSnapshot])
	})
}

func encodeStoreTyped[T any](dst []byte, v *T) ([]byte, error) {
	return marshalStoreJSONBuf(dst, v)
}

func decodeStoreTyped[T any](data string, dst *T) error {
	return unmarshalStoreJSONString(data, dst)
}

func sameCodec[T any](t *testing.T, v *T, encode func([]byte, *T) ([]byte, error), decode func(string, *T) error) {
	t.Helper()
	want, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	got, err := encode(nil, v)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("the codec writes %s, encoding/json %s", got, want)
	}
	var wantRead, gotRead T
	if err := json.Unmarshal(want, &wantRead); err != nil {
		t.Fatal(err)
	}
	if err := decode(string(want), &gotRead); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotRead, wantRead) {
		t.Errorf("the codec reads %+v, encoding/json %+v", gotRead, wantRead)
	}
}
