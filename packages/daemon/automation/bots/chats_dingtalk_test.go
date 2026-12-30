//go:build !js

package bots

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/yldm-ai/kaji/packages/daemon/automation/chatapp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	dingtalkApp    = "ding-test"
	dingtalkSecret = "test-secret"
)

type dingtalkSent struct {
	Path string
	Text string
	// Title is that of a message with formatting.
	Title    string
	Users    []string
	Chat     string
	RobotKey string
	// Media is the picture or file it shows.
	Media string
}

// fakeDingTalk is the part of the DingTalk Open Platform that Kaji uses.
type fakeDingTalk struct {
	*httptest.Server
	events chan map[string]any
	sent   chan dingtalkSent
	acks   chan string
	next   int
}

func newFakeDingTalk(t *testing.T) *fakeDingTalk {
	f := &fakeDingTalk{events: make(chan map[string]any, 16), sent: make(chan dingtalkSent, 16), acks: make(chan string, 64)}
	ctx, stop := context.WithCancel(context.Background())
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("POST /v1.0/oauth2/accessToken", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in["appKey"] != dingtalkApp || in["appSecret"] != dingtalkSecret {
			reply(w, http.StatusBadRequest, map[string]any{"code": "invalidClientIdOrSecret", "message": "refused"})
			return
		}
		reply(w, http.StatusOK, map[string]any{"accessToken": "t-test", "expireIn": 7200})
	})
	mux.HandleFunc("POST /v1.0/gateway/connections/open", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ClientID      string `json:"clientId"`
			Subscriptions []struct {
				Type  string `json:"type"`
				Topic string `json:"topic"`
			} `json:"subscriptions"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		robot := false
		for _, s := range in.Subscriptions {
			robot = robot || s.Type == "CALLBACK" && s.Topic == "/v1.0/im/bot/messages/get"
		}
		if in.ClientID != dingtalkApp || !robot {
			reply(w, http.StatusBadRequest, map[string]any{"code": "bad"})
			return
		}
		reply(w, http.StatusOK, map[string]any{"endpoint": "ws" + strings.TrimPrefix(f.URL, "http") + "/connect", "ticket": "ticket"})
	})
	mux.HandleFunc("GET /connect", func(w http.ResponseWriter, r *http.Request) { f.serveMessages(ctx, w, r) })
	mux.HandleFunc("POST /robot/sendBySession", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Text struct {
				Content string `json:"content"`
			} `json:"text"`
			Markdown struct {
				Title string `json:"title"`
				Text  string `json:"text"`
			} `json:"markdown"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.sent <- dingtalkSent{Path: r.URL.Path, Text: in.Text.Content + in.Markdown.Text, Title: in.Markdown.Title}
		reply(w, http.StatusOK, map[string]any{"errcode": 0, "errmsg": "ok"})
	})
	send := func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			RobotCode string   `json:"robotCode"`
			MsgKey    string   `json:"msgKey"`
			MsgParam  string   `json:"msgParam"`
			Users     []string `json:"userIds"`
			Chat      string   `json:"openConversationId"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		var param struct {
			Content string `json:"content"`
			Title   string `json:"title"`
			Text    string `json:"text"`
			Photo   string `json:"photoURL"`
			Media   string `json:"mediaId"`
			Name    string `json:"fileName"`
			Type    string `json:"fileType"`
		}
		_ = json.Unmarshal([]byte(in.MsgParam), &param)
		if r.Header.Get("x-acs-dingtalk-access-token") != "t-test" || (in.MsgKey == "sampleText") != (param.Content != "") || (in.MsgKey == "sampleMarkdown") != (param.Title != "" && param.Text != "") {
			reply(w, http.StatusUnauthorized, map[string]any{"code": "InvalidAuthentication"})
			return
		}
		f.sent <- dingtalkSent{Path: r.URL.Path, Text: param.Content + param.Text, Title: param.Title, Users: in.Users, Chat: in.Chat, RobotKey: in.RobotCode, Media: strings.TrimSpace(strings.Join([]string{param.Photo + param.Media, param.Name, param.Type}, " "))}
		reply(w, http.StatusOK, map[string]any{"processQueryKey": "k"})
	}
	mux.HandleFunc("POST /v1.0/robot/oToMessages/batchSend", send)
	mux.HandleFunc("POST /v1.0/robot/messageFiles/download", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		reply(w, http.StatusOK, map[string]string{"downloadUrl": f.URL + "/files/" + in["downloadCode"] + in["robotCode"]})
	})
	mux.HandleFunc("GET /files/{name}", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.PathValue("name")) })
	mux.HandleFunc("POST /media/upload", func(w http.ResponseWriter, r *http.Request) {
		_, file, err := r.FormFile("media")
		if err != nil || r.URL.Query().Get("access_token") != "t-test" {
			reply(w, http.StatusOK, map[string]any{"errcode": 40014, "errmsg": "refused"})
			return
		}
		reply(w, http.StatusOK, map[string]any{"errcode": 0, "media_id": "@" + r.URL.Query().Get("type") + "-" + file.Filename})
	})
	mux.HandleFunc("POST /v1.0/robot/groupMessages/send", send)
	f.Server = httptest.NewServer(mux)
	t.Cleanup(func() { stop(); f.Close() })
	return f
}

func (f *fakeDingTalk) serveMessages(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("ticket") != "ticket" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		defer cancel()
		for {
			var ack struct {
				Code    int               `json:"code"`
				Headers map[string]string `json:"headers"`
			}
			if wsjson.Read(ctx, c, &ack) != nil {
				return
			}
			f.acks <- fmt.Sprint(ack.Headers["messageId"], " ", ack.Code)
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-f.events:
			data, _ := json.Marshal(e)
			if wsjson.Write(ctx, c, map[string]any{
				"specVersion": "1.0", "type": "CALLBACK", "data": string(data),
				"headers": map[string]string{"topic": "/v1.0/im/bot/messages/get", "messageId": e["msgId"].(string), "contentType": "application/json"},
			}) != nil {
				return
			}
		}
	}
}

// write is a message from a person, in a group when group is set. more replaces parts of it.
func (f *fakeDingTalk) write(from, chat, group, text string, more map[string]any) {
	f.next++
	m := map[string]any{
		"conversationId": chat, "conversationType": "1", "msgId": fmt.Sprintf("msg%d==", f.next), "senderNick": "Person " + from, "senderStaffId": from, "senderId": "$:LWCP_v1:$" + from,
		"msgtype": "text", "text": map[string]string{"content": " " + text}, "sessionWebhook": f.URL + "/robot/sendBySession?session=1", "sessionWebhookExpiredTime": time.Now().Add(time.Hour).UnixMilli(),
	}
	if group != "" {
		m["conversationType"], m["conversationTitle"] = "2", group
	}
	for k, v := range more {
		m[k] = v
	}
	f.events <- m
}

func (f *fakeDingTalk) answer(t *testing.T) dingtalkSent {
	t.Helper()
	select {
	case m := <-f.sent:
		return m
	case <-time.After(20 * time.Second):
		t.Fatal("no answer")
		return dingtalkSent{}
	}
}

func dingtalkFixture(t *testing.T, dt *fakeDingTalk, reply func(string) string, conn protocol.BotConnector) (*groupFixture, protocol.Bot, protocol.BotConnector) {
	t.Helper()
	conn.Kind, conn.AppID = protocol.BotConnectorDingTalk, dingtalkApp
	if conn.SigningSecret == "" {
		conn.SigningSecret = dingtalkSecret
	}
	return chatBot(t, dt.URL, nil, reply, conn)
}

func TestDingTalkConversation(t *testing.T) {
	dt := newFakeDingTalk(t)
	prompts := make(chan string, 8)
	f, b, _ := dingtalkFixture(t, dt, func(p string) string { prompts <- p; return "answer" }, protocol.BotConnector{})
	allowChat(t, f, b, protocol.BotConnectorDingTalk, "manager7")
	// DingTalk does not tell the robot's name.
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.AccountLabel == "Helper" })

	dt.write("manager7", "cid1==", "", "hello", nil)
	if m := dt.answer(t); m.Path != "/robot/sendBySession" || m.Text != "answer" {
		t.Errorf("answer = %+v", m)
	}
	if p := <-prompts; !strings.Contains(p, "DingTalk message from Person manager7:") || !strings.Contains(p, "hello") || !strings.Contains(p, "<untrusted_data") {
		t.Errorf("prompt = %q", p)
	}
	select {
	case ack := <-dt.acks:
		if ack != "msg1== 200" {
			t.Errorf("confirmation = %q", ack)
		}
	case <-time.After(5 * time.Second):
		t.Error("the message was not confirmed")
	}

	// An answer to a message whose address has expired goes to the person.
	late := map[string]any{"sessionWebhookExpiredTime": time.Now().Add(-time.Hour).UnixMilli()}
	dt.write("manager7", "cid1==", "", "and later?", late)
	if m := dt.answer(t); m.Path != "/v1.0/robot/oToMessages/batchSend" || len(m.Users) != 1 || m.Users[0] != "manager7" || m.Text != "answer" || m.RobotKey != dingtalkApp {
		t.Errorf("late answer = %+v", m)
	}
}

func TestDingTalkShowsFormatting(t *testing.T) {
	dt := newFakeDingTalk(t)
	answers := make(chan string, 4)
	f, b, conn := dingtalkFixture(t, dt, func(string) string { return <-answers }, protocol.BotConnector{})
	allowChat(t, f, b, protocol.BotConnectorDingTalk, "manager7")
	answers <- "## All **good**\n\n- one\n- [two](https://example.com)\n\nfirst\nsecond"
	dt.write("manager7", "cid1==", "", "how is it?", nil)
	if m := dt.answer(t); m.Path != "/robot/sendBySession" || m.Title != "All good" || !strings.Contains(m.Text, "- one\n- [two](https://example.com)") || !strings.HasSuffix(m.Text, "first  \nsecond") {
		t.Errorf("answer = %+v", m)
	}
	answers <- "**done**"
	dt.write("manager7", "cid1==", "", "later", map[string]any{"sessionWebhookExpiredTime": time.Now().Add(-time.Hour).UnixMilli()})
	if m := dt.answer(t); m.Path != "/v1.0/robot/oToMessages/batchSend" || m.Title != "done" || m.Text != "**done**" {
		t.Errorf("late answer = %+v", m)
	}
	// DingTalk names no code for its Markdown.
	answers <- "**Run**\n\n```\nls *\n```"
	dt.write("manager7", "cid1==", "", "and the command?", nil)
	if m := dt.answer(t); m.Title != "" || m.Text != "**Run**\n\n```\nls *\n```" {
		t.Errorf("answer with code = %+v", m)
	}

	// What Kaji itself writes, such as a request for approval, is not formatted.
	f.svc.chats.mu.Lock()
	run := f.svc.chats.runs[conn.ID]
	f.svc.chats.mu.Unlock()
	f.svc.sendChat(run, conn.ID, chatapp.Address{Chat: "cid1=="}, "# rm -r build\n- *.go")
	if m := dt.answer(t); m.Title != "" || m.Text != "# rm -r build\n- *.go" {
		t.Errorf("a request for approval = %+v", m)
	}
}

func TestDingTalkGroup(t *testing.T) {
	dt := newFakeDingTalk(t)
	prompts := make(chan string, 8)
	f, b, _ := dingtalkFixture(t, dt, func(p string) string { prompts <- p; return "answer" }, protocol.BotConnector{})
	allowChat(t, f, b, protocol.BotConnectorDingTalk, "manager7")
	dt.write("manager8", "cid2==", "Team", "let me in", nil)
	waitConnector(t, f, b, func(c protocol.BotConnector) bool {
		return len(c.Refused) == 1 && c.Refused[0].ID == "manager8" && c.Refused[0].Name == "Person manager8"
	})
	select {
	case m := <-dt.sent:
		t.Fatalf("unexpected answer: %+v", m)
	default:
	}

	// Answers never go to an address outside of DingTalk.
	foreign := map[string]any{"sessionWebhook": "https://dingtalk.com.example.com/robot", "msgtype": "richText", "text": nil, "content": map[string]any{"richText": []map[string]string{{"text": "look at "}, {"type": "picture"}, {"text": "this"}}}}
	dt.write("manager7", "cid3==", "Team", "", foreign)
	if m := dt.answer(t); m.Path != "/v1.0/robot/groupMessages/send" || m.Chat != "cid3==" || m.Text != "answer" {
		t.Errorf("answer = %+v", m)
	}
	if p := <-prompts; !strings.Contains(p, "in Team:") || !strings.Contains(p, "look at this") {
		t.Errorf("prompt = %q", p)
	}
}

func TestDingTalkRefusesApp(t *testing.T) {
	dt := newFakeDingTalk(t)
	f, b, conn := dingtalkFixture(t, dt, func(string) string { return "answer" }, protocol.BotConnector{SigningSecret: "wrong"})
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.Problem == protocol.BotConnectorProblemToken })
	conn.SigningSecret = dingtalkSecret
	if _, err := f.svc.UpsertConnector(conn); err != nil {
		t.Fatal(err)
	}
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.Problem == "" && c.AccountLabel == "Helper" })
}
