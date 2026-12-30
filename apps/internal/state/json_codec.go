package state

import (
	"strings"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
)

var (
	jsonV1UnmarshalOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsonv1.ReportErrorsWithLegacySemantics(false),
	)
	jsonV1MarshalOpts            = jsonv1.DefaultOptionsV1()
	jsonV1MarshalNoEscapeHTMLOpt = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsontext.EscapeForHTML(false),
	)
	jsonV1MarshalIndentOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsontext.WithIndent("  "),
	)
)

func unmarshalJSON(data []byte, out any) error {
	return jsonv2.Unmarshal(data, out, jsonV1UnmarshalOpts)
}

func unmarshalJSONString(raw string, out any) error {
	return jsonv2.UnmarshalRead(strings.NewReader(raw), out, jsonV1UnmarshalOpts)
}

func marshalJSON(v any) ([]byte, error) {
	return jsonv2.Marshal(v, jsonV1MarshalOpts)
}

func marshalJSONNoEscapeHTML(v any) ([]byte, error) {
	return jsonv2.Marshal(v, jsonV1MarshalNoEscapeHTMLOpt)
}

func marshalIndentJSON(v any) ([]byte, error) {
	return jsonv2.Marshal(v, jsonV1MarshalIndentOpts)
}

func decodeFirstJSON(raw string, out any) error {
	dec := jsontext.NewDecoder(strings.NewReader(raw))
	return jsonv2.UnmarshalDecode(dec, out, jsonV1UnmarshalOpts)
}
