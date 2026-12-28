//go:build !js

package providers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo-agio/agent/builtin"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Each service has its own words for the context and the price of a model, and gives the price for one token or for a million.
func TestKajiReadsWhatServicesTellOfAModel(t *testing.T) {
	for name, tc := range map[string]struct {
		entry  string
		window int64
		price  string
	}{
		"Anthropic":   {`{"id":"m","max_input_tokens":200000,"max_tokens":64000}`, 200000, "<nil>"},
		"OpenRouter":  {`{"id":"m","context_length":1048576,"pricing":{"prompt":"0.0000003","completion":"0.0000012","input_cache_read":"0.00000006","image":"0.1"}}`, 1048576, "0.3 1.2 0.06 0.3"},
		"long":        {`{"id":"m","pricing":{"prompt":"0.000008","completion":"0.00003","input_cache_write":"0.00001","overrides":[{"min_prompt_tokens":272000,"prompt":"0.000016","completion":"0.00006"}]}}`, 0, "8 30 8 10 above 272000: 16 60 16 16"},
		"a free one":  {`{"id":"m:free","pricing":{"prompt":"0","completion":"0"}}`, 0, "0 0 0 0"},
		"a router":    {`{"id":"auto","context_length":2000000,"pricing":{"prompt":"-1","completion":"-1"}}`, 2000000, "<nil>"},
		"Vercel":      {`{"id":"m","context_window":40960,"pricing":{"input":"0.00000012","output":"0.00000024"}}`, 40960, "0.12 0.24 0.12 0.12"},
		"tiers":       {`{"id":"m","pricing":{"input":"0.0000005","output":"0.000003","input_tiers":[{"cost":"0.0000005","min":0},{"cost":"0.000002","min":256000}],"output_tiers":[{"cost":"0.000003","min":0},{"cost":"0.000006","min":256000}]}}`, 0, "0.5 3 0.5 0.5 above 256000: 2 6 2 2"},
		"Together":    {`{"id":"m","context_length":131072,"pricing":{"hourly":0,"input":0.27,"output":1.1,"base":0,"finetune":0}}`, 131072, "0.27 1.1 0.27 0.27"},
		"not by use":  {`{"id":"m","pricing":{"hourly":2,"input":0,"output":0}}`, 0, "<nil>"},
		"DeepInfra":   {`{"id":"m","metadata":{"context_length":163840,"pricing":{"input_tokens":0.5,"output_tokens":2.15,"cache_read_tokens":0.35}}}`, 163840, "0.5 2.15 0.35 0.5"},
		"Groq":        {`{"id":"m","context_window":8192}`, 8192, "<nil>"},
		"Mistral":     {`{"id":"m","max_context_length":32768}`, 32768, "<nil>"},
		"vLLM":        {`{"id":"m","max_model_len":4096}`, 4096, "<nil>"},
		"other words": {`{"id":"m","context_length":"long","pricing":"on request","metadata":7}`, 0, "<nil>"},
		"seconds":     {`{"id":"m","pricing":{"video_duration_pricing":[{"cost_per_second":"0.05"}]}}`, 0, "<nil>"},
	} {
		for _, list := range []string{`{"data":[` + tc.entry + `]}`, `[` + tc.entry + `]`} {
			models, err := parseKajiList([]byte(list))
			if err != nil || len(models) != 1 {
				t.Fatalf("%s: %+v, %v", name, models, err)
			}
			got := "<nil>"
			if p := models[0].price; p != nil {
				got = fmt.Sprintf("%.6g %.6g %.6g %.6g", p.Input, p.Output, p.CachedRead, p.CacheWrite)
				if p.LongContextThreshold > 0 {
					got += fmt.Sprintf(" above %d: %.6g %.6g %.6g %.6g", p.LongContextThreshold, p.LongInput, p.LongOutput, p.LongCachedRead, p.LongCacheWrite)
				}
			}
			if models[0].window != tc.window || got != tc.price {
				t.Errorf("%s: window %d, price %s, want %d and %s", name, models[0].window, got, tc.window, tc.price)
			}
		}
	}
}

// What the user entered for a model comes before what its service tells, which comes before the catalog. The service is asked once for all turns.
func TestKajiKnowsAModelFromTheBestSource(t *testing.T) {
	var lists atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lists.Add(1)
		fmt.Fprint(w, `{"data":[{"id":"gpt-4.1","context_length":50000,"pricing":{"prompt":"0.000001","completion":"0.000004"}},{"id":"house","context_length":60000}]}`)
	}))
	defer srv.Close()
	svc := kajiService{api: builtin.APIChat, baseURL: srv.URL}
	p := NewKajiProvider(protocol.ProviderUserConf{ModelFacts: map[string]protocol.ModelFacts{
		"own":   {ContextWindow: 7000, Price: &protocol.ModelPrice{Input: 3, Output: 9, CachedInput: 1}},
		"house": {Price: &protocol.ModelPrice{Input: 5, Output: 5}},
	}}, t.TempDir())
	for _, tc := range []struct {
		model  string
		window int64
		free   bool
		want   string
	}{
		{"own", 0, false, "7000 &{Input:3 CachedRead:1 CacheWrite:3 Output:9"},
		{"own", 4000, true, "4000 &{Input:3 CachedRead:1 CacheWrite:3 Output:9"},
		{"house", 0, false, "60000 &{Input:5 CachedRead:5 CacheWrite:5 Output:5"},
		{"gpt-4.1", 0, false, "50000 &{Input:1 CachedRead:1 CacheWrite:1 Output:4"},
		{"unheard", 0, false, "0 <nil>"},
		{"unheard", 9000, true, "9000 &{Input:0 CachedRead:0 CacheWrite:0 Output:0"},
	} {
		config := svc.model(tc.model)
		config.ContextWindow = tc.window
		p.knownModel(t.Context(), svc, &config, ollamaModel{free: tc.free}, false)
		if got := fmt.Sprintf("%d %+v", config.ContextWindow, config.Pricing); len(got) < len(tc.want) || got[:len(tc.want)] != tc.want {
			t.Errorf("%s: %s, want %s", tc.model, got, tc.want)
		}
	}
	if n := lists.Load(); n != 1 {
		t.Errorf("the service was asked for its list %d times", n)
	}
	defs, err := svc.models(t.Context())
	if err != nil || len(defs) != 2 || defs[0].Price == nil || defs[0].Price.Output != 4 || defs[0].ContextWindowMaxTokens != 50000 || defs[1].Price != nil {
		t.Errorf("listed %+v, %v", defs, err)
	}
	if def, _ := p.DescribeModel("gpt-4.1"); def.Price == nil || def.Price.Input != 2 {
		t.Errorf("the catalog says %+v", def.Price)
	}
}
