//go:build !js

package schedule

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Senders that make the signing secret themselves and sign the time with the body, each in its own way.

// senderSignature is a sender's own way to sign: verify checks a delivery, and sign returns the headers of one with the given id.
type senderSignature struct {
	verify func(secret string, h http.Header, payload []byte, now time.Time) error
	sign   func(secret, id string, payload []byte, ts string) http.Header
}

const (
	stripeSignatureHeader  = "Stripe-Signature"
	slackSignatureHeader   = "X-Slack-Signature"
	slackTimestampHeader   = "X-Slack-Request-Timestamp"
	standardIDHeader       = "Webhook-Id"
	standardTimeHeader     = "Webhook-Timestamp"
	standardSigHeader      = "Webhook-Signature"
	svixIDHeader           = "Svix-Id"
	svixTimeHeader         = "Svix-Timestamp"
	svixSigHeader          = "Svix-Signature"
	standardSecretPrefix   = "whsec_"
	slackVerificationEvent = "url_verification"
	senderTolerance        = 5 * time.Minute
	// maxSenderSignatures bounds the signatures one delivery may carry; a sender that is changing its secret sends two.
	maxSenderSignatures = 8
)

var senderSignatures = map[string]senderSignature{
	protocol.WebhookPresetStripe:   {verify: verifyStripe, sign: signStripe},
	protocol.WebhookPresetSlack:    {verify: verifySlack, sign: signSlack},
	protocol.WebhookPresetStandard: {verify: verifyStandard, sign: signStandard},
}

func init() {
	webhookPresets[protocol.WebhookPresetStripe] = webhookPreset{
		id: protocol.WebhookPresetStripe,
		fields: map[string][]webhookSource{
			fieldEvent:      {fromBody("type")},
			fieldDeliveryID: {fromBody("id")},
			fieldSender:     {fromBody("account")},
		},
	}
	webhookPresets[protocol.WebhookPresetSlack] = webhookPreset{
		id: protocol.WebhookPresetSlack,
		fields: map[string][]webhookSource{
			fieldEvent:      {fromBody("event.type"), fromBody("type")},
			fieldDeliveryID: {fromBody("event_id")},
			fieldSender:     {fromBody("event.user")},
		},
		ping: []string{slackVerificationEvent},
	}
	webhookPresets[protocol.WebhookPresetStandard] = webhookPreset{
		id: protocol.WebhookPresetStandard,
		fields: map[string][]webhookSource{
			fieldEvent:      {fromBody("type"), fromBody("eventType"), fromBody("event")},
			fieldDeliveryID: {fromHeader(standardIDHeader), fromHeader(svixIDHeader)},
		},
	}
}

var (
	stdHMACPoolsMu sync.RWMutex
	stdHMACPools   = make(map[string]*sync.Pool, 8)
)

func standardHMACPoolFor(secret string) (*sync.Pool, error) {
	stdHMACPoolsMu.RLock()
	p := stdHMACPools[secret]
	stdHMACPoolsMu.RUnlock()
	if p != nil {
		return p, nil
	}
	key, err := standardKey(secret)
	if err != nil {
		return nil, err
	}
	np := &sync.Pool{
		New: func() any {
			return &hmacScratch{mac: hmac.New(sha256.New, key)}
		},
	}
	stdHMACPoolsMu.Lock()
	if existing := stdHMACPools[secret]; existing != nil {
		stdHMACPoolsMu.Unlock()
		return existing, nil
	}
	if len(stdHMACPools) >= maxHMACPools {
		clear(stdHMACPools)
	}
	stdHMACPools[secret] = np
	stdHMACPoolsMu.Unlock()
	return np, nil
}

func writeStringToHMAC(sc *hmacScratch, s string) {
	for len(s) > 0 {
		n := copy(sc.strBuf[:], s)
		_, _ = sc.mac.Write(sc.strBuf[:n])
		s = s[n:]
	}
}

func decodeHexSHA256(s string, dst *[sha256.Size]byte) ([]byte, error) {
	if len(s) == sha256.Size*2 {
		var src [sha256.Size * 2]byte
		copy(src[:], s)
		_, err := hex.Decode(dst[:], src[:])
		return dst[:], err
	}
	return hex.DecodeString(s)
}

func decodeBase64SHA256(s string, dst *[sha256.Size + 4]byte) ([]byte, error) {
	if len(s) <= 64 && base64.StdEncoding.DecodedLen(len(s)) <= len(dst) {
		var src [64]byte
		nSrc := copy(src[:], s)
		n, err := base64.StdEncoding.Decode(dst[:], src[:nSrc])
		return dst[:n], err
	}
	return base64.StdEncoding.DecodeString(s)
}

// freshTimestamp checks the signed Unix seconds of a delivery, so a captured one cannot be sent again later.
func freshTimestamp(ts string, now time.Time) error {
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return errWebhookUnsigned
	}
	if math.Abs(now.Sub(time.Unix(sec, 0)).Seconds()) > senderTolerance.Seconds() {
		return errWebhookStale
	}
	return nil
}

// verifyStripe checks "Stripe-Signature: t=<ts>,v1=<hex>[,v1=<hex>]" over "<ts>.<body>".
func verifyStripe(secret string, h http.Header, payload []byte, now time.Time) error {
	var ts string
	var sigs [maxSenderSignatures]string
	nSigs := 0
	hdr := headerGetCanonical(h, stripeSignatureHeader)
	for rest := hdr; rest != ""; {
		var part string
		part, rest, _ = strings.Cut(rest, ",")
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch {
		case k == "t":
			ts = v
		case k == "v1" && nSigs < maxSenderSignatures:
			sigs[nSigs] = v
			nSigs++
		}
	}
	if ts == "" || nSigs == 0 {
		return errWebhookUnsigned
	}
	pool := hmacPoolFor(secret)
	sc := pool.Get().(*hmacScratch)
	sc.mac.Reset()
	writeStringToHMAC(sc, ts)
	sc.tsBuf[0] = '.'
	_, _ = sc.mac.Write(sc.tsBuf[:1])
	_, _ = sc.mac.Write(payload)
	want := sc.mac.Sum(sc.sum[:0])
	matched := false
	for i := range nSigs {
		if got, err := decodeHexSHA256(sigs[i], &sc.want); err == nil && hmac.Equal(got, want) {
			matched = true
			break
		}
	}
	pool.Put(sc)
	if matched {
		return freshTimestamp(ts, now)
	}
	return errWebhookBadSignature
}

func signStripe(secret, _ string, payload []byte, ts string) http.Header {
	pool := hmacPoolFor(secret)
	sc := pool.Get().(*hmacScratch)
	sc.mac.Reset()
	writeStringToHMAC(sc, ts)
	sc.tsBuf[0] = '.'
	_, _ = sc.mac.Write(sc.tsBuf[:1])
	_, _ = sc.mac.Write(payload)
	digest := sc.mac.Sum(sc.sum[:0])
	hex.Encode(sc.gotBuf[:], digest)
	val := "t=" + ts + ",v1=" + string(sc.gotBuf[:])
	pool.Put(sc)
	h := http.Header{}
	h.Set(stripeSignatureHeader, val)
	return h
}

// verifySlack checks "X-Slack-Signature: v0=<hex>" over "v0:<ts>:<body>".
func verifySlack(secret string, h http.Header, payload []byte, now time.Time) error {
	ts := headerGetCanonical(h, slackTimestampHeader)
	sig, ok := strings.CutPrefix(headerGetCanonical(h, slackSignatureHeader), "v0=")
	if ts == "" || !ok {
		return errWebhookUnsigned
	}
	pool := hmacPoolFor(secret)
	sc := pool.Get().(*hmacScratch)
	sc.mac.Reset()
	sc.tsBuf[0], sc.tsBuf[1], sc.tsBuf[2] = 'v', '0', ':'
	_, _ = sc.mac.Write(sc.tsBuf[:3])
	writeStringToHMAC(sc, ts)
	sc.tsBuf[0] = ':'
	_, _ = sc.mac.Write(sc.tsBuf[:1])
	_, _ = sc.mac.Write(payload)
	want := sc.mac.Sum(sc.sum[:0])
	got, err := decodeHexSHA256(sig, &sc.want)
	matched := err == nil && hmac.Equal(got, want)
	pool.Put(sc)
	if !matched {
		return errWebhookBadSignature
	}
	return freshTimestamp(ts, now)
}

func signSlack(secret, _ string, payload []byte, ts string) http.Header {
	pool := hmacPoolFor(secret)
	sc := pool.Get().(*hmacScratch)
	sc.mac.Reset()
	sc.tsBuf[0], sc.tsBuf[1], sc.tsBuf[2] = 'v', '0', ':'
	_, _ = sc.mac.Write(sc.tsBuf[:3])
	writeStringToHMAC(sc, ts)
	sc.tsBuf[0] = ':'
	_, _ = sc.mac.Write(sc.tsBuf[:1])
	_, _ = sc.mac.Write(payload)
	digest := sc.mac.Sum(sc.sum[:0])
	var out [3 + sha256.Size*2]byte
	out[0], out[1], out[2] = 'v', '0', '='
	hex.Encode(out[3:], digest)
	pool.Put(sc)
	h := http.Header{}
	h.Set(slackTimestampHeader, ts)
	h.Set(slackSignatureHeader, string(out[:]))
	return h
}

// standardKey is the key inside a "whsec_<base64>" secret.
func standardKey(secret string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, standardSecretPrefix))
}

// verifyStandard checks "Webhook-Signature: v1,<base64>[ v1,<base64>]" over "<id>.<ts>.<body>"; Svix sends the same under its own header names.
func verifyStandard(secret string, h http.Header, payload []byte, now time.Time) error {
	id, ts, sigs := headerGetCanonical(h, standardIDHeader), headerGetCanonical(h, standardTimeHeader), headerGetCanonical(h, standardSigHeader)
	if sigs == "" {
		id, ts, sigs = headerGetCanonical(h, svixIDHeader), headerGetCanonical(h, svixTimeHeader), headerGetCanonical(h, svixSigHeader)
	}
	if id == "" || ts == "" || sigs == "" {
		return errWebhookUnsigned
	}
	pool, err := standardHMACPoolFor(secret)
	if err != nil {
		return errWebhookBadSignature
	}
	sc := pool.Get().(*hmacScratch)
	sc.mac.Reset()
	writeStringToHMAC(sc, id)
	sc.tsBuf[0] = '.'
	_, _ = sc.mac.Write(sc.tsBuf[:1])
	writeStringToHMAC(sc, ts)
	_, _ = sc.mac.Write(sc.tsBuf[:1])
	_, _ = sc.mac.Write(payload)
	want := sc.mac.Sum(sc.sum[:0])

	var decBuf [sha256.Size + 4]byte
	matched := false
	seen := 0
	for i := 0; i < len(sigs) && seen < maxSenderSignatures; {
		for i < len(sigs) && (sigs[i] == ' ' || sigs[i] == '\t' || sigs[i] == '\n' || sigs[i] == '\r') {
			i++
		}
		if i >= len(sigs) {
			break
		}
		start := i
		for i < len(sigs) && sigs[i] != ' ' && sigs[i] != '\t' && sigs[i] != '\n' && sigs[i] != '\r' {
			i++
		}
		seen++
		v, ok := strings.CutPrefix(sigs[start:i], "v1,")
		if !ok {
			continue
		}
		if got, err := decodeBase64SHA256(v, &decBuf); err == nil && hmac.Equal(got, want) {
			matched = true
			break
		}
	}
	pool.Put(sc)
	if matched {
		return freshTimestamp(ts, now)
	}
	return errWebhookBadSignature
}

func signStandard(secret, id string, payload []byte, ts string) http.Header {
	pool, err := standardHMACPoolFor(secret)
	var digest []byte
	var sum [sha256.Size]byte
	if err == nil {
		sc := pool.Get().(*hmacScratch)
		sc.mac.Reset()
		writeStringToHMAC(sc, id)
		sc.tsBuf[0] = '.'
		_, _ = sc.mac.Write(sc.tsBuf[:1])
		writeStringToHMAC(sc, ts)
		_, _ = sc.mac.Write(sc.tsBuf[:1])
		_, _ = sc.mac.Write(payload)
		copy(sum[:], sc.mac.Sum(sc.sum[:0]))
		pool.Put(sc)
		digest = sum[:]
	} else {
		mac := hmac.New(sha256.New, nil)
		_, _ = io.WriteString(mac, id)
		mac.Write([]byte{'.'})
		_, _ = io.WriteString(mac, ts)
		mac.Write([]byte{'.'})
		mac.Write(payload)
		digest = mac.Sum(sum[:0])
	}
	var out [3 + 44]byte
	out[0], out[1], out[2] = 'v', '1', ','
	base64.StdEncoding.Encode(out[3:], digest)
	h := http.Header{}
	h.Set(standardIDHeader, id)
	h.Set(standardTimeHeader, ts)
	h.Set(standardSigHeader, string(out[:]))
	return h
}

// CheckSenderSecret validates the secret a user copied from a sender's settings.
func CheckSenderSecret(preset, secret string) error {
	switch {
	case !protocol.WebhookSenderSecret(preset):
		return errors.New("this endpoint makes its own secret; rotate it to get a new one")
	case secret == "" || len(secret) > 512 || strings.ContainsAny(secret, " \t\r\n"):
		return errors.New("that is not a signing secret")
	}
	if preset == protocol.WebhookPresetStandard {
		if key, err := standardKey(secret); err != nil || len(key) == 0 {
			return errors.New("a Standard Webhooks secret is whsec_ and base64")
		}
	}
	return nil
}

// WebhookRefusal names why VerifyWebhook refused a delivery (protocol.WebhookRefused*).
func WebhookRefusal(err error) string {
	switch {
	case errors.Is(err, errWebhookStale):
		return protocol.WebhookRefusedStale
	case errors.Is(err, errWebhookBadSignature):
		return protocol.WebhookRefusedSignature
	}
	return protocol.WebhookRefusedUnsigned
}

// WebhookChallenge returns the value Slack wants back when it checks a new request URL, and "" for every other delivery.
func WebhookChallenge(preset string, ev protocol.ScheduleRunTrigger, payload []byte) string {
	if preset != protocol.WebhookPresetSlack || ev.Event != slackVerificationEvent {
		return ""
	}
	if !gjson.ValidBytes(payload) {
		return ""
	}
	return gjson.GetBytes(payload, "challenge").Str
}

// defaultTestEvents are the events a test delivery names when the trigger accepts every event.
var defaultTestEvents = map[string]string{
	protocol.WebhookPresetGitHub:      "push",
	protocol.WebhookPresetGitLabToken: "push",
	protocol.WebhookPresetStripe:      "payment_intent.succeeded",
	protocol.WebhookPresetSlack:       "app_mention",
}

// WebhookTestEvent is the event of a test delivery: the first one the trigger accepts, else a usual one of the sender.
func WebhookTestEvent(preset string, filters []string) string {
	if len(filters) > 0 {
		return filters[0]
	}
	if e := defaultTestEvents[preset]; e != "" {
		return e
	}
	return "test"
}

// NewTestDeliveryID returns a random id for one test delivery.
func NewTestDeliveryID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return "test-" + hex.EncodeToString(b[:])
}

// WebhookTestDelivery builds the headers and body of a delivery of event with the given id, signed as preset's sender signs.
func WebhookTestDelivery(preset, secret, event, id string, now time.Time) (http.Header, []byte) {
	name, action := event, ""
	if preset == protocol.WebhookPresetGitHub || preset == protocol.WebhookPresetGitLabToken {
		name, action, _ = strings.Cut(event, ".")
	}
	var doc map[string]any
	extra := http.Header{}
	switch preset {
	case protocol.WebhookPresetGitHub:
		doc = map[string]any{"action": action}
		extra.Set("X-GitHub-Event", name)
		extra.Set("X-GitHub-Delivery", id)
	case protocol.WebhookPresetGitLabToken:
		doc = map[string]any{"object_kind": name, "object_attributes": map[string]any{"action": action}}
		extra.Set("X-Gitlab-Event-UUID", id)
	case protocol.WebhookPresetSlack:
		doc = map[string]any{"type": "event_callback", "event_id": id, "event": map[string]any{"type": name}}
	case protocol.WebhookPresetGenericHMAC:
		doc = map[string]any{"event": name}
		extra.Set("X-Webhook-Event", name)
		extra.Set("X-Webhook-Id", id)
	default:
		doc = map[string]any{"id": id, "type": name}
	}
	payload, err := jsonv2.Marshal(doc, jsonv1.DefaultOptionsV1())
	if err != nil {
		panic(err)
	}
	ts := strconv.FormatInt(now.Unix(), 10)
	h := http.Header{}
	if s, ok := senderSignatures[preset]; ok {
		h = s.sign(secret, id, payload, ts)
	} else {
		header, value := SignWebhook(preset, secret, payload, now.Unix())
		h.Set(header, value)
		if t := WebhookTimestampHeader(preset); t != "" {
			h.Set(t, ts)
		}
	}
	for k, v := range extra {
		h[k] = v
	}
	h.Set("Content-Type", "application/json")
	return h, payload
}
