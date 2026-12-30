//go:build !js

package chatapp

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/open-dingtalk/dingtalk-stream-sdk-go/chatbot"
	"github.com/open-dingtalk/dingtalk-stream-sdk-go/client"
)

const (
	dingtalkHome = "https://api.dingtalk.com"
	// dingtalkStore takes the files of messages.
	dingtalkStore = "https://oapi.dingtalk.com"
	// dingtalkLimit stays below the 20,000 bytes that DingTalk takes in one message, also for Chinese.
	dingtalkLimit   = 5000
	dingtalkTitle   = 60
	dingtalkTimeout = 30 * time.Second
	// dingtalkEarly is how long before its end a token or an answer address is no longer used.
	dingtalkEarly = time.Minute
	// dingtalkBusy is DingTalk's code for too many messages in a minute.
	dingtalkBusy = 130101
)

type dingtalk struct {
	id, secret, server string
	http               *http.Client

	mu           sync.Mutex
	token        string
	tokenExpires time.Time
	// replies are per conversation the address under which DingTalk takes answers for a while after a message.
	replies map[string]dingtalkReply
}

type dingtalkReply struct {
	url     string
	expires time.Time
}

// NewDingTalk is the robot of an app from the DingTalk developer console. server replaces the address of DingTalk, for tests.
func NewDingTalk(clientID, secret, server string) App {
	if server == "" {
		server = dingtalkHome
	}
	return &dingtalk{id: clientID, secret: secret, server: server, http: &http.Client{Timeout: dingtalkTimeout}, replies: map[string]dingtalkReply{}}
}

func (d *dingtalk) Listen(ctx context.Context, ready func(Account), got func(Message)) error {
	// The library does not say why it was turned away, so the token comes first.
	if err := untilAnswered(ctx, func() error {
		_, err := d.accessToken(ctx)
		return err
	}, dingtalkRefusal); err != nil || ctx.Err() != nil {
		return err
	}
	take, stop := inOrder(ctx, got)
	defer stop()
	stream := client.NewStreamClient(
		client.WithAppCredential(client.NewAppCredentialConfig(d.id, d.secret)),
		client.WithOpenApiHost(d.server),
	)
	stream.RegisterChatBotCallbackRouter(func(_ context.Context, in *chatbot.BotCallbackDataModel) ([]byte, error) {
		if m, ok := dingtalkMessage(in); ok {
			m.Files = d.files(in)
			d.keepReply(m.Chat, in.SessionWebhook, time.UnixMilli(in.SessionWebhookExpiredTime))
			take(m)
		}
		return nil, nil
	})
	defer stream.Close()
	if err := untilAnswered(ctx, func() error { return stream.Start(ctx) }, func(error) error { return nil }); err != nil || ctx.Err() != nil {
		return err
	}
	// DingTalk tells neither the name of the robot nor a page for it.
	ready(Account{})
	// The library connects again by itself.
	<-ctx.Done()
	return nil
}

func dingtalkMessage(in *chatbot.BotCallbackDataModel) (Message, bool) {
	person := in.SenderStaffId
	if person == "" {
		// People from another company have no staff ID.
		person = in.SenderId
	}
	if person == "" || in.ConversationId == "" {
		return Message{}, false
	}
	out := Message{
		Address: Address{Chat: in.ConversationId, Message: in.MsgId},
		From:    Person{ID: person, Name: in.SenderNick},
	}
	if in.ConversationType == "1" {
		// Outside of the time for answers a private message goes to a person, not to a conversation. A colon would break the reference of the message.
		if !strings.Contains(in.SenderStaffId, ":") {
			out.Thread = in.SenderStaffId
		}
	} else {
		// DingTalk hands on only what mentions the robot, and takes the mention out of the text.
		if out.Place = in.ConversationTitle; out.Place == "" {
			out.Place = "a group"
		}
	}
	out.Text = strings.TrimSpace(in.Text.Content)
	if in.Msgtype == "richText" {
		out.Text = dingtalkRichText(in.Content)
	}
	return out, true
}

// files are the files of a message, which DingTalk gives for a code.
func (d *dingtalk) files(in *chatbot.BotCallbackDataModel) []File {
	raw, err := jsonv2.Marshal(in.Content, chatappJSONOpts)
	if err != nil {
		return nil
	}
	type part struct {
		Type         string `json:"type"`
		DownloadCode string `json:"downloadCode"`
	}
	var body struct {
		part
		FileName    string `json:"fileName"`
		Recognition string `json:"recognition"`
		RichText    []part `json:"richText"`
	}
	_ = jsonv2.Unmarshal(raw, &body, chatappJSONOpts)
	file := func(code, name, mimeType string) File {
		return File{Name: name, MimeType: mimeType, open: func(ctx context.Context) (io.ReadCloser, error) { return d.openFile(ctx, code) }}
	}
	var out []File
	switch in.Msgtype {
	case "picture":
		out = append(out, file(body.DownloadCode, "photo", ""))
	case "audio":
		voice := file(body.DownloadCode, "voice", "")
		voice.Voice, voice.Text = true, strings.TrimSpace(body.Recognition)
		out = append(out, voice)
	case "video":
		out = append(out, file(body.DownloadCode, "video.mp4", "video/mp4"))
	case "file":
		out = append(out, file(body.DownloadCode, body.FileName, ""))
	case "richText":
		for _, p := range body.RichText {
			if p.Type == "picture" && p.DownloadCode != "" {
				out = append(out, file(p.DownloadCode, "photo", ""))
			}
		}
	}
	return out
}

func (d *dingtalk) openFile(ctx context.Context, code string) (io.ReadCloser, error) {
	var out struct {
		URL string `json:"downloadUrl"`
	}
	if err := d.withToken(ctx, func(token string) error {
		return d.call(ctx, d.server+"/v1.0/robot/messageFiles/download", token, map[string]string{"downloadCode": code, "robotCode": d.id}, &out)
	}); err != nil {
		return nil, err
	}
	u, err := url.Parse(out.URL)
	if err != nil || u.Scheme != "https" && !d.trusted(u) {
		return nil, errors.New("the service gave no address for the file")
	}
	return openAddress(ctx, out.URL)
}

// SendFile puts the file into DingTalk's store and sends it as the robot, because the address for answers takes only text.
func (d *dingtalk) SendFile(ctx context.Context, to Address, file Upload) error {
	return withRetry(ctx, func() error {
		kind, key := "file", "sampleFile"
		if file.picture() {
			kind, key = "image", "sampleImageMsg"
		}
		id, err := d.upload(ctx, kind, file)
		if err != nil {
			return err
		}
		param := map[string]string{"photoURL": id}
		if kind == "file" {
			ext := strings.TrimPrefix(strings.ToLower(path.Ext(file.Name)), ".")
			param = map[string]string{"mediaId": id, "fileName": file.Name, "fileType": cmp.Or(ext, "file")}
		}
		return d.sendAsRobot(ctx, to, key, param)
	}, dingtalkAgain)
}

func (d *dingtalk) upload(ctx context.Context, kind string, file Upload) (string, error) {
	var form bytes.Buffer
	w := multipart.NewWriter(&form)
	part, err := w.CreateFormFile("media", file.Name)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(file.Data); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	store := d.server
	if store == dingtalkHome {
		store = dingtalkStore
	}
	var out struct {
		ID string `json:"media_id"`
	}
	if err := d.withToken(ctx, func(token string) error {
		address := store + "/media/upload?" + url.Values{"access_token": {token}, "type": {kind}}.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(form.Bytes()))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", w.FormDataContentType())
		return d.do(req, &out)
	}); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", errors.New("the service did not take the file")
	}
	return out.ID, nil
}

func dingtalkRichText(content any) string {
	raw, err := jsonv2.Marshal(content, chatappJSONOpts)
	if err != nil {
		return ""
	}
	var body struct {
		RichText []struct {
			Text string `json:"text"`
		} `json:"richText"`
	}
	_ = jsonv2.Unmarshal(raw, &body, chatappJSONOpts)
	var text strings.Builder
	for _, part := range body.RichText {
		text.WriteString(part.Text)
	}
	return strings.TrimSpace(text.String())
}

// keepReply remembers where answers go. An address outside of DingTalk is not used, because it would receive what the bot says.
func (d *dingtalk) keepReply(chat, address string, expires time.Time) {
	u, err := url.Parse(address)
	if err != nil || !d.trusted(u) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, r := range d.replies {
		if time.Now().After(r.expires) {
			delete(d.replies, id)
		}
	}
	d.replies[chat] = dingtalkReply{url: address, expires: expires}
}

func (d *dingtalk) trusted(u *url.URL) bool {
	if u.Scheme == "https" && strings.HasSuffix(u.Hostname(), ".dingtalk.com") {
		return true
	}
	own, err := url.Parse(d.server)
	return err == nil && u.Scheme == own.Scheme && u.Host == own.Host
}

func (d *dingtalk) replyURL(chat string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r := d.replies[chat]; time.Now().Add(dingtalkEarly).Before(r.expires) {
		return r.url
	}
	return ""
}

func (d *dingtalk) Send(ctx context.Context, to Address, text string) error {
	return sendParts(split(text, dingtalkLimit), func(_ int, part string) error {
		return withRetry(ctx, func() error { return d.send(ctx, to, part) }, dingtalkAgain)
	})
}

// SendAnswer sends text with its Markdown. A part that DingTalk would not show whole goes as plain text.
func (d *dingtalk) SendAnswer(ctx context.Context, to Address, text string) error {
	return sendParts(splitMarkdown(text, dingtalkLimit), func(_ int, part string) error {
		if md, title, ok := asMarkdownWithTitle(part, dingtalkShows, dingtalkTitle); ok {
			body := map[string]string{"title": cmp.Or(title, "Kaji"), "text": md}
			err := withRetry(ctx, func() error {
				if address := d.replyURL(to.Chat); address != "" {
					return d.call(ctx, address, "", map[string]any{"msgtype": "markdown", "markdown": body}, nil)
				}
				return d.sendAsRobot(ctx, to, "sampleMarkdown", body)
			}, dingtalkAgain)
			if err == nil {
				return nil
			}
			if later, _ := dingtalkAgain(err); later {
				return err
			}
		}
		return withRetry(ctx, func() error { return d.send(ctx, to, part) }, dingtalkAgain)
	})
}

func (d *dingtalk) send(ctx context.Context, to Address, text string) error {
	if address := d.replyURL(to.Chat); address != "" {
		return d.call(ctx, address, "", map[string]any{"msgtype": "text", "text": map[string]string{"content": text}}, nil)
	}
	return d.sendAsRobot(ctx, to, "sampleText", map[string]string{"content": text})
}

func (d *dingtalk) sendAsRobot(ctx context.Context, to Address, key string, param map[string]string) error {
	values, err := jsonv2.Marshal(param, chatappJSONOpts)
	if err != nil {
		return err
	}
	call, body := "/v1.0/robot/groupMessages/send", map[string]any{"robotCode": d.id, "msgKey": key, "msgParam": string(values)}
	if to.Thread != "" {
		call, body["userIds"] = "/v1.0/robot/oToMessages/batchSend", []string{to.Thread}
	} else {
		body["openConversationId"] = to.Chat
	}
	return d.withToken(ctx, func(token string) error { return d.call(ctx, d.server+call, token, body, nil) })
}

// withToken does a call with the access token, and once more with a new one when the service no longer takes the first.
func (d *dingtalk) withToken(ctx context.Context, call func(token string) error) error {
	token, err := d.accessToken(ctx)
	if err != nil {
		return err
	}
	err = call(token)
	if !dingtalkTokenEnded(err) {
		return err
	}
	d.mu.Lock()
	if d.token == token {
		d.tokenExpires = time.Time{}
	}
	d.mu.Unlock()
	if token, err = d.accessToken(ctx); err != nil {
		return err
	}
	return call(token)
}

// accessToken is the token for calls, which holds for two hours.
func (d *dingtalk) accessToken(ctx context.Context) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if time.Now().Before(d.tokenExpires) {
		return d.token, nil
	}
	var out struct {
		Token   string `json:"accessToken"`
		Expires int    `json:"expireIn"`
	}
	if err := d.call(ctx, d.server+"/v1.0/oauth2/accessToken", "", map[string]string{"appKey": d.id, "appSecret": d.secret}, &out); err != nil {
		return "", err
	}
	if out.Token == "" {
		return "", errors.New("the service gave no token")
	}
	d.token, d.tokenExpires = out.Token, time.Now().Add(time.Duration(out.Expires)*time.Second-dingtalkEarly)
	return d.token, nil
}

// dingtalkError is an answer that refuses a call.
type dingtalkError struct {
	status  int
	code    string
	errcode int
	message string
}

func (e *dingtalkError) Error() string {
	return fmt.Sprintf("the service refused with status %d: %s %s", e.status, e.code, e.message)
}

func (d *dingtalk) call(ctx context.Context, address, token string, body, out any) error {
	raw, err := jsonv2.Marshal(body, chatappJSONOpts)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("x-acs-dingtalk-access-token", token)
	}
	return d.do(req, out)
}

func (d *dingtalk) do(req *http.Request, out any) error {
	resp, err := d.http.Do(req)
	if err != nil {
		// The address of an answer holds a key and is part of the error.
		return withoutAddress(err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	// The two interfaces of DingTalk name a refusal differently.
	var refused struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Errcode int    `json:"errcode"`
		Errmsg  string `json:"errmsg"`
	}
	_ = jsonv2.Unmarshal(answer, &refused, chatappJSONOpts)
	if resp.StatusCode != http.StatusOK || refused.Errcode != 0 {
		return &dingtalkError{status: resp.StatusCode, code: refused.Code, errcode: refused.Errcode, message: refused.Message + refused.Errmsg}
	}
	if out == nil {
		return nil
	}
	return jsonv2.Unmarshal(answer, out, chatappJSONOpts)
}

// dingtalkTokenEnded reports whether a call was refused because of its access token, for which each interface has codes of its own.
func dingtalkTokenEnded(err error) bool {
	refused, ok := errors.AsType[*dingtalkError](err)
	return ok && (refused.status == http.StatusUnauthorized || refused.code == "InvalidAuthentication" || slices.Contains([]int{40001, 40014, 42001}, refused.errcode))
}

func dingtalkRefusal(err error) error {
	if later, _ := dingtalkAgain(err); later {
		return nil
	}
	return fmt.Errorf("%w: %w", ErrToken, err)
}

// dingtalkAgain reports whether a call that failed can work later.
func dingtalkAgain(err error) (bool, time.Duration) {
	refused, ok := errors.AsType[*dingtalkError](err)
	if !ok {
		return true, 0
	}
	if refused.errcode == dingtalkBusy {
		return true, time.Minute
	}
	return refused.status == http.StatusTooManyRequests || refused.status >= 500 || strings.Contains(refused.code, "Throttling"), 0
}

// Typing does nothing: DingTalk has no sign for it.
func (d *dingtalk) Typing(context.Context, Address) error { return errNoTyping }
