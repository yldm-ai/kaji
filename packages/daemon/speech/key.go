//go:build !js

package speech

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Key is the key of a speech service that the user entered, and the servers it was entered for: it goes to no other one, also when an address changes later.
type Key struct {
	Value   string   `json:"value"`
	Servers []string `json:"servers"`
}

// UseKey puts k to use, or none.
func (s *Service) UseKey(k *Key) { s.key.Store(k) }

// Servers are the servers of the speech service as the settings are now: those whose address was chosen, or the usual ones without such a choice, so that the key of another service does not go to the usual one.
func (s *Service) Servers() []string {
	var chosen, usual []string
	for _, site := range []string{protocol.SpeechSiteDictation, protocol.SpeechSiteVoiceMode} {
		stt, tts := s.resolveSTT(site), s.resolveTTS(site)
		for endpoint, isChosen := range map[string]bool{stt.Endpoint: stt.Chosen, tts.Endpoint: tts.Chosen} {
			list := &usual
			if isChosen {
				list = &chosen
			}
			if server := serverOf(endpoint); server != "" && !slices.Contains(*list, server) {
				*list = append(*list, server)
			}
		}
	}
	if len(chosen) > 0 {
		return chosen
	}
	return usual
}

// keySet reports whether one of the addresses of the settings has the entered key.
func (s *Service) keySet() bool {
	k := s.key.Load()
	return k != nil && slices.ContainsFunc(s.Servers(), func(server string) bool { return slices.Contains(k.Servers, server) })
}

// enteredKey is the key that was entered for the server of endpoint, or "".
func (s *Service) enteredKey(endpoint string) string {
	if k := s.key.Load(); k != nil && slices.Contains(k.Servers, serverOf(endpoint)) {
		return k.Value
	}
	return ""
}

func serverOf(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// openAIVoices are the voices of OpenAI's own service. It has no request that lists them, and its older models speak only the first ones.
var openAIVoices = []string{"alloy", "ash", "coral", "echo", "fable", "nova", "onyx", "sage", "shimmer", "ballad", "cedar", "marin", "verse"}

const oldOpenAIVoices = 9

// voicesTimeout is short, since a page waits for the answer and a service without a list may not answer at all.
const voicesTimeout = 8 * time.Second

// Voices lists the voices of the service that speaks in voice mode. It is empty when the computer speaks itself or the service does not tell, as only some of the compatible ones do, at /audio/voices.
func (s *Service) Voices(ctx context.Context) ([]protocol.SpeechVoice, error) {
	plan := s.resolveTTS(protocol.SpeechSiteVoiceMode)
	if plan.Provider != providerOpenAI {
		return nil, nil
	}
	if serverOf(plan.Endpoint) == serverOf(defaultTTSEndpoint) {
		names := openAIVoices
		if strings.HasPrefix(plan.Model, "tts-1") {
			names = names[:oldOpenAIVoices]
		}
		voices := make([]protocol.SpeechVoice, len(names))
		for i, n := range names {
			voices[i] = protocol.SpeechVoice{ID: n}
		}
		return voices, nil
	}
	base, ok := strings.CutSuffix(strings.TrimRight(plan.Endpoint, "/"), "/speech")
	if !ok {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, voicesTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/voices", nil)
	if err != nil {
		return nil, err
	}
	if plan.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+plan.APIKey)
	}
	resp, err := s.httpCli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return nil, nil
	default:
		return nil, fmt.Errorf("the speech service answered %s", resp.Status)
	}
	raw, err := readAnswer(resp.Body)
	if err != nil {
		return nil, err
	}
	return parseVoices(raw)
}

// parseVoices reads the lists that compatible services give: names or objects, alone or under "voices" or "data".
func parseVoices(raw []byte) ([]protocol.SpeechVoice, error) {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		var under struct{ Voices, Data []json.RawMessage }
		if err := json.Unmarshal(raw, &under); err != nil {
			return nil, errors.New("the speech service sent no list of voices")
		}
		list = slices.Concat(under.Voices, under.Data)
	}
	var out []protocol.SpeechVoice
	for _, item := range list {
		var id string
		var v protocol.SpeechVoice
		if json.Unmarshal(item, &id) == nil {
			v.ID = id
		} else {
			var o struct {
				ID      string `json:"id"`
				VoiceID string `json:"voice_id"`
				Name    string `json:"name"`
			}
			if json.Unmarshal(item, &o) != nil {
				continue
			}
			v = protocol.SpeechVoice{ID: firstNonEmpty(o.ID, o.VoiceID, o.Name), Name: o.Name}
		}
		if v.ID != "" && !slices.ContainsFunc(out, func(o protocol.SpeechVoice) bool { return o.ID == v.ID }) {
			out = append(out, v)
		}
	}
	return out, nil
}
