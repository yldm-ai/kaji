//go:build !js

package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/nsgo-dev/nsgo-agio/agent/builtin"
	"github.com/ollama/ollama/api"
	"github.com/ollama/ollama/openai"
	"github.com/ollama/ollama/types/model"
)

const (
	// ollamaContext is the context a local model works with, unless its owner chose one or the computer has room for more. Ollama itself starts with 4,096 tokens on most computers, which the agent's instructions and one file fill, and then drops the oldest messages without a word.
	ollamaContext = 32768
	// ollamaSmallContext is the least that is tried on a computer without the memory for ollamaContext.
	ollamaSmallContext = 8192
	// ollamaProbeTimeout bounds the question whether a service is Ollama, and ollamaOtherFor is how long a no counts.
	ollamaProbeTimeout = 3 * time.Second
	ollamaOtherFor     = 10 * time.Minute
)

// ollamaOthers are the services that were asked and are something else, with the time of the answer.
var ollamaOthers = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

// ollamaTurn lets one turn use a model of Ollama with a context that holds it. Ollama's OpenAI-compatible address takes no size, and reloads the model with the small one for each request that names none, so the turn's requests go to its own chat address.
type ollamaTurn struct {
	api      *api.Client
	next     http.RoundTripper
	context  int
	thinking *model.Thinking
}

// ollamaModel is what is known of a model whose service may be Ollama.
type ollamaModel struct {
	// turn is how a turn talks to the service, nil when it talks to it like to any other.
	turn *ollamaTurn
	// is reports whether the service is Ollama, free whether the model runs on a computer instead of at ollama.com, so that its tokens cost nothing.
	is, free bool
	// window is the model's context, 0 when it is not known.
	window int64
	// pictures says whether the model takes pictures, nil when that is not known.
	pictures *bool
}

// ollamaFor returns what service s, if it is Ollama, says of the named model.
func ollamaFor(ctx context.Context, s kajiService, name string) (m ollamaModel, err error) {
	root, isV1 := strings.CutSuffix(s.baseURL, "/v1")
	if s.api != builtin.APIChat || !isV1 {
		return m, nil
	}
	base, err := url.Parse(root)
	if err != nil {
		return m, nil
	}
	ollamaOthers.Lock()
	other := time.Since(ollamaOthers.at[root]) < ollamaOtherFor
	ollamaOthers.Unlock()
	if other {
		return m, nil
	}
	next := ollamaAuth{key: s.apiKey, headers: s.headers, next: http.DefaultTransport}
	client := api.NewClient(base, &http.Client{Transport: next, CheckRedirect: kajiModelListClient.CheckRedirect})
	probe, cancel := context.WithTimeout(ctx, ollamaProbeTimeout)
	defer cancel()
	if version, err := client.Version(probe); err != nil || version == "" {
		var refused *url.Error
		// A service that cannot be reached may be Ollama once it runs.
		if !errors.As(err, &refused) {
			ollamaOthers.Lock()
			ollamaOthers.at[root] = time.Now()
			ollamaOthers.Unlock()
		}
		return m, ctx.Err()
	}
	m.is = true
	show, err := client.Show(ctx, &api.ShowRequest{Model: name})
	if err != nil || show.RemoteHost != "" {
		// The turn itself says what is wrong with the model, and one that runs at ollama.com has a size of its own.
		return m, ctx.Err()
	}
	// ollama.com answers like an Ollama of one's own.
	m.free = base.Hostname() != "ollama.com"
	if len(show.Capabilities) > 0 {
		m.pictures = new(slices.Contains(show.Capabilities, model.CapabilityVision))
	}
	// The owner's choice, in the model or for all of Ollama, holds for every address.
	if chosen := ollamaChosenContext(show); chosen > 0 {
		m.window = int64(chosen)
		return m, nil
	}
	size, err := ollamaLoad(ctx, client, name, ollamaMaxContext(show))
	if err != nil || size == 0 {
		return m, ctx.Err()
	}
	m.turn, m.window = &ollamaTurn{api: client, next: next, context: size, thinking: show.Thinking}, int64(size)
	return m, nil
}

// ollamaChosenContext is the context the owner of a model set for it, 0 for none.
func ollamaChosenContext(show *api.ShowResponse) int {
	if show.ServingContextLength > 0 {
		return show.ServingContextLength
	}
	for line := range strings.Lines(show.Parameters) {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "num_ctx" {
			n, _ := strconv.Atoi(f[1])
			return n
		}
	}
	return 0
}

// ollamaMaxContext is the longest context a model was made for, 0 when it does not say.
func ollamaMaxContext(show *api.ShowResponse) int {
	arch, _ := show.ModelInfo["general.architecture"].(string)
	n, _ := show.ModelInfo[arch+".context_length"].(float64)
	return int(n)
}

// ollamaLoad has a model loaded with a context that holds a turn and returns its size, 0 when the computer cannot hold one. A model that is loaded with that much stays as it is.
func ollamaLoad(ctx context.Context, client *api.Client, name string, limit int) (int, error) {
	enough := ollamaContext
	if limit > 0 {
		enough = min(enough, limit)
	}
	loaded, err := ollamaLoaded(ctx, client, name)
	if err != nil {
		return 0, err
	}
	if loaded == 0 {
		// A computer with much memory gives every model more than that, which only a load without a size tells.
		if err := client.Generate(ctx, &api.GenerateRequest{Model: name}, func(api.GenerateResponse) error { return nil }); err != nil {
			return 0, err
		}
		if loaded, err = ollamaLoaded(ctx, client, name); err != nil {
			return 0, err
		}
	}
	if loaded >= enough {
		return loaded, nil
	}
	for size := enough; ; size /= 2 {
		err := client.Generate(ctx, &api.GenerateRequest{Model: name, Options: map[string]any{"num_ctx": size}}, func(api.GenerateResponse) error { return nil })
		if err == nil {
			return size, nil
		}
		if ctx.Err() != nil || size/2 < ollamaSmallContext {
			return 0, err
		}
	}
}

// ollamaLoaded is the context a model is loaded with, 0 when it is not loaded or an old Ollama does not say.
func ollamaLoaded(ctx context.Context, client *api.Client, name string) (int, error) {
	running, err := client.ListRunning(ctx)
	if err != nil {
		return 0, err
	}
	for _, m := range running.Models {
		if m.Name == name || m.Name == name+":latest" {
			return m.ContextLength, nil
		}
	}
	return 0, nil
}

// ollamaAuth sends the service's key and headers, if it has any, with each request.
type ollamaAuth struct {
	key     string
	headers map[string]string
	next    http.RoundTripper
}

func (a ollamaAuth) RoundTrip(req *http.Request) (*http.Response, error) {
	if a.key != "" || len(a.headers) > 0 {
		req = req.Clone(req.Context())
	}
	if a.key != "" {
		req.Header.Set("Authorization", "Bearer "+a.key)
	}
	for name, value := range a.headers {
		req.Header.Set(name, value)
	}
	return a.next.RoundTrip(req)
}

// RoundTrip answers a request of the OpenAI chat API from Ollama's own chat address, with the context the turn works with.
func (t *ollamaTurn) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || !strings.HasSuffix(req.URL.Path, "/v1/chat/completions") || req.Body == nil {
		return t.next.RoundTrip(req)
	}
	body, err := io.ReadAll(req.Body)
	req.Body.Close()
	if err != nil {
		return nil, err
	}
	var asked openai.ChatCompletionRequest
	if err := json.Unmarshal(body, &asked); err != nil {
		return nil, fmt.Errorf("read the request for Ollama: %w", err)
	}
	chat, err := openai.FromChatRequest(asked, t.thinking)
	if err != nil {
		return ollamaRefusal(req, http.StatusBadRequest, err.Error()), nil
	}
	keep := false
	// Without this Ollama drops the oldest messages of a conversation that does not fit. Refused instead, the agent sums them up.
	chat.Truncate, chat.Shift = &keep, &keep
	chat.Options = maps.Clone(chat.Options)
	chat.Options["num_ctx"] = t.context

	ctx, cancel := context.WithCancel(req.Context())
	pr, pw := io.Pipe()
	begun := make(chan error, 1)
	go func() {
		defer cancel()
		out := ollamaStream{w: pw, id: openai.GenerateChatCompletionID(), usage: asked.StreamOptions != nil && asked.StreamOptions.IncludeUsage}
		err := t.api.Chat(ctx, chat, func(r api.ChatResponse) error {
			if !out.begun {
				begun <- nil
			}
			return out.write(r)
		})
		if !out.begun {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			begun <- err
			return
		}
		if err != nil {
			errResp := openai.NewError(http.StatusInternalServerError, err.Error())
			err = out.event(&errResp)
		} else {
			_, err = io.WriteString(pw, "data: [DONE]\n\n")
		}
		pw.CloseWithError(err)
	}()
	if err := <-begun; err != nil {
		var status api.StatusError
		if errors.As(err, &status) {
			return ollamaRefusal(req, status.StatusCode, status.ErrorMessage), nil
		}
		var login api.AuthorizationError
		if errors.As(err, &login) {
			return ollamaRefusal(req, http.StatusUnauthorized, login.Error()), nil
		}
		return nil, err
	}
	return &http.Response{Status: "200 OK", StatusCode: http.StatusOK, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: ollamaBody{pr, cancel}, ContentLength: -1, Request: req}, nil
}

// ollamaRefusal is an error of Ollama as the OpenAI API gives it.
func ollamaRefusal(req *http.Request, code int, why string) *http.Response {
	raw, _ := json.Marshal(openai.NewError(code, why))
	return &http.Response{Status: fmt.Sprintf("%d %s", code, http.StatusText(code)), StatusCode: code, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(raw)), ContentLength: int64(len(raw)), Request: req}
}

// ollamaBody ends the request to Ollama with its reader.
type ollamaBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b ollamaBody) Close() error {
	b.cancel()
	return b.ReadCloser.Close()
}

var ollamaJSONOpts = jsonv1.DefaultOptionsV1()

// ollamaStream writes the answers of Ollama's chat address as the events of an OpenAI stream, as Ollama's own server does for the address it stands in for.
type ollamaStream struct {
	w     io.Writer
	id    string
	usage bool
	// begun is whether the first event is out, and called whether a tool call is.
	begun, called bool
	buf           bytes.Buffer
	enc           *jsontext.Encoder
}

func (s *ollamaStream) event(v any) error {
	if s.enc == nil {
		s.buf.Grow(512)
		s.enc = jsontext.NewEncoder(&s.buf, ollamaJSONOpts)
	}
	s.buf.Reset()
	s.buf.WriteString("data: ")
	s.enc.Reset(&s.buf, ollamaJSONOpts)
	if err := jsonv2.MarshalEncode(s.enc, v); err != nil {
		return err
	}
	s.buf.WriteByte('\n')
	_, err := s.w.Write(s.buf.Bytes())
	return err
}

func (s *ollamaStream) write(r api.ChatResponse) error {
	first := !s.begun
	s.begun = true
	chunks := openai.ToStreamChunks(s.id, r, first)
	for i := range chunks {
		c := &chunks[i]
		s.called = s.called || len(c.Choices[0].Delta.ToolCalls) > 0
		if err := s.event(c); err != nil {
			return err
		}
	}
	if !r.Done {
		return nil
	}
	end := openai.FinishChunk(s.id, r, s.called)
	if err := s.event(&end); err != nil || !s.usage {
		return err
	}
	usage := openai.ToUsage(r)
	end.Usage, end.Choices = &usage, []openai.ChunkChoice{}
	return s.event(&end)
}
