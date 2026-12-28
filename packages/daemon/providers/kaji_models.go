//go:build !js

package providers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-agio/agent/builtin"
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

// key names the service with whom the user is to it, as a list may hold the user's own models and prices.
func (s kajiService) key() string {
	raw, _ := json.Marshal([]any{s.api, s.baseURL, s.apiKey, s.headers})
	return string(raw)
}

// list asks the service which models it offers, and keeps the answer for listed.
func (s kajiService) list(ctx context.Context) ([]kajiListed, error) {
	models, err := s.fetchList(ctx)
	if err != nil && ctx.Err() == context.Canceled {
		return nil, err
	}
	kept := kajiList{at: time.Now()}
	if err == nil {
		kept.models = make(map[string]kajiListed, len(models))
		for _, m := range models {
			kept.models[m.id] = m
		}
	}
	kajiLists.Lock()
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
	var entries []json.RawMessage
	var err error
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		err = json.Unmarshal(raw, &entries)
	} else {
		var list struct {
			Data []json.RawMessage `json:"data"`
		}
		err = json.Unmarshal(raw, &list)
		entries = list.Data
	}
	if err != nil {
		return nil, err
	}
	var out []kajiListed
	for _, entry := range entries {
		var m struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		}
		if err := json.Unmarshal(entry, &m); err != nil {
			return nil, err
		}
		if m.ID == "" {
			continue
		}
		listed := kajiListed{id: m.ID, label: cmp.Or(m.DisplayName, m.ID)}
		listed.describe(entry)
		out = append(out, listed)
	}
	return out, nil
}

// kajiPrices are the names services give the prices of a model. A price is a number or a number in quotes.
type kajiPrices struct {
	Prompt      json.Number `json:"prompt"` // OpenRouter
	Completion  json.Number `json:"completion"`
	Input       json.Number `json:"input"` // Vercel, Together
	Output      json.Number `json:"output"`
	InputTokens json.Number `json:"input_tokens"` // DeepInfra
	OutTokens   json.Number `json:"output_tokens"`
	CacheRead   json.Number `json:"input_cache_read"` // OpenRouter, Vercel
	CacheWrite  json.Number `json:"input_cache_write"`
	CachedInput json.Number `json:"cached_input"`      // Together
	CacheTokens json.Number `json:"cache_read_tokens"` // DeepInfra
}

// describe reads what the entry of a model tells beside its name. Each service has its own words for it, and one that uses them for something else only leaves the model less known.
func (m *kajiListed) describe(entry json.RawMessage) {
	var d struct {
		MaxInputTokens   int64           `json:"max_input_tokens"`   // Anthropic
		ContextLength    int64           `json:"context_length"`     // OpenRouter, Together
		ContextWindow    int64           `json:"context_window"`     // Groq, Vercel
		MaxContextLength int64           `json:"max_context_length"` // Mistral
		MaxModelLen      int64           `json:"max_model_len"`      // vLLM
		Pricing          json.RawMessage `json:"pricing"`
		Metadata         struct {
			ContextLength int64           `json:"context_length"`
			Pricing       json.RawMessage `json:"pricing"`
		} `json:"metadata"` // DeepInfra
	}
	_ = json.Unmarshal(entry, &d)
	m.pictures = kajiListedPictures(entry)
	m.window = max(0, cmp.Or(d.MaxInputTokens, d.ContextLength, d.ContextWindow, d.MaxContextLength, d.MaxModelLen, d.Metadata.ContextLength))
	pricing := d.Pricing
	if len(pricing) == 0 {
		pricing = d.Metadata.Pricing
	}
	m.price = kajiListedPrice(pricing)
}

// kajiListedPictures reads whether a model in a service's list takes pictures, nil when it does not tell.
func kajiListedPictures(entry json.RawMessage) *bool {
	var anthropic struct {
		Capabilities struct {
			ImageInput struct {
				Supported *bool `json:"supported"`
			} `json:"image_input"`
		} `json:"capabilities"`
	}
	var mistral struct {
		Capabilities struct {
			Vision *bool `json:"vision"`
		} `json:"capabilities"`
	}
	var openRouter struct {
		Architecture struct {
			Input []string `json:"input_modalities"`
		} `json:"architecture"`
	}
	var vercel struct {
		Modalities struct {
			Input []string `json:"input"`
		} `json:"modalities"`
	}
	// Each reads its own words, so that another service's meaning of one of them spoils no other.
	for _, words := range []any{&anthropic, &mistral, &openRouter, &vercel} {
		_ = json.Unmarshal(entry, words)
	}
	if told := cmp.Or(anthropic.Capabilities.ImageInput.Supported, mistral.Capabilities.Vision); told != nil {
		return told
	}
	for _, kinds := range [][]string{openRouter.Architecture.Input, vercel.Modalities.Input} {
		if len(kinds) > 0 {
			return new(slices.Contains(kinds, "image"))
		}
	}
	return nil
}

// kajiListedPrice reads the prices of a model in a service's list, nil when they do not tell what its tokens cost.
func kajiListedPrice(raw json.RawMessage) *builtin.ModelPricing {
	var p struct {
		kajiPrices
		// Overrides are the prices OpenRouter gives for long prompts, and the tiers those of Vercel.
		Overrides []struct {
			kajiPrices
			Min int64 `json:"min_prompt_tokens"`
		} `json:"overrides"`
		InputTiers      []kajiPriceTier `json:"input_tiers"`
		OutputTiers     []kajiPriceTier `json:"output_tiers"`
		CacheReadTiers  []kajiPriceTier `json:"input_cache_read_tiers"`
		CacheWriteTiers []kajiPriceTier `json:"input_cache_write_tiers"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &p) != nil {
		return nil
	}
	in, out, read, write, ok := p.rates()
	if !ok {
		return nil
	}
	price := &builtin.ModelPricing{Input: in, Output: out, CachedRead: read, CacheWrite: write}
	long := kajiPrices{Input: kajiSecondTier(p.InputTiers), Output: kajiSecondTier(p.OutputTiers), CacheRead: kajiSecondTier(p.CacheReadTiers), CacheWrite: kajiSecondTier(p.CacheWriteTiers)}
	var above int64
	if len(p.InputTiers) > 1 {
		above = p.InputTiers[1].Min
	}
	if len(p.Overrides) > 0 {
		long, above = p.Overrides[0].kajiPrices, p.Overrides[0].Min
	}
	if in, out, read, write, ok := long.rates(); ok && above > 0 {
		price.LongContextThreshold, price.LongInput, price.LongOutput, price.LongCachedRead, price.LongCacheWrite = above, in, out, read, write
	}
	return price
}

type kajiPriceTier struct {
	Cost json.Number `json:"cost"`
	Min  int64       `json:"min"`
}

func kajiSecondTier(tiers []kajiPriceTier) json.Number {
	if len(tiers) < 2 {
		return ""
	}
	return tiers[1].Cost
}

// rates returns the prices in USD for a million tokens. ok is false when input or output has none.
func (p kajiPrices) rates() (in, out, read, write float64, ok bool) {
	in, inErr := cmp.Or(p.Prompt, p.Input, p.InputTokens).Float64()
	out, outErr := cmp.Or(p.Completion, p.Output, p.OutTokens).Float64()
	// A router tells -1 for a price that depends on the model it picks.
	if inErr != nil || outErr != nil || in < 0 || out < 0 {
		return 0, 0, 0, 0, false
	}
	// Together lists zeros for a model it does not sell by the token. OpenRouter's free ones really are.
	if in == 0 && out == 0 {
		return 0, 0, 0, 0, p.Prompt != ""
	}
	scale := 1.0
	if max(in, out) < kajiPerToken {
		scale = 1e6
	}
	read, _ = cmp.Or(p.CacheRead, p.CachedInput, p.CacheTokens).Float64()
	write, _ = p.CacheWrite.Float64()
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
