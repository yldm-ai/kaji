//go:build !js

package store

import (
	"bytes"
	"sync"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
)

// storeJSONMarshalOptions preserves exact encoding/json v1 wire and storage
// parity (HTML/JS escaping, deterministic map order, nil slice/map as null,
// legacy omitempty, invalid UTF-8 replacement) while running on
// go-json-experiment/json.
var storeJSONMarshalOptions = jsonv1.DefaultOptionsV1()

// storeJSONUnmarshalOptions preserves encoding/json v1 decode semantics
// (case-insensitive field match, duplicate names, invalid UTF-8 replacement,
// legacy merge/null rules) while skipping the v1 two-pass syntax pre-scan.
var storeJSONUnmarshalOptions = jsonv2.JoinOptions(
	jsonv1.DefaultOptionsV1(),
	jsonv1.ReportErrorsWithLegacySemantics(false),
)

func bytesToString(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return string(b)
}

type pooledJSONBuf struct {
	buf bytes.Buffer
	enc *jsontext.Encoder
}

var genericJSONEncPool = sync.Pool{
	New: func() any {
		p := &pooledJSONBuf{}
		p.buf.Grow(1024)
		p.enc = jsontext.NewEncoder(&p.buf, storeJSONMarshalOptions)
		return p
	},
}

func getPooledJSONBuf() *pooledJSONBuf {
	pb := genericJSONEncPool.Get().(*pooledJSONBuf)
	pb.buf.Reset()
	return pb
}

// encode appends the JSON encoding of v (without a trailing newline) to pb.buf
// and returns the [off, end) byte offsets within pb.buf.Bytes().
func (pb *pooledJSONBuf) encode(v any) (int, int, error) {
	off := pb.buf.Len()
	pb.enc.Reset(&pb.buf, storeJSONMarshalOptions)
	if err := jsonv2.MarshalEncode(pb.enc, v); err != nil {
		return 0, 0, err
	}
	if raw := pb.buf.Bytes(); len(raw) > off && raw[len(raw)-1] == '\n' {
		pb.buf.Truncate(len(raw) - 1)
	}
	return off, pb.buf.Len(), nil
}

// encodePooledJSON marshals v into a pooled bytes.Buffer without a trailing newline.
// Caller must pass a pointer (&x) to avoid interface boxing copies and must call
// putPooledJSON(pb) once the returned slice is no longer used.
func encodePooledJSON(v any) (*pooledJSONBuf, []byte, error) {
	pb := getPooledJSONBuf()
	if _, _, err := pb.encode(v); err != nil {
		putPooledJSON(pb)
		return nil, nil, err
	}
	return pb, pb.buf.Bytes(), nil
}

func putPooledJSON(pb *pooledJSONBuf) {
	if pb == nil {
		return
	}
	if pb.buf.Cap() > 256*1024 {
		return
	}
	pb.buf.Reset()
	genericJSONEncPool.Put(pb)
}

func marshalStoreJSONBuf(dst []byte, v any) ([]byte, error) {
	pb, raw, err := encodePooledJSON(v)
	if err != nil {
		return dst, err
	}
	dst = append(dst, raw...)
	putPooledJSON(pb)
	return dst, nil
}

func marshalStoreJSON(v any) ([]byte, error) {
	return jsonv2.Marshal(v, storeJSONMarshalOptions)
}

func unmarshalStoreJSON(data []byte, dst any) error {
	return jsonv2.Unmarshal(data, dst, storeJSONUnmarshalOptions)
}

func unmarshalStoreJSONLegacy(data []byte, dst any) error {
	return jsonv2.Unmarshal(data, dst, storeJSONMarshalOptions)
}

var storeJSONDecScratchPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 1024)
		return &b
	},
}

func getStoreJSONDecScratch() *[]byte {
	return storeJSONDecScratchPool.Get().(*[]byte)
}

func putStoreJSONDecScratch(bp *[]byte) {
	if bp == nil || cap(*bp) > 256*1024 {
		return
	}
	*bp = (*bp)[:0]
	storeJSONDecScratchPool.Put(bp)
}

func unmarshalStoreJSONStringWith(bp *[]byte, data string, dst any) error {
	buf := append((*bp)[:0], data...)
	*bp = buf
	return jsonv2.Unmarshal(buf, dst, storeJSONUnmarshalOptions)
}

func unmarshalStoreJSONString(data string, dst any) error {
	bp := getStoreJSONDecScratch()
	err := unmarshalStoreJSONStringWith(bp, data, dst)
	putStoreJSONDecScratch(bp)
	return err
}
