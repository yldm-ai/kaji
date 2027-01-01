//go:build !js

package providers

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/nsgo-dev/nsgo-agio/agent/builtin"
	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// kajiListTimeout bounds how long a turn waits for the service's model list. The turn runs without it.
	kajiListTimeout = 5 * time.Second
	// kajiListFor and kajiNoListFor are how long a list, and a failure to get one, count for the turns of this process.
	kajiListFor   = time.Hour
	kajiNoListFor = 10 * time.Minute
	// kajiPerToken is the highest price that is read as one for a single token. Services give their prices for a token or for a million, without a word on which: no model costs 2,000 USD for a million tokens, and none less than 0.002 USD for a million of its output.
	kajiPerToken = 0.002
)

// kajiListed is what a service's model list tells of a model.
type kajiListed struct {
	id, label string
	// window is the context in tokens, 0 when the list does not say.
	window int64
	// price is nil when the list does not say.
	price *builtin.ModelPricing
	// pictures says whether the model takes pictures, nil when the list does not say.
	pictures *bool
}

// kajiLists are the model lists this process got, by service.
var kajiLists = struct {
	sync.Mutex
	got map[string]kajiList
}{got: map[string]kajiList{}}

type kajiList struct {
	at     time.Time
	models map[string]kajiListed
}

var kajiJSONDeterministicOpts = jsonv1.DefaultOptionsV1()

// key hashes the service identity and credentials so rotated keys are never retained verbatim as map keys in memory.
func (s kajiService) key() string {
	raw, _ := jsonv2.Marshal([]any{s.api, s.baseURL, s.apiKey, s.headers}, kajiJSONDeterministicOpts)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// list asks the service which models it offers, and keeps the answer for listed.
func (s kajiService) list(ctx context.Context) ([]kajiListed, error) {
	models, err := s.fetchList(ctx)
	if err != nil && ctx.Err() == context.Canceled {
		return nil, err
	}
	now := time.Now()
	kept := kajiList{at: now}
	if err == nil {
		kept.models = make(map[string]kajiListed, len(models))
		for _, m := range models {
			kept.models[m.id] = m
		}
	}
	kajiLists.Lock()
	for k, v := range kajiLists.got {
		ttl := kajiListFor
		if v.models == nil {
			ttl = kajiNoListFor
		}
		if now.Sub(v.at) > ttl {
			delete(kajiLists.got, k)
		}
	}
	kajiLists.got[s.key()] = kept
	kajiLists.Unlock()
	return models, err
}

// listed returns what the service's list tells of a model, from the last list if that is not old.
func (s kajiService) listed(ctx context.Context, id string) kajiListed {
	kajiLists.Lock()
	kept, ok := kajiLists.got[s.key()]
	kajiLists.Unlock()
	if ok && (kept.models != nil && time.Since(kept.at) < kajiListFor || time.Since(kept.at) < kajiNoListFor) {
		return kept.models[id]
	}
	ctx, cancel := context.WithTimeout(ctx, kajiListTimeout)
	defer cancel()
	// Without a list the model is only less known.
	models, _ := s.list(ctx)
	for _, m := range models {
		if m.id == id {
			return m
		}
	}
	return kajiListed{}
}

func (s kajiService) fetchList(ctx context.Context) ([]kajiListed, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	base := s.baseURL
	anthropic := s.api == builtin.APIAnthropic
	switch {
	case anthropic && base == "":
		base = builtin.DefaultAnthropicBaseURL + "/v1"
	case anthropic && !strings.HasSuffix(base, "/v1"):
		base += "/v1"
	case base == "":
		base = builtin.DefaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, err
	}
	if anthropic {
		req.URL.RawQuery = "limit=1000"
		req.Header.Set("anthropic-version", "2023-06-01")
		if s.apiKey != "" {
			req.Header.Set("x-api-key", s.apiKey)
		}
	} else if s.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+s.apiKey)
	}
	for name, value := range s.headers {
		req.Header.Set(name, value)
	}
	resp, err := kajiModelListClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// The body may quote the key back, so only the status is reported.
		return nil, fmt.Errorf("list models: the service answered %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, kajiModelListLimit))
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	models, err := parseKajiList(raw)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	return models, nil
}

// parseKajiList reads a model list as OpenAI and Anthropic give it, or a bare array of the same entries.
func parseKajiList(raw []byte) ([]kajiListed, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || !gjson.ValidBytes(trimmed) {
		return nil, errors.New("invalid JSON in model list")
	}
	root := gjson.ParseBytes(trimmed)
	var arr gjson.Result
	switch {
	case trimmed[0] == '[':
		arr = root
	case trimmed[0] == '{':
		data := root.Get("data")
		if !data.Exists() || data.Type == gjson.Null {
			return nil, nil
		}
		if !data.IsArray() {
			return nil, errors.New("model list data field is not an array")
		}
		arr = data
	default:
		return nil, errors.New("model list must be a JSON object or array")
	}

	var out []kajiListed
	var parseErr error
	arr.ForEach(func(_, entry gjson.Result) bool {
		if entry.Type == gjson.Null {
			return true
		}
		if !entry.IsObject() {
			parseErr = errors.New("model list entry is not an object")
			return false
		}
		listed, ok, err := parseKajiModelEntry(entry)
		if err != nil {
			parseErr = err
			return false
		}
		if ok {
			out = append(out, listed)
		}
		return true
	})
	if parseErr != nil {
		return nil, parseErr
	}
	return out, nil
}

func parseKajiInt64(v gjson.Result) (int64, bool) {
	if v.Type != gjson.Number || strings.ContainsAny(v.Raw, ".eE") {
		return 0, false
	}
	return v.Int(), true
}

func parseKajiStringSliceHasImage(v gjson.Result) (hasAny, hasImage, valid bool) {
	if !v.IsArray() {
		return false, false, false
	}
	valid = true
	v.ForEach(func(_, elem gjson.Result) bool {
		if elem.Type == gjson.Null {
			hasAny = true
			return true
		}
		if elem.Type != gjson.String {
			valid = false
			return false
		}
		hasAny = true
		if elem.Str == "image" {
			hasImage = true
		}
		return true
	})
	return hasAny, hasImage, valid
}

func parseKajiModelEntry(entry gjson.Result) (kajiListed, bool, error) {
	var (
		id, displayName    string
		maxInputTokens     int64
		contextLength      int64
		contextWindow      int64
		maxContextLength   int64
		maxModelLen        int64
		metaContextLength  int64
		pricingRes         gjson.Result
		metaPricingRes     gjson.Result
		anthropicSupported *bool
		mistralVision      *bool
		openRouterHasAny   bool
		openRouterHasImage bool
		vercelHasAny       bool
		vercelHasImage     bool
		entryErr           error
	)
	entry.ForEach(func(k, v gjson.Result) bool {
		switch k.Str {
		case "id":
			if v.Type == gjson.String {
				id = v.Str
			} else if v.Type != gjson.Null {
				entryErr = errors.New("model id is not a string")
				return false
			}
		case "display_name":
			if v.Type == gjson.String {
				displayName = v.Str
			} else if v.Type != gjson.Null {
				entryErr = errors.New("model display_name is not a string")
				return false
			}
		case "max_input_tokens":
			if n, ok := parseKajiInt64(v); ok {
				maxInputTokens = n
			}
		case "context_length":
			if n, ok := parseKajiInt64(v); ok {
				contextLength = n
			}
		case "context_window":
			if n, ok := parseKajiInt64(v); ok {
				contextWindow = n
			}
		case "max_context_length":
			if n, ok := parseKajiInt64(v); ok {
				maxContextLength = n
			}
		case "max_model_len":
			if n, ok := parseKajiInt64(v); ok {
				maxModelLen = n
			}
		case "pricing":
			pricingRes = v
		case "metadata":
			if v.IsObject() {
				v.ForEach(func(mk, mv gjson.Result) bool {
					switch mk.Str {
					case "context_length":
						if n, ok := parseKajiInt64(mv); ok {
							metaContextLength = n
						}
					case "pricing":
						metaPricingRes = mv
					}
					return true
				})
			}
		case "capabilities":
			if v.IsObject() {
				v.ForEach(func(ck, cv gjson.Result) bool {
					switch ck.Str {
					case "image_input":
						if cv.IsObject() {
							if sup := cv.Get("supported"); sup.Type == gjson.True || sup.Type == gjson.False {
								b := sup.Bool()
								anthropicSupported = &b
							}
						}
					case "vision":
						if cv.Type == gjson.True || cv.Type == gjson.False {
							b := cv.Bool()
							mistralVision = &b
						}
					}
					return true
				})
			}
		case "architecture":
			if v.IsObject() {
				if in := v.Get("input_modalities"); in.IsArray() {
					if any, img, ok := parseKajiStringSliceHasImage(in); ok && any {
						openRouterHasAny = true
						openRouterHasImage = img
					}
				}
			}
		case "modalities":
			if v.IsObject() {
				if in := v.Get("input"); in.IsArray() {
					if any, img, ok := parseKajiStringSliceHasImage(in); ok && any {
						vercelHasAny = true
						vercelHasImage = img
					}
				}
			}
		}
		return true
	})
	if entryErr != nil {
		return kajiListed{}, false, entryErr
	}
	if id == "" {
		return kajiListed{}, false, nil
	}
	idCopy := strings.Clone(id)
	labelCopy := idCopy
	if displayName != "" {
		labelCopy = strings.Clone(displayName)
	}
	var pictures *bool
	if told := cmp.Or(anthropicSupported, mistralVision); told != nil {
		pictures = told
	} else if openRouterHasAny {
		b := openRouterHasImage
		pictures = &b
	} else if vercelHasAny {
		b := vercelHasImage
		pictures = &b
	}
	window := max(0, cmp.Or(maxInputTokens, contextLength, contextWindow, maxContextLength, maxModelLen, metaContextLength))
	pricing := pricingRes
	if !pricing.Exists() || pricing.Type == gjson.Null {
		pricing = metaPricingRes
	}
	return kajiListed{
		id:       idCopy,
		label:    labelCopy,
		window:   window,
		price:    parseKajiPricing(pricing),
		pictures: pictures,
	}, true, nil
}

const (
	priceUnset uint8 = iota
	priceValid
	priceInvalid
)

type kajiPriceField struct {
	val   float64
	state uint8
}

// kajiPrices are the parsed numeric price fields of a model. A price in JSON is a number or a number in quotes.
type kajiPrices struct {
	prompt     kajiPriceField
	completion kajiPriceField
	input      kajiPriceField
	output     kajiPriceField
	inTok      kajiPriceField
	outTok     kajiPriceField
	cacheRead  kajiPriceField
	cacheWrite kajiPriceField
	cachedIn   kajiPriceField
	cacheTok   kajiPriceField
}

func parseKajiNumValue(v gjson.Result) (f kajiPriceField, badType bool) {
	switch v.Type {
	case gjson.Null:
		return kajiPriceField{}, false
	case gjson.Number:
		return kajiPriceField{val: v.Num, state: priceValid}, false
	case gjson.String:
		if v.Str == "" {
			return kajiPriceField{}, false
		}
		n, err := strconv.ParseFloat(v.Str, 64)
		if err != nil {
			return kajiPriceField{state: priceInvalid}, false
		}
		return kajiPriceField{val: n, state: priceValid}, false
	default:
		return kajiPriceField{}, true
	}
}

func (p *kajiPrices) readField(key string, v gjson.Result) bool {
	var dst *kajiPriceField
	switch key {
	case "prompt":
		dst = &p.prompt
	case "completion":
		dst = &p.completion
	case "input":
		dst = &p.input
	case "output":
		dst = &p.output
	case "input_tokens":
		dst = &p.inTok
	case "output_tokens":
		dst = &p.outTok
	case "input_cache_read":
		dst = &p.cacheRead
	case "input_cache_write":
		dst = &p.cacheWrite
	case "cached_input":
		dst = &p.cachedIn
	case "cache_read_tokens":
		dst = &p.cacheTok
	default:
		return true
	}
	f, bad := parseKajiNumValue(v)
	if bad {
		return false
	}
	if f.state != priceUnset {
		*dst = f
	}
	return true
}

func parseKajiSecondTier(arr gjson.Result) (cost kajiPriceField, minTokens int64, hasSecond bool, valid bool) {
	if arr.Type == gjson.Null {
		return kajiPriceField{}, 0, false, true
	}
	if !arr.IsArray() {
		return kajiPriceField{}, 0, false, false
	}
	idx := 0
	valid = true
	arr.ForEach(func(_, elem gjson.Result) bool {
		if elem.Type == gjson.Null {
			idx++
			return true
		}
		if !elem.IsObject() {
			valid = false
			return false
		}
		if idx == 1 {
			hasSecond = true
			elem.ForEach(func(k, v gjson.Result) bool {
				switch k.Str {
				case "cost":
					f, bad := parseKajiNumValue(v)
					if bad {
						valid = false
						return false
					}
					if f.state != priceUnset {
						cost = f
					}
				case "min":
					if v.Type == gjson.Null {
						return true
					}
					n, ok := parseKajiInt64(v)
					if !ok {
						valid = false
						return false
					}
					minTokens = n
				}
				return true
			})
		}
		idx++
		return valid
	})
	return cost, minTokens, hasSecond, valid
}

// parseKajiPricing reads the prices of a model in a service's list, nil when they do not tell what its tokens cost.
func parseKajiPricing(raw gjson.Result) *builtin.ModelPricing {
	if !raw.IsObject() {
		return nil
	}
	var (
		p            kajiPrices
		tierLong     kajiPrices
		tierAbove    int64
		hasOverride  bool
		overrideLong kajiPrices
		overrideMin  int64
		valid        = true
	)
	raw.ForEach(func(k, v gjson.Result) bool {
		switch k.Str {
		case "overrides":
			if v.Type == gjson.Null {
				return true
			}
			if !v.IsArray() {
				valid = false
				return false
			}
			first := true
			v.ForEach(func(_, elem gjson.Result) bool {
				if !first {
					return true
				}
				first = false
				if elem.Type == gjson.Null {
					hasOverride = true
					return true
				}
				if !elem.IsObject() {
					valid = false
					return false
				}
				hasOverride = true
				elem.ForEach(func(okKey, ov gjson.Result) bool {
					if okKey.Str == "min_prompt_tokens" {
						if ov.Type == gjson.Null {
							return true
						}
						n, ok := parseKajiInt64(ov)
						if !ok {
							valid = false
							return false
						}
						overrideMin = n
						return true
					}
					if !overrideLong.readField(okKey.Str, ov) {
						valid = false
						return false
					}
					return true
				})
				return valid
			})
		case "input_tiers":
			c, m, hs, ok := parseKajiSecondTier(v)
			if !ok {
				valid = false
				return false
			}
			if hs {
				tierLong.input = c
				tierAbove = m
			}
		case "output_tiers":
			c, _, hs, ok := parseKajiSecondTier(v)
			if !ok {
				valid = false
				return false
			}
			if hs {
				tierLong.output = c
			}
		case "input_cache_read_tiers":
			c, _, hs, ok := parseKajiSecondTier(v)
			if !ok {
				valid = false
				return false
			}
			if hs {
				tierLong.cacheRead = c
			}
		case "input_cache_write_tiers":
			c, _, hs, ok := parseKajiSecondTier(v)
			if !ok {
				valid = false
				return false
			}
			if hs {
				tierLong.cacheWrite = c
			}
		default:
			if !p.readField(k.Str, v) {
				valid = false
				return false
			}
		}
		return valid
	})
	if !valid {
		return nil
	}
	in, out, read, write, ok := p.rates()
	if !ok {
		return nil
	}
	price := &builtin.ModelPricing{Input: in, Output: out, CachedRead: read, CacheWrite: write}
	long, above := tierLong, tierAbove
	if hasOverride {
		long, above = overrideLong, overrideMin
	}
	if in, out, read, write, ok := long.rates(); ok && above > 0 {
		price.LongContextThreshold, price.LongInput, price.LongOutput, price.LongCachedRead, price.LongCacheWrite = above, in, out, read, write
	}
	return price
}

func firstPriceField(a, b, c kajiPriceField) kajiPriceField {
	if a.state != priceUnset {
		return a
	}
	if b.state != priceUnset {
		return b
	}
	return c
}

// rates returns the prices in USD for a million tokens. ok is false when input or output has none.
func (p kajiPrices) rates() (in, out, read, write float64, ok bool) {
	inF := firstPriceField(p.prompt, p.input, p.inTok)
	outF := firstPriceField(p.completion, p.output, p.outTok)
	// A router tells -1 for a price that depends on the model it picks.
	if inF.state != priceValid || outF.state != priceValid || inF.val < 0 || outF.val < 0 {
		return 0, 0, 0, 0, false
	}
	in, out = inF.val, outF.val
	// Together lists zeros for a model it does not sell by the token. OpenRouter's free ones really are.
	if in == 0 && out == 0 {
		return 0, 0, 0, 0, p.prompt.state != priceUnset
	}
	scale := 1.0
	if max(in, out) < kajiPerToken {
		scale = 1e6
	}
	if rf := firstPriceField(p.cacheRead, p.cachedIn, p.cacheTok); rf.state == priceValid {
		read = rf.val
	}
	if p.cacheWrite.state == priceValid {
		write = p.cacheWrite.val
	}
	return in * scale, out * scale, cmp.Or(max(0, read), in) * scale, cmp.Or(max(0, write), in) * scale, true
}

// models asks the service which models it offers.
func (s kajiService) models(ctx context.Context) ([]protocol.AgentModelDefinition, error) {
	listed, err := s.list(ctx)
	if err != nil {
		return nil, err
	}
	var out []protocol.AgentModelDefinition
	for _, m := range listed {
		def, _ := (*KajiProvider)(nil).DescribeModel(m.id)
		def.Label, def.IsDefault = m.label, len(out) == 0
		if m.window > 0 {
			def.ContextWindowMaxTokens = int(m.window)
		}
		if m.price != nil {
			def.Price = kajiModelPrice(*m.price)
		}
		def.Pictures = m.pictures
		out = append(out, def)
	}
	return out, nil
}

func kajiModelPrice(p builtin.ModelPricing) *protocol.ModelPrice {
	return &protocol.ModelPrice{Input: p.Input, Output: p.Output, CachedInput: p.CachedRead, CacheWrite: p.CacheWrite}
}

// knownModel completes config with the context and the price of its model, and with whether it takes pictures, when the turn has some: what the user entered comes first, then what the service tells. A price that stays empty the agent looks up in its own catalog, and a model of which nobody knows gets the pictures.
func (p *KajiProvider) knownModel(ctx context.Context, svc kajiService, config *builtin.ModelConfig, ollama ollamaModel, hasPictures bool) {
	own := p.conf.ModelFacts[config.Model]
	if n := int64(own.ContextWindow); n > 0 && (config.ContextWindow == 0 || n < config.ContextWindow) {
		config.ContextWindow = n
	}
	if e := own.Price; e != nil {
		config.Pricing = &builtin.ModelPricing{Input: e.Input, Output: e.Output, CachedRead: cmp.Or(e.CachedInput, e.Input), CacheWrite: cmp.Or(e.CacheWrite, e.Input)}
	}
	if config.Pricing == nil && ollama.free {
		config.Pricing = &builtin.ModelPricing{}
	}
	pictures := cmp.Or(own.Pictures, ollama.pictures)
	defer func() { config.Images = pictures == nil || *pictures }()
	// The list of Ollama tells none of it.
	if config.Pricing != nil && config.ContextWindow > 0 && (pictures != nil || !hasPictures) || ollama.is {
		return
	}
	if spec, ok := builtin.LookupModelSpec("", config.Model); ok && svc.baseURL == "" && spec.ContextWindow > 0 && spec.Pricing != (builtin.ModelPricing{}) {
		// The makers of the models, whose prices the catalog has.
		return
	}
	listed := svc.listed(ctx, config.Model)
	if config.ContextWindow == 0 {
		config.ContextWindow = listed.window
	}
	if config.Pricing == nil {
		config.Pricing = listed.price
	}
	pictures = cmp.Or(pictures, listed.pictures)
}
