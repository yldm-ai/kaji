package protocol

import (
	"bytes"
	"sync"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
)

var (
	protoJSONMarshalOpts   = jsonv1.DefaultOptionsV1()
	protoJSONUnmarshalOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsonv1.ReportErrorsWithLegacySemantics(false),
	)
)

type pooledProtoJSONBuf struct {
	buf bytes.Buffer
	enc *jsontext.Encoder
}

var protoJSONEncPool = sync.Pool{
	New: func() any {
		p := &pooledProtoJSONBuf{}
		p.buf.Grow(512)
		p.enc = jsontext.NewEncoder(&p.buf, protoJSONMarshalOpts)
		return p
	},
}

func encodeProtoJSONPooled(v any) (*pooledProtoJSONBuf, []byte, error) {
	p := protoJSONEncPool.Get().(*pooledProtoJSONBuf)
	p.buf.Reset()
	p.enc.Reset(&p.buf, protoJSONMarshalOpts)
	if err := jsonv2.MarshalEncode(p.enc, v); err != nil {
		putProtoJSONBuf(p)
		return nil, nil, err
	}
	raw := p.buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	return p, raw, nil
}

func putProtoJSONBuf(p *pooledProtoJSONBuf) {
	if p == nil {
		return
	}
	if p.buf.Cap() > 256*1024 {
		return
	}
	p.buf.Reset()
	protoJSONEncPool.Put(p)
}

func firstNonSpaceByte(b []byte) byte {
	for _, c := range b {
		if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
			return c
		}
	}
	return 0
}
