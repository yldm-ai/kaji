package protocol

import (
	"errors"
	"net/url"
	"strings"
)

// PictureService makes and edits pictures for sessions. It speaks the Images API of OpenAI, as many other services and programs on the user's own computers do. Nothing goes to any service before the user names one.
type PictureService struct {
	// URL is the address of the API with its version, such as https://api.openai.com/v1; empty means there is no service.
	URL string `json:"url" yaml:"url,omitempty"`
	// Model is the model asked for every picture.
	Model string `json:"model" yaml:"model,omitempty"`
	// Key only goes from a client to the daemon, which keeps it sealed apart from its config, for the server of URL alone. An empty one leaves the key that is kept.
	Key string `json:"key,omitempty" yaml:"-"`
	// KeySet means the daemon keeps a key for the server of URL.
	KeySet bool `json:"keySet,omitempty" yaml:"-"`
}

// Ready reports whether sessions can have pictures made.
func (s PictureService) Ready() bool { return s.URL != "" && s.Model != "" }

// Server is the part of URL that a key belongs to, empty when URL is no address of a service.
func (s PictureService) Server() string {
	u, err := url.Parse(s.URL)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return u.Scheme + "://" + strings.ToLower(u.Host)
}

// Clean trims what was entered and refuses an address the daemon cannot use.
func (s PictureService) Clean() (PictureService, error) {
	s.URL, s.Model, s.Key = strings.TrimRight(strings.TrimSpace(s.URL), "/"), strings.TrimSpace(s.Model), strings.TrimSpace(s.Key)
	if s.URL == "" {
		return s, nil
	}
	if u, err := url.Parse(s.URL); err != nil || s.Server() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return s, errors.New("the service for pictures must be an address such as https://api.openai.com/v1, without a key in it")
	}
	return s, nil
}
