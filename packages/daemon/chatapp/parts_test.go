//go:build !js

package chatapp

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// chatServer answers as Telegram, Feishu, DingTalk and Discord do, and answers each message with what status says.
type chatServer struct {
	*httptest.Server
	mu sync.Mutex
	// arrived has the kinds of the messages it took: "rich" for one with formatting.
	arrived []string
	tries   int
	status  func(try int, kind string) int
}

func newChatServer(t *testing.T, status func(try int, kind string) int) *chatServer {
	s := &chatServer{status: status}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "tenant_access_token"):
			fmt.Fprint(w, `{"code":0,"tenant_access_token":"t","expire":7200}`)
			return
		case strings.HasSuffix(r.URL.Path, "/accessToken"):
			fmt.Fprint(w, `{"accessToken":"t","expireIn":7200}`)
			return
		}
		kind := "plain"
		if strings.HasSuffix(r.URL.Path, "/sendRichMessage") || strings.Contains(string(body), "sampleMarkdown") || strings.Contains(string(body), `"msg_type":"post"`) {
			kind = "rich"
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.tries++
		status := s.status(s.tries, kind)
		if status == http.StatusOK {
			s.arrived = append(s.arrived, kind)
			fmt.Fprint(w, `{"ok":true,"code":0,"id":"1","channel_id":"5","result":{"message_id":1,"date":1,"chat":{"id":7,"type":"private"}}}`)
			return
		}
		w.WriteHeader(status)
		// 230001 is a refusal of Feishu for good, and 230020 says that it is busy.
		code := 230001
		if status >= http.StatusInternalServerError {
			code = 230020
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": status, "description": "refused", "code": code, "msg": "refused", "message": "refused"})
	}))
	t.Cleanup(s.Close)
	return s
}

type chatService struct {
	name string
	to   Address
	app  func(server string) App
	// limit is how much one plain message holds.
	limit int
}

var chatServices = []chatService{
	{"telegram", Address{Chat: "7"}, func(s string) App { return NewTelegram("1:test-token", s) }, telegramLimit},
	{"feishu", Address{Chat: "oc_1"}, func(s string) App { return NewFeishu("cli_parts", "test-secret", s) }, feishuLimit},
	{"dingtalk", Address{Chat: "cid1"}, func(s string) App { return NewDingTalk("app", "test-secret", s) }, dingtalkLimit},
	{"discord", Address{Chat: "5"}, func(s string) App { return NewDiscord("test-token", s) }, discordLimit},
}

// Whoever sends a text again after a part of it failed must know that the parts before are in the chat already.
func TestAFailedPartSaysHowManyArrived(t *testing.T) {
	for _, c := range chatServices {
		for name, send := range map[string]func(App, string) error{
			"text":   func(a App, text string) error { return a.Send(t.Context(), c.to, text) },
			"answer": func(a App, text string) error { return SendAnswer(t.Context(), a, c.to, text) },
		} {
			t.Run(c.name+" "+name, func(t *testing.T) {
				srv := newChatServer(t, func(try int, _ string) int {
					if try == 2 {
						return http.StatusBadRequest
					}
					return http.StatusOK
				})
				text := strings.Repeat("a word ", c.limit*5/2/7)
				err := send(c.app(srv.URL), text)
				if err == nil || !strings.Contains(err.Error(), "only 1 of the 3 parts of the text arrived") {
					t.Errorf("error = %v", err)
				}
				if srv.tries != 2 {
					t.Errorf("%d calls, want no part after the one that failed", srv.tries)
				}

				srv = newChatServer(t, func(int, string) int { return http.StatusBadRequest })
				if err := send(c.app(srv.URL), text); err == nil || strings.Contains(err.Error(), "parts") {
					t.Errorf("error when nothing arrived = %v", err)
				}
			})
		}
	}
}

// A part that Telegram refuses with its formatting goes in several plain messages, which count as well.
func TestTelegramCountsThePlainMessagesOfAPart(t *testing.T) {
	srv := newChatServer(t, func(try int, kind string) int {
		if kind == "rich" && try > 1 || try == 4 {
			return http.StatusBadRequest
		}
		return http.StatusOK
	})
	text := "# Title\n\n" + strings.Repeat("**bold** word\n\n", telegramRich*3/2/15)
	if n := len(splitMarkdown(text, telegramRich)); n != 2 {
		t.Fatalf("%d parts, want 2", n)
	}
	// The second part has about 8000 letters, which are two plain messages.
	err := SendAnswer(t.Context(), NewTelegram("1:test-token", srv.URL), Address{Chat: "7"}, text)
	if err == nil || !strings.Contains(err.Error(), "only 2 of the 3 parts of the text arrived") {
		t.Errorf("error = %v", err)
	}
	if got := strings.Join(srv.arrived, " "); got != "rich plain" {
		t.Errorf("arrived: %s", got)
	}
}

// When the service is busy only the part that failed is sent again.
func TestABusyServiceGetsOnlyTheFailedPartAgain(t *testing.T) {
	for _, c := range chatServices {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			srv := newChatServer(t, func(try int, _ string) int {
				if try == 2 {
					return http.StatusInternalServerError
				}
				return http.StatusOK
			})
			if err := SendAnswer(t.Context(), c.app(srv.URL), c.to, strings.Repeat("a word ", c.limit*5/2/7)); err != nil {
				t.Error(err)
			}
			if len(srv.arrived) != 3 || srv.tries != 4 {
				t.Errorf("%d messages arrived after %d calls", len(srv.arrived), srv.tries)
			}
		})
	}
}
