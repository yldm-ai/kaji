//go:build !js

package bots

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"

	"github.com/yldm-ai/kaji/packages/daemon/automation/chatapp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	feishuApp    = "cli_test"
	feishuSecret = "feishu-test-secret"
	feishuBot    = "ou_bot"
)

type feishuSent struct {
	// Reply is the message it answers, and Chat the chat it was written to otherwise.
	Reply, Chat string
	// Kind is the kind of the message, and Text its words, or its Markdown.
	Kind, Text string
	InThread   bool
	// Key is that of the picture or file it shows.
	Key  string
	UUID string
}

// fakeFeishu is the part of the Feishu Open Platform that Kaji uses.
type fakeFeishu struct {
	*httptest.Server
	events chan map[string]any
	sent   chan feishuSent
	acks   chan string
	// gone is a message that was deleted before its answer.
	gone string
	// full makes Feishu refuse one more connection of the app.
	full bool
	next int
	// plain refuses messages with formatting.
	plain atomic.Bool
	// deaf refuses every message for good, and refused gets its words.
	deaf    atomic.Bool
	refused chan string
	// confirmed is what the user of a QR code did: nothing while it is nil.
	confirmed atomic.Pointer[map[string]any]
	noBot     atomic.Bool
	// refuse turns the app away at both logins. The SDK keeps the token of the first one for the whole process, so after another test only the second one is asked.
	refuse atomic.Bool
	// names lets the app read who wrote a message, and named counts how often it asked.
	names atomic.Bool
	named atomic.Int32
	// reacts lets the app set reactions, which come to marks.
	reacts atomic.Bool
	marks  chan string
}

func newFakeFeishu(t *testing.T) *fakeFeishu {
	f := &fakeFeishu{events: make(chan map[string]any, 16), sent: make(chan feishuSent, 16), acks: make(chan string, 64), refused: make(chan string, 16), marks: make(chan string, 16)}
	ctx, stop := context.WithCancel(context.Background())
	mux := http.NewServeMux()
	answer := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("POST /open-apis/auth/v3/tenant_access_token/internal", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		if f.refuse.Load() || in["app_id"] != feishuApp || in["app_secret"] != feishuSecret {
			answer(w, http.StatusOK, map[string]any{"code": 10014, "msg": "app secret invalid"})
			return
		}
		answer(w, http.StatusOK, map[string]any{"code": 0, "msg": "ok", "tenant_access_token": "t-test", "expire": 7200})
	})
	mux.HandleFunc("POST /oauth/v1/app/registration", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("action") == "begin" {
			answer(w, http.StatusOK, map[string]any{"device_code": "device", "verification_uri_complete": "https://open.example.com/page/launcher?user_code=ABCD", "interval": 1, "expires_in": 3600})
			return
		}
		if done := f.confirmed.Load(); done != nil && r.FormValue("device_code") == "device" {
			answer(w, http.StatusOK, *done)
			return
		}
		answer(w, http.StatusBadRequest, map[string]any{"error": "authorization_pending"})
	})
	signed := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer t-test" {
				answer(w, http.StatusUnauthorized, map[string]any{"code": 99991663, "msg": "token invalid"})
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /open-apis/bot/v3/info", signed(func(w http.ResponseWriter, _ *http.Request) {
		if f.noBot.Load() {
			answer(w, http.StatusOK, map[string]any{"code": 11205, "msg": "app do not have bot"})
			return
		}
		answer(w, http.StatusOK, map[string]any{"code": 0, "msg": "ok", "bot": map[string]any{"app_name": "Helper Bot", "open_id": feishuBot}})
	}))
	take := func(w http.ResponseWriter, r *http.Request, out feishuSent) {
		var in struct {
			ReceiveID string `json:"receive_id"`
			Content   string `json:"content"`
			MsgType   string `json:"msg_type"`
			InThread  bool   `json:"reply_in_thread"`
			UUID      string `json:"uuid"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		var content struct {
			Text  string `json:"text"`
			Image string `json:"image_key"`
			File  string `json:"file_key"`
			Post  struct {
				Content [][]struct {
					Tag  string `json:"tag"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"zh_cn"`
		}
		_ = json.Unmarshal([]byte(in.Content), &content)
		if out.Reply != "" && out.Reply == f.gone {
			answer(w, http.StatusBadRequest, map[string]any{"code": 230011, "msg": "The message was withdrawn."})
			return
		}
		if f.deaf.Load() {
			f.refused <- content.Text
			answer(w, http.StatusBadRequest, map[string]any{"code": 230028, "msg": "The messages do NOT pass the audit."})
			return
		}
		if in.MsgType == "post" {
			if f.plain.Load() {
				answer(w, http.StatusBadRequest, map[string]any{"code": 230001, "msg": "invalid content"})
				return
			}
			if p := content.Post.Content; len(p) == 1 && len(p[0]) == 1 && p[0][0].Tag == "md" {
				content.Text = p[0][0].Text
			}
		}
		out.Kind, out.Chat, out.Text, out.InThread, out.UUID = in.MsgType, in.ReceiveID, content.Text, in.InThread, in.UUID
		out.Key = content.Image + content.File
		f.sent <- out
		answer(w, http.StatusOK, map[string]any{"code": 0, "msg": "ok", "data": map[string]any{"message_id": "om_answer"}})
	}
	mux.HandleFunc("POST /open-apis/im/v1/messages", signed(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("receive_id_type") != "chat_id" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		take(w, r, feishuSent{})
	}))
	mux.HandleFunc("POST /open-apis/im/v1/messages/{message}/reply", signed(func(w http.ResponseWriter, r *http.Request) {
		take(w, r, feishuSent{Reply: r.PathValue("message")})
	}))
	mux.HandleFunc("GET /open-apis/im/v1/messages/{message}/resources/{key}", signed(func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("key") == "gone" {
			answer(w, http.StatusBadRequest, map[string]any{"code": 234001, "msg": "invalid"})
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		fmt.Fprint(w, r.URL.Query().Get("type"), " ", r.PathValue("key"), " of ", r.PathValue("message"))
	}))
	mux.HandleFunc("GET /open-apis/im/v1/messages/{message}", signed(func(w http.ResponseWriter, r *http.Request) {
		f.named.Add(1)
		if !f.names.Load() || r.URL.Query().Get("with_sender_name") != "true" {
			answer(w, http.StatusBadRequest, map[string]any{"code": 99991672, "msg": "no permission"})
			return
		}
		answer(w, http.StatusOK, map[string]any{"code": 0, "msg": "ok", "data": map[string]any{"items": []any{map[string]any{"message_id": r.PathValue("message"), "sender": map[string]string{"id": "ou_8", "sender_name": "Kim Example"}}}}})
	}))
	mux.HandleFunc("POST /open-apis/im/v1/messages/{message}/reactions", signed(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Type struct {
				Emoji string `json:"emoji_type"`
			} `json:"reaction_type"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if !f.reacts.Load() {
			answer(w, http.StatusBadRequest, map[string]any{"code": 99991672, "msg": "no permission"})
			return
		}
		f.marks <- "+" + in.Type.Emoji + " " + r.PathValue("message")
		answer(w, http.StatusOK, map[string]any{"code": 0, "msg": "ok", "data": map[string]any{"reaction_id": "r1"}})
	}))
	mux.HandleFunc("DELETE /open-apis/im/v1/messages/{message}/reactions/{reaction}", signed(func(w http.ResponseWriter, r *http.Request) {
		f.marks <- "-" + r.PathValue("reaction") + " " + r.PathValue("message")
		answer(w, http.StatusOK, map[string]any{"code": 0, "msg": "ok"})
	}))
	mux.HandleFunc("POST /open-apis/im/v1/images", signed(func(w http.ResponseWriter, r *http.Request) {
		answer(w, http.StatusOK, map[string]any{"code": 0, "data": map[string]string{"image_key": "img_" + r.FormValue("image_type")}})
	}))
	mux.HandleFunc("POST /open-apis/im/v1/files", signed(func(w http.ResponseWriter, r *http.Request) {
		answer(w, http.StatusOK, map[string]any{"code": 0, "data": map[string]string{"file_key": "file_" + r.FormValue("file_type") + "_" + r.FormValue("file_name")}})
	}))
	mux.HandleFunc("POST /callback/ws/endpoint", func(w http.ResponseWriter, r *http.Request) {
		var in larkws.BootstrapRequest
		_ = json.NewDecoder(r.Body).Decode(&in)
		if f.refuse.Load() || in.AppID != feishuApp || in.AppSecret != feishuSecret {
			answer(w, http.StatusOK, map[string]any{"code": 403, "msg": "forbidden"})
			return
		}
		answer(w, http.StatusOK, map[string]any{"code": 0, "data": map[string]any{"URL": "ws" + strings.TrimPrefix(f.URL, "http") + "/ws?device_id=1&service_id=1"}})
	})
	mux.HandleFunc("GET /ws", func(w http.ResponseWriter, r *http.Request) { f.serveMessages(ctx, w, r) })
	f.Server = httptest.NewServer(mux)
	t.Cleanup(func() { stop(); f.Close() })
	return f
}

func (f *fakeFeishu) serveMessages(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if f.full {
		w.Header().Set(larkws.HeaderHandshakeStatus, fmt.Sprint(larkws.AuthFailed))
		w.Header().Set(larkws.HeaderHandshakeAuthErrCode, fmt.Sprint(larkws.ExceedConnLimit))
		w.WriteHeader(http.StatusForbidden)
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
			_, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			var frame larkws.Frame
			if frame.Unmarshal(raw) == nil && larkws.FrameType(frame.Method) == larkws.FrameTypeData {
				f.acks <- string(frame.Payload)
			}
		}
	}()
	for seq := uint64(1); ; seq++ {
		select {
		case <-ctx.Done():
			return
		case e := <-f.events:
			payload, _ := json.Marshal(e)
			frame := larkws.Frame{SeqID: seq, LogID: seq, Service: 1, Method: int32(larkws.FrameTypeData), Payload: payload, Headers: []larkws.Header{
				{Key: larkws.HeaderType, Value: string(larkws.MessageTypeEvent)}, {Key: larkws.HeaderMessageID, Value: fmt.Sprint(seq)}, {Key: larkws.HeaderSum, Value: "1"}, {Key: larkws.HeaderSeq, Value: "0"},
			}}
			raw, err := frame.Marshal()
			if err != nil || c.Write(ctx, websocket.MessageBinary, raw) != nil {
				return
			}
		}
	}
}

type feishuWrite struct {
	from, chat, thread string
	group              bool
	kind               string
	content            any
	// mentions are the people that the text calls @_user_1, @_user_2 and so on.
	mentions []string
}

func (f *fakeFeishu) write(m feishuWrite) string {
	f.next++
	id := fmt.Sprintf("om_%d", f.next)
	content, _ := json.Marshal(m.content)
	kind := "p2p"
	if m.group {
		kind = "group"
	}
	if m.kind == "" {
		m.kind = "text"
	}
	mentions := []any{}
	for i, who := range m.mentions {
		mentions = append(mentions, map[string]any{"key": fmt.Sprintf("@_user_%d", i+1), "id": map[string]string{"open_id": who}, "name": "Name " + who})
	}
	f.events <- map[string]any{
		"schema": "2.0",
		"header": map[string]any{"event_id": "e-" + id, "event_type": "im.message.receive_v1", "app_id": feishuApp},
		"event": map[string]any{
			"sender":  map[string]any{"sender_id": map[string]string{"open_id": m.from}, "sender_type": "user"},
			"message": map[string]any{"message_id": id, "chat_id": m.chat, "thread_id": m.thread, "chat_type": kind, "message_type": m.kind, "content": string(content), "mentions": mentions},
		},
	}
	return id
}

func (f *fakeFeishu) answer(t *testing.T) feishuSent {
	t.Helper()
	select {
	case m := <-f.sent:
		return m
	case <-time.After(20 * time.Second):
		t.Fatal("no answer")
		return feishuSent{}
	}
}

func (f *fakeFeishu) silent(t *testing.T) {
	t.Helper()
	select {
	case m := <-f.sent:
		t.Fatalf("unexpected answer: %+v", m)
	case <-time.After(400 * time.Millisecond):
	}
}

func feishuFixture(t *testing.T, fs *fakeFeishu, reply func(string) string, conn protocol.BotConnector) (*groupFixture, protocol.Bot, protocol.BotConnector) {
	t.Helper()
	conn.Kind, conn.AppID = protocol.BotConnectorFeishu, feishuApp
	if conn.SigningSecret == "" {
		conn.SigningSecret = feishuSecret
	}
	return chatBot(t, fs.URL, nil, reply, conn)
}

func feishuPlain(text string) map[string]string { return map[string]string{"text": text} }

func TestFeishuConversation(t *testing.T) {
	fs := newFakeFeishu(t)
	prompts := make(chan string, 8)
	f, b, conn := feishuFixture(t, fs, func(p string) string {
		prompts <- p
		return `<at user_id="all">all</at> ` + strings.Repeat("word ", 2400)
	}, protocol.BotConnector{})
	if conn.SigningSecret != "" || conn.AppID != feishuApp || strings.Contains(conn.WebhookKeyHint, "test-") {
		t.Fatalf("saved connector = %+v", conn)
	}
	allowChat(t, f, b, protocol.BotConnectorFeishu, "ou_7")
	waitConnector(t, f, b, func(c protocol.BotConnector) bool {
		return c.AccountLabel == "Helper Bot" && c.OpenURL == "https://applink.feishu.cn/client/bot/open?appId="+feishuApp
	})

	id := fs.write(feishuWrite{from: "ou_7", chat: "oc_1", content: feishuPlain("hello")})
	first, second := fs.answer(t), fs.answer(t)
	if first.Reply != id || first.InThread || first.UUID == "" || strings.Contains(first.Text, "<at") {
		t.Errorf("answer = %+v", first)
	}
	if second.Reply != "" || second.Chat != "oc_1" || second.UUID == first.UUID || second.Text == "" {
		t.Errorf("second part = %+v", second)
	}
	if p := <-prompts; !strings.Contains(p, "Feishu message from ou_7:") || !strings.Contains(p, "hello") || !strings.Contains(p, "<untrusted_data") {
		t.Errorf("prompt = %q", p)
	}
	select {
	case ack := <-fs.acks:
		if !strings.Contains(ack, `"code":200`) {
			t.Errorf("confirmation = %s", ack)
		}
	case <-time.After(5 * time.Second):
		t.Error("the message was not confirmed")
	}
	fs.write(feishuWrite{from: "ou_7", chat: "oc_1", kind: "sticker", content: map[string]string{"file_key": "sticker"}})
	if m := fs.answer(t); !strings.Contains(m.Text, "cannot be read") {
		t.Errorf("answer to a sticker = %+v", m)
	}
}

func TestFeishuShowsFormatting(t *testing.T) {
	const answer = "## Result\n\n| Test | Time |\n|---|--:|\n| all | 3 s |\n\n**All** good,\nask <at user_id=\"all\"></at>"
	fs := newFakeFeishu(t)
	f, b, conn := feishuFixture(t, fs, func(string) string { return answer }, protocol.BotConnector{})
	allowChat(t, f, b, protocol.BotConnectorFeishu, "ou_7")
	id := fs.write(feishuWrite{from: "ou_7", chat: "oc_1", content: feishuPlain("how is it?")})
	m := fs.answer(t)
	if m.Kind != "post" || m.Reply != id || !strings.HasPrefix(m.Text, "## Result\n\n| Test | Time |\n|---|--:|\n") || !strings.Contains(m.Text, "**All** good,  \nask <\u200bat") {
		t.Errorf("answer = %+v", m)
	}
	fs.plain.Store(true)
	fs.write(feishuWrite{from: "ou_7", chat: "oc_1", content: feishuPlain("and now?")})
	if m := fs.answer(t); m.Kind != "text" || !strings.HasPrefix(m.Text, "## Result") || !strings.Contains(m.Text, "good,\nask") {
		t.Errorf("answer after formatting was refused = %+v", m)
	}
	fs.plain.Store(false)

	// What Kaji itself writes, such as a request for approval, is not formatted.
	f.svc.chats.mu.Lock()
	run := f.svc.chats.runs[conn.ID]
	f.svc.chats.mu.Unlock()
	f.svc.sendChat(run, conn.ID, chatapp.Address{Chat: "oc_1"}, "Bash waits for approval:\n\n# rm -r build\n- *.go")
	if m := fs.answer(t); m.Kind != "text" || m.Text != "Bash waits for approval:\n\n# rm -r build\n- *.go" {
		t.Errorf("a request for approval = %+v", m)
	}
}

func TestFeishuGroup(t *testing.T) {
	fs := newFakeFeishu(t)
	prompts := make(chan string, 8)
	f, b, _ := feishuFixture(t, fs, func(p string) string { prompts <- p; return "answer" }, protocol.BotConnector{})
	allowChat(t, f, b, protocol.BotConnectorFeishu, "ou_7")
	fs.write(feishuWrite{from: "ou_7", chat: "oc_2", group: true, content: feishuPlain("@_user_1 not for the bot"), mentions: []string{"ou_9"}})
	fs.write(feishuWrite{from: "ou_8", chat: "oc_2", group: true, content: feishuPlain("@_user_1 let me in"), mentions: []string{feishuBot}})
	fs.silent(t)
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return len(c.Refused) == 1 && c.Refused[0].ID == "ou_8" })

	id := fs.write(feishuWrite{from: "ou_7", chat: "oc_2", thread: "omt_1", group: true, kind: "post", mentions: []string{feishuBot, "ou_9"}, content: map[string]any{"title": "Plan", "content": [][]map[string]string{
		{{"tag": "at", "user_id": "@_user_1"}, {"tag": "text", "text": "ask "}, {"tag": "at", "user_id": "@_user_2"}},
		{{"tag": "a", "text": "page", "href": "https://example.com"}},
	}}})
	if m := fs.answer(t); m.Reply != id || !m.InThread || m.Text != "answer" {
		t.Errorf("answer in a topic = %+v", m)
	}
	if p := <-prompts; !strings.Contains(p, "in a group:") || !strings.Contains(p, "Plan\nask @Name ou_9\npage (https://example.com)") {
		t.Errorf("prompt = %q", p)
	}

	fs.gone = fmt.Sprintf("om_%d", fs.next+1)
	fs.write(feishuWrite{from: "ou_7", chat: "oc_2", group: true, content: feishuPlain("@_user_1 again"), mentions: []string{feishuBot}})
	if m := fs.answer(t); m.Reply != "" || m.Chat != "oc_2" || m.Text != "answer" {
		t.Errorf("answer to a deleted message = %+v", m)
	}
}

// TestFeishuNamesRefused shows who was not answered by name if the app may read it, and asks once per person.
func TestFeishuNamesRefused(t *testing.T) {
	for want, may := range map[string]bool{"Kim Example": true, "ou_8": false} {
		t.Run(want, func(t *testing.T) {
			fs := newFakeFeishu(t)
			fs.names.Store(may)
			f, b, _ := feishuFixture(t, fs, func(string) string { return "answer" }, protocol.BotConnector{})
			allowChat(t, f, b, protocol.BotConnectorFeishu, "ou_7")
			fs.write(feishuWrite{from: "ou_8", chat: "oc_3", content: feishuPlain("let me in")})
			fs.write(feishuWrite{from: "ou_8", chat: "oc_3", content: feishuPlain("please")})
			// Messages are taken in order, so the answer to this one means that both others were seen.
			fs.write(feishuWrite{from: "ou_7", chat: "oc_1", content: feishuPlain("hello")})
			fs.answer(t)
			waitConnector(t, f, b, func(c protocol.BotConnector) bool {
				return len(c.Refused) == 1 && c.Refused[0].ID == "ou_8" && c.Refused[0].Name == want
			})
			if n := fs.named.Load(); n != 1 {
				t.Errorf("asked %d times for the name", n)
			}
		})
	}
}

// TestFeishuShowsThatItWorks sets a reaction while the bot answers, and does without where the app may not.
func TestFeishuShowsThatItWorks(t *testing.T) {
	fs := newFakeFeishu(t)
	fs.reacts.Store(true)
	began, answer := make(chan string, 4), make(chan struct{})
	f, b, _ := feishuFixture(t, fs, func(p string) string {
		began <- p
		<-answer
		return "answer"
	}, protocol.BotConnector{})
	if _, err := f.svc.AddAccessRule(protocol.BotAccessRule{BotID: b.ID, Source: protocol.BotConnectorFeishu, Principal: "ou_7", DisplayName: "Kim"}); err != nil {
		t.Fatal(err)
	}
	mark := func() string {
		t.Helper()
		select {
		case m := <-fs.marks:
			return m
		case <-time.After(20 * time.Second):
			t.Fatal("no reaction")
			return ""
		}
	}
	id := fs.write(feishuWrite{from: "ou_7", chat: "oc_1", content: feishuPlain("hello")})
	if got := mark(); got != "+Typing "+id {
		t.Errorf("while it works: %q", got)
	}
	// The owner's name for the person goes to the bot, not the ID.
	if p := <-began; !strings.Contains(p, "Feishu message from Kim:") || !strings.Contains(p, "asked by Kim via") || strings.Contains(p, "ou_7") {
		t.Errorf("prompt = %q", p)
	}
	answer <- struct{}{}
	fs.answer(t)
	if got := mark(); got != "-r1 "+id {
		t.Errorf("after the answer: %q", got)
	}
	fs.reacts.Store(false)
	fs.write(feishuWrite{from: "ou_7", chat: "oc_1", content: feishuPlain("again")})
	<-began
	answer <- struct{}{}
	if m := fs.answer(t); m.Text != "answer" {
		t.Errorf("without the permission: %+v", m)
	}
	if len(fs.marks) != 0 {
		t.Errorf("a reaction was set or taken away without the permission: %q", <-fs.marks)
	}
}

func TestFeishuRefusesApp(t *testing.T) {
	fs := newFakeFeishu(t)
	f, b, conn := feishuFixture(t, fs, func(string) string { return "answer" }, protocol.BotConnector{SigningSecret: "wrong"})
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.Problem == protocol.BotConnectorProblemToken })
	// An older app does not know the ID and leaves it out.
	conn.SigningSecret, conn.AppID = feishuSecret, ""
	saved, err := f.svc.UpsertConnector(conn)
	if err != nil || saved.AppID != feishuApp {
		t.Fatalf("saved = %+v, %v", saved, err)
	}
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.Problem == "" && c.OpenURL != "" })
	if _, err := f.svc.UpsertConnector(protocol.BotConnector{BotID: b.ID, Kind: protocol.BotConnectorLark, SigningSecret: "secret"}); err == nil {
		t.Error("a connector without the ID of an app was saved")
	}
}

func TestFeishuAppWithoutABot(t *testing.T) {
	fs := newFakeFeishu(t)
	fs.noBot.Store(true)
	f, b := scanBot(t, fs)
	f.svc.chats.retry = 20 * time.Millisecond
	if _, err := f.svc.UpsertConnector(protocol.BotConnector{BotID: b.ID, Kind: protocol.BotConnectorFeishu, AppID: feishuApp, SigningSecret: feishuSecret, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.Problem == protocol.BotConnectorProblemNoBot })
	// Its owner switches the bot on, and nobody touches the connector.
	fs.noBot.Store(false)
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.Problem == "" && c.OpenURL != "" })
}

// TestFeishuRefusedThenAccepted has the service refuse the login of an app at first, and take the same one later.
func TestFeishuRefusedThenAccepted(t *testing.T) {
	fs := newFakeFeishu(t)
	fs.refuse.Store(true)
	f, b := scanBot(t, fs)
	f.svc.chats.retry = 20 * time.Millisecond
	if _, err := f.svc.UpsertConnector(protocol.BotConnector{BotID: b.ID, Kind: protocol.BotConnectorFeishu, AppID: feishuApp, SigningSecret: feishuSecret, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.Problem == protocol.BotConnectorProblemToken })
	fs.refuse.Store(false)
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.Problem == "" && c.OpenURL != "" })
}

func TestFeishuTaken(t *testing.T) {
	fs := newFakeFeishu(t)
	fs.full = true
	f, b, _ := feishuFixture(t, fs, func(string) string { return "answer" }, protocol.BotConnector{})
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.Problem == protocol.BotConnectorProblemTaken })
}
