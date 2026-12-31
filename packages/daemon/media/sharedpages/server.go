//go:build !js

package sharedpages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var sharedPagesJSONOpts = jsonv1.DefaultOptionsV1()

const (
	requestLimit = 90 * time.Second
	answerLimit  = 4 << 20
)

// serverClient follows no redirect: the key is for one server alone.
var serverClient = &http.Client{Timeout: requestLimit, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// server is a pages server and the key for it.
type server struct {
	Address string `json:"address"`
	Key     string `json:"key"`
}

// remotePage is a page as the server describes it.
type remotePage struct {
	ID        string    `json:"id"`
	Address   string    `json:"address"`
	Views     int       `json:"views"`
	Passcode  bool      `json:"passcode"`
	Removed   bool      `json:"removed"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type remoteList struct {
	Pages  []remotePage `json:"pages"`
	Limits struct {
		Days int `json:"days"`
	} `json:"limits"`
}

// upload is all that a shared page takes along from this computer. What is unset stays as it is on an update.
type upload struct {
	Title string `json:"title,omitempty"`
	HTML  string `json:"html,omitempty"`
	Days  int    `json:"days,omitempty"`
	// Passcode is a string in JSON, or null to take the passcode away.
	Passcode json.RawMessage `json:"passcode,omitempty"`
}

// serverAddress checks the address a person entered. A key goes over the network with every request, so only this computer may do without TLS.
func serverAddress(text string) (string, error) {
	text = strings.TrimSpace(text)
	if !strings.Contains(text, "://") {
		text = "https://" + text
	}
	invalid := &protocol.SharedPageError{Code: protocol.SharedPageErrInvalid, Message: "the address of a pages server looks like https://pages.example.com"}
	u, err := url.Parse(text)
	if err != nil || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", invalid
	}
	if ip := net.ParseIP(u.Hostname()); u.Scheme != "https" && (u.Scheme != "http" || u.Hostname() != "localhost" && !ip.IsLoopback()) {
		return "", invalid
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// unanswered is why no answer came of a request that the server may have carried out all the same.
type unanswered struct{ *protocol.SharedPageError }

func (u unanswered) Unwrap() error { return u.SharedPageError }

func (s server) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		// A page is full of tags. Escaped for HTML each of their brackets takes six bytes, which made a large page more than the server takes.
		b, err := jsonv2.Marshal(in, sharedPagesJSONOpts, jsontext.EscapeForHTML(false))
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	connected := false
	traced := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		// It asks for another connection when the first one took nothing of the request.
		GetConn: func(string) { connected = false },
		GotConn: func(httptrace.GotConnInfo) { connected = true },
	})
	req, err := http.NewRequestWithContext(traced, method, s.Address+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.Key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Kaji")
	res, err := serverClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The error of net/http repeats the whole address.
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}
		failed := &protocol.SharedPageError{Code: protocol.SharedPageErrUnreachable, Message: fmt.Sprintf("the pages server %s does not answer: %v", s.Address, err)}
		if !connected {
			return failed
		}
		return unanswered{failed}
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, answerLimit))
	if err != nil {
		return unanswered{&protocol.SharedPageError{Code: protocol.SharedPageErrUnreachable, Message: fmt.Sprintf("the answer of the pages server %s broke off: %v", s.Address, err)}}
	}
	if res.StatusCode/100 == 2 {
		if jsonv2.Unmarshal(data, out, sharedPagesJSONOpts) == nil {
			return nil
		}
		return notAServer(s.Address)
	}
	var failed struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	switch jsonv2.Unmarshal(data, &failed, sharedPagesJSONOpts); {
	case failed.Error.Code == "" && res.StatusCode/100 == 5:
		return unanswered{&protocol.SharedPageError{Code: protocol.SharedPageErrUnreachable, Message: fmt.Sprintf("the pages server %s answered %s", s.Address, res.Status)}}
	case failed.Error.Code == "":
		return notAServer(s.Address)
	}
	refused := protocol.ServerSharedPageError(failed.Error.Code, failed.Error.Message)
	if res.StatusCode/100 == 5 {
		// It failed in the middle of the work.
		return unanswered{refused}
	}
	return refused
}

func notAServer(address string) error {
	return &protocol.SharedPageError{Code: protocol.SharedPageErrNotAServer, Message: "there is no pages server at " + address}
}

func (s server) list(ctx context.Context) (remoteList, error) {
	var out remoteList
	err := s.call(ctx, http.MethodGet, "/v1/pages", nil, &out)
	if err == nil && out.Limits.Days == 0 {
		err = notAServer(s.Address)
	}
	return out, err
}

func pagePath(id string) string { return "/v1/pages/" + url.PathEscape(id) }
