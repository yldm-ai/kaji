//go:build !js

package chatapp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDingTalkReplacesARefusedToken: a token can end before its two hours are over.
func TestDingTalkReplacesARefusedToken(t *testing.T) {
	given, valid, sent, uploaded := 0, "", 0, 0
	refuseAll := false
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	reply := func(w http.ResponseWriter, status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	checked := func(then http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if refuseAll || r.Header.Get("x-acs-dingtalk-access-token") != valid {
				reply(w, http.StatusUnauthorized, map[string]any{"code": "InvalidAuthentication"})
				return
			}
			then(w, r)
		}
	}
	mux.HandleFunc("POST /v1.0/oauth2/accessToken", func(w http.ResponseWriter, _ *http.Request) {
		given++
		valid = fmt.Sprintf("t-%d", given)
		reply(w, http.StatusOK, map[string]any{"accessToken": valid, "expireIn": 7200})
	})
	mux.HandleFunc("POST /v1.0/robot/groupMessages/send", checked(func(w http.ResponseWriter, _ *http.Request) {
		sent++
		reply(w, http.StatusOK, map[string]any{"processQueryKey": "k"})
	}))
	mux.HandleFunc("POST /v1.0/robot/messageFiles/download", checked(func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, map[string]string{"downloadUrl": srv.URL + "/file"})
	}))
	mux.HandleFunc("GET /file", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "content") })
	mux.HandleFunc("POST /media/upload", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("access_token") != valid {
			reply(w, http.StatusOK, map[string]any{"errcode": 40014, "errmsg": "refused"})
			return
		}
		if _, file, err := r.FormFile("media"); err != nil || file.Size != 5 {
			t.Errorf("uploaded file = %+v, %v", file, err)
		}
		uploaded++
		reply(w, http.StatusOK, map[string]any{"errcode": 0, "media_id": "@m"})
	})
	d := NewDingTalk("app", "test-secret", srv.URL).(*dingtalk)
	to := Address{Chat: "cid1"}
	send := func() error { return d.Send(t.Context(), to, "hello") }
	for _, c := range []struct {
		name string
		call func() error
	}{
		{"text", send},
		{"file", func() error { return d.SendFile(t.Context(), to, Upload{Name: "a.txt", Data: []byte("hello")}) }},
		{"download", func() error {
			body, err := d.openFile(t.Context(), "code")
			if err == nil {
				err = body.Close()
			}
			return err
		}},
	} {
		if err := c.call(); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		before := given
		valid = "ended"
		if err := c.call(); err != nil {
			t.Errorf("%s after the token ended: %v", c.name, err)
		}
		if given != before+1 {
			t.Errorf("%s asked for %d new tokens", c.name, given-before)
		}
	}
	if sent != 4 || uploaded != 2 {
		t.Errorf("sent %d messages and uploaded %d files", sent, uploaded)
	}
	// A refusal that a new token does not end is reported, and not tried on and on.
	refuseAll = true
	before := given
	if err := send(); err == nil || !strings.Contains(err.Error(), "InvalidAuthentication") || given-before > 1 {
		t.Errorf("err = %v after %d new tokens", err, given-before)
	}
}
