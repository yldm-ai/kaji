package relay

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SecurityMode identifies whether a secure channel uses Noise NK or legacy NaCl box.
type SecurityMode string

const (
	SecurityModeNoiseNK SecurityMode = "noise_nk"
	SecurityModeLegacy  SecurityMode = "legacy_box"
)

// FrameKind preserves whether the application payload was text (JSON) or binary (terminal/file).
type FrameKind uint8

const (
	FrameText   FrameKind = 0x01
	FrameBinary FrameKind = 0x02
)

// SecureChannel encrypts and decrypts frames over an untrusted relay transport.
type SecureChannel struct {
	Mode       SecurityMode
	sendCipher *CipherState
	recvCipher *CipherState
	boxKey     [KeyLength]byte
}

// NewNoiseSecureChannel wraps split Noise NK transport ciphers.
func NewNoiseSecureChannel(send, recv *CipherState) *SecureChannel {
	return &SecureChannel{
		Mode:       SecurityModeNoiseNK,
		sendCipher: send,
		recvCipher: recv,
	}
}

// NewLegacyBoxChannel wraps a precomputed NaCl box shared key.
func NewLegacyBoxChannel(sharedKey [KeyLength]byte) *SecureChannel {
	return &SecureChannel{
		Mode:   SecurityModeLegacy,
		boxKey: sharedKey,
	}
}

var sealScratchPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 4096)
		return &b
	},
}

// Seal encrypts an application frame while preserving its FrameKind.
// Noise NK prefixes a 1-byte kind tag inside the AEAD plaintext and encrypts in-place.
func (sc *SecureChannel) Seal(kind FrameKind, plaintext []byte) ([]byte, error) {
	need := 1 + len(plaintext)
	if sc.Mode == SecurityModeNoiseNK {
		out := make([]byte, need, need+NoiseTagBytes)
		out[0] = byte(kind)
		copy(out[1:], plaintext)
		return sc.sendCipher.encryptTo(out[:0], nil, out)
	}
	bp := sealScratchPool.Get().(*[]byte)
	tagged := *bp
	if cap(tagged) < need {
		tagged = make([]byte, need)
	} else {
		tagged = tagged[:need]
	}
	tagged[0] = byte(kind)
	copy(tagged[1:], plaintext)
	out, err := EncryptBox(sc.boxKey, tagged)
	if cap(tagged) <= MaxRecordChunkSize+64 {
		*bp = tagged
		sealScratchPool.Put(bp)
	}
	return out, err
}

// sealRecordInPlace builds [kind(1)][flags(1)][total(4)][chunk] in buf and encrypts in-place for Noise NK.
// Caller must serialize writes to sc (e.g. SecureTransport.writeMu).
func (sc *SecureChannel) sealRecordInPlace(buf []byte, kind FrameKind, flags byte, total uint32, chunk []byte) (sealed, nextBuf []byte, err error) {
	plainLen := 6 + len(chunk)
	needCap := plainLen + NoiseTagBytes
	if cap(buf) < needCap {
		buf = make([]byte, plainLen, needCap)
	} else {
		buf = buf[:plainLen]
	}
	buf[0] = byte(kind)
	buf[1] = flags
	binary.BigEndian.PutUint32(buf[2:6], total)
	copy(buf[6:], chunk)

	if sc.Mode == SecurityModeNoiseNK {
		sealed, err = sc.sendCipher.encryptToUnlocked(buf[:0], nil, buf)
		return sealed, sealed, err
	}
	sealed, err = EncryptBox(sc.boxKey, buf)
	return sealed, buf, err
}

// Open authenticates and decrypts a sealed frame, returning its original FrameKind and payload.
func (sc *SecureChannel) Open(sealed []byte) (FrameKind, []byte, error) {
	kind, payload, _, err := sc.openTo(nil, sealed)
	return kind, payload, err
}

func (sc *SecureChannel) openTo(dst, sealed []byte) (FrameKind, []byte, []byte, error) {
	var tagged []byte
	var err error
	if sc.Mode == SecurityModeNoiseNK {
		tagged, err = sc.recvCipher.decryptTo(dst[:0], nil, sealed)
	} else {
		tagged, err = DecryptBox(sc.boxKey, sealed)
	}
	if err != nil {
		return 0, nil, tagged, err
	}
	if len(tagged) < 1 {
		return 0, nil, tagged, errors.New("empty decrypted relay record")
	}
	kind := FrameKind(tagged[0])
	if kind != FrameText && kind != FrameBinary {
		return 0, nil, tagged, fmt.Errorf("unknown frame kind 0x%02x", tagged[0])
	}
	return kind, tagged[1:], tagged, nil
}

// openInPlace decrypts sealed in-place (for Noise NK) without taking recvCipher.mu.
// Caller must serialize reads on sc (e.g. SecureTransport.readMu).
func (sc *SecureChannel) openInPlace(sealed []byte) (FrameKind, []byte, error) {
	var tagged []byte
	var err error
	if sc.Mode == SecurityModeNoiseNK {
		tagged, err = sc.recvCipher.decryptToUnlocked(sealed[:0], nil, sealed)
	} else {
		tagged, err = DecryptBox(sc.boxKey, sealed)
	}
	if err != nil {
		return 0, nil, err
	}
	if len(tagged) < 1 {
		return 0, nil, errors.New("empty decrypted relay record")
	}
	kind := FrameKind(tagged[0])
	if kind != FrameText && kind != FrameBinary {
		return 0, nil, fmt.Errorf("unknown frame kind 0x%02x", tagged[0])
	}
	return kind, tagged[1:], nil
}

var (
	daemonPubKeyB64Bytes   = []byte("daemonPublicKeyB64")
	relayJSONMarshalOpts   = jsonv1.DefaultOptionsV1()
	relayJSONUnmarshalOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsonv1.ReportErrorsWithLegacySemantics(false),
	)
)

type pooledRelayJSONEnc struct {
	buf bytes.Buffer
	enc *jsontext.Encoder
}

var relayJSONEncPool = sync.Pool{
	New: func() any {
		p := &pooledRelayJSONEnc{}
		p.buf.Grow(512)
		p.enc = jsontext.NewEncoder(&p.buf, relayJSONMarshalOpts)
		return p
	},
}

// EncodePairingURL encodes a PairingOffer into a kaji://pair?... link suitable for QR codes.
func EncodePairingURL(offer protocol.PairingOffer) (string, error) {
	if offer.Version == 0 {
		offer.Version = 1
	}
	p := relayJSONEncPool.Get().(*pooledRelayJSONEnc)
	p.buf.Reset()
	p.enc.Reset(&p.buf, relayJSONMarshalOpts)
	if err := jsonv2.MarshalEncode(p.enc, &offer); err != nil {
		if p.buf.Cap() <= 64*1024 {
			p.buf.Reset()
			relayJSONEncPool.Put(p)
		}
		return "", err
	}
	raw := p.buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	// RawURLEncoding only emits [A-Za-z0-9_-], which never requires URL query escaping.
	const prefix = "kaji://pair?offer="
	n := base64.RawURLEncoding.EncodedLen(len(raw))
	var sb strings.Builder
	sb.Grow(len(prefix) + n)
	sb.WriteString(prefix)
	var stack [1024]byte
	if n <= len(stack) {
		base64.RawURLEncoding.Encode(stack[:n], raw)
		sb.Write(stack[:n])
	} else {
		dst := make([]byte, n)
		base64.RawURLEncoding.Encode(dst, raw)
		sb.Write(dst)
	}
	if p.buf.Cap() <= 64*1024 {
		p.buf.Reset()
		relayJSONEncPool.Put(p)
	}
	return sb.String(), nil
}

// DecodePairingURL parses a kaji://pair?... or paseo://pair?... pairing link or raw JSON offer.
func DecodePairingURL(input string) (protocol.PairingOffer, error) {
	input = strings.TrimSpace(input)
	if strings.HasPrefix(input, "{") {
		var offer protocol.PairingOffer
		if err := jsonv2.Unmarshal([]byte(input), &offer, relayJSONUnmarshalOpts); err != nil {
			return protocol.PairingOffer{}, err
		}
		if offer.DaemonPublicKey == "" && offer.DirectURL == "" {
			return protocol.PairingOffer{}, errors.New("pairing offer missing endpoint and public key")
		}
		return offer, nil
	}
	u, err := url.Parse(input)
	if err != nil {
		return protocol.PairingOffer{}, fmt.Errorf("parse pairing URL: %w", err)
	}
	if u.Scheme != "kaji" && u.Scheme != "paseo" && u.Scheme != "https" {
		return protocol.PairingOffer{}, fmt.Errorf("unsupported pairing scheme %q", u.Scheme)
	}
	encoded := u.Query().Get("offer")
	if encoded == "" && strings.HasPrefix(u.Fragment, "offer=") {
		encoded = strings.TrimPrefix(u.Fragment, "offer=")
	}
	if encoded == "" {
		return protocol.PairingOffer{}, errors.New("missing offer query parameter")
	}
	var raw []byte
	var srcStack, decStack [1024]byte
	if len(encoded) <= len(srcStack) && base64.RawURLEncoding.DecodedLen(len(encoded)) <= len(decStack) {
		nSrc := copy(srcStack[:], encoded)
		if n, err := base64.RawURLEncoding.Decode(decStack[:], srcStack[:nSrc]); err == nil {
			raw = decStack[:n]
		}
	}
	if raw == nil {
		raw, err = base64.RawURLEncoding.DecodeString(encoded)
		if err != nil {
			raw, err = base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				return protocol.PairingOffer{}, fmt.Errorf("decode pairing offer: %w", err)
			}
		}
	}
	if !bytes.Contains(raw, daemonPubKeyB64Bytes) {
		var offer protocol.PairingOffer
		if err := jsonv2.Unmarshal(raw, &offer, relayJSONUnmarshalOpts); err != nil {
			return protocol.PairingOffer{}, fmt.Errorf("unmarshal pairing offer: %w", err)
		}
		return offer, nil
	}
	var decoded struct {
		protocol.PairingOffer
		// Also tolerate the Paseo v2 offer field name in a single unmarshal pass.
		DaemonPublicKeyB64 string `json:"daemonPublicKeyB64"`
	}
	if err := jsonv2.Unmarshal(raw, &decoded, relayJSONUnmarshalOpts); err != nil {
		return protocol.PairingOffer{}, fmt.Errorf("unmarshal pairing offer: %w", err)
	}
	if decoded.DaemonPublicKey == "" {
		decoded.DaemonPublicKey = decoded.DaemonPublicKeyB64
	}
	return decoded.PairingOffer, nil
}
