//go:build !js

package chatapp

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	"github.com/larksuite/oapi-sdk-go/v3/scene/registration"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
	"github.com/tidwall/gjson"
	"github.com/yuin/goldmark/ast"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var chatappJSONOpts = jsonv1.DefaultOptionsV1()

const (
	// feishuLimit keeps a message readable. Feishu itself takes 150 KB.
	feishuLimit = 10_000
	// feishuPicture is the largest picture Feishu takes as one.
	feishuPicture = 10 << 20
	feishuTimeout = 30 * time.Second
)

// Codes of Feishu's answers.
const (
	feishuBadApp     = 10003
	feishuBadSecret  = 10014
	feishuNoBot      = 11205
	feishuTooMany    = 99991400
	feishuChatBusy   = 230020
	feishuGone       = 230011
	feishuInternal   = 1500
	feishuInternalIM = 230049
)

type feishu struct {
	id, secret, server string
	page               string
	config             *larkcore.Config
	im                 *larkim.V1
}

// NewFeishu is the bot of an app from the Feishu developer console. server replaces the address of Feishu, for tests.
func NewFeishu(appID, secret, server string) App {
	return newFeishu(appID, secret, server, lark.FeishuBaseUrl, "https://applink.feishu.cn")
}

// NewLark is the same for Lark, the service outside of China, which has its own accounts.
func NewLark(appID, secret, server string) App {
	return newFeishu(appID, secret, server, lark.LarkBaseUrl, "https://applink.larksuite.com")
}

func newFeishu(appID, secret, server, home, links string) App {
	if server == "" {
		server = home
	}
	config := &larkcore.Config{
		BaseUrl: server, AppId: appID, AppSecret: secret, AppType: larkcore.AppTypeSelfBuilt, EnableTokenCache: true,
		HttpClient: &http.Client{Timeout: feishuTimeout}, Logger: quietLark{}, LogLevel: larkcore.LogLevelError,
	}
	larkcore.NewSerialization(config)
	return &feishu{
		id: appID, secret: secret, server: server, config: config, im: larkim.New(config),
		page: links + "/client/bot/open?appId=" + url.QueryEscape(appID),
	}
}

// FeishuApp is an app that Feishu or Lark made for a bot.
type FeishuApp struct {
	ID, Secret string
	// Lark tells the accounts of Lark from those of Feishu. None comes for now: see https://github.com/larksuite/cli/issues/2873.
	Lark bool
}

var (
	// ErrAppDenied means that the user, or the company of the account, refused to make the app.
	ErrAppDenied = errors.New("the app was refused in Feishu or Lark")
	// ErrAppExpired means that nobody confirmed the app in time.
	ErrAppExpired = errors.New("nobody confirmed the app in time")
)

// RegisterFeishu makes an app for a bot called name, with everything the bot needs already switched on, and waits until the user confirmed it on the page that shown gets. One page serves the accounts of Feishu and of Lark. It waits no longer than ten minutes, because the SDK reads expire_in while the service sends expires_in, which is an hour. server replaces the address of both, for tests.
func RegisterFeishu(ctx context.Context, name, server string, shown func(page string, valid time.Duration)) (FeishuApp, error) {
	made, err := registration.RegisterApp(ctx, &registration.Options{
		Source: "kaji", Domain: server, LarkDomain: server, CreateOnly: true,
		AppPreset: &registration.AppPreset{Name: name},
		Addons: &registration.AppAddons{
			Scopes: registration.AppAddonsScopes{Tenant: protocol.FeishuAppScopes},
			Events: registration.AppAddonsEvents{Items: registration.AppAddonsEventItems{Tenant: protocol.FeishuAppEvents}},
		},
		OnQRCode: func(info *registration.QRCodeInfo) { shown(info.URL, time.Duration(info.ExpireIn)*time.Second) },
	})
	if err != nil {
		if _, ok := errors.AsType[*registration.AccessDeniedError](err); ok {
			return FeishuApp{}, ErrAppDenied
		}
		if _, ok := errors.AsType[*registration.ExpiredError](err); ok || ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return FeishuApp{}, ErrAppExpired
		}
		return FeishuApp{}, err
	}
	return FeishuApp{ID: made.ClientID, Secret: made.ClientSecret, Lark: made.UserInfo != nil && made.UserInfo.TenantBrand == "lark"}, nil
}

// quietLark drops what the library logs, which holds the messages of the chats.
type quietLark struct{}

func (quietLark) Debug(context.Context, ...any) {}
func (quietLark) Info(context.Context, ...any)  {}
func (quietLark) Warn(context.Context, ...any)  {}
func (quietLark) Error(context.Context, ...any) {}

type feishuAccount struct {
	Name   string `json:"app_name"`
	OpenID string `json:"open_id"`
}

func (f *feishu) Listen(ctx context.Context, ready func(Account), got func(Message)) error {
	var me feishuAccount
	if err := untilAnswered(ctx, func() (err error) {
		me, err = f.account(ctx)
		return err
	}, feishuRefusal); err != nil || ctx.Err() != nil {
		return err
	}
	// Feishu sends a message again when it was not confirmed within three seconds.
	take, stop := inOrder(ctx, got)
	defer stop()
	events := dispatcher.NewEventDispatcher("", "").OnP2MessageReceiveV1(func(_ context.Context, e *larkim.P2MessageReceiveV1) error {
		if m, ok := feishuMessage(e, me.OpenID); ok {
			m.Files = f.files(m.Message, larkcore.StringValue(e.Event.Message.MessageType), larkcore.StringValue(e.Event.Message.Content))
			take(m)
		}
		return nil
	})
	events.InitConfig(larkevent.WithLogger(quietLark{}))
	connected := func() { ready(Account{Name: me.Name, URL: f.page}) }
	client := larkws.NewClient(f.id, f.secret,
		larkws.WithDomain(f.server),
		larkws.WithLogger(quietLark{}),
		larkws.WithEventHandler(events),
		larkws.WithOnReady(connected),
		larkws.WithOnReconnected(connected),
	)
	// It connects again by itself until ctx ends, except when Feishu refused the app.
	err := client.Start(ctx)
	if ctx.Err() != nil {
		return nil
	}
	if refused, ok := errors.AsType[*larkws.ClientError](err); ok {
		// AuthFailed comes only with too many connections of one app.
		if refused.Code == larkws.AuthFailed || refused.Code == larkws.ExceedConnLimit {
			return ErrTaken
		}
		return fmt.Errorf("%w: %w", ErrToken, err)
	}
	return err
}

// account asks who the bot is. Only its ID tells whether a message in a group mentions it.
func (f *feishu) account(ctx context.Context) (feishuAccount, error) {
	resp, err := larkcore.Request(ctx, &larkcore.ApiReq{
		HttpMethod: http.MethodGet, ApiPath: "/open-apis/bot/v3/info",
		SupportedAccessTokenTypes: []larkcore.AccessTokenType{larkcore.AccessTokenTypeTenant},
	}, f.config)
	if err != nil {
		return feishuAccount{}, err
	}
	var out struct {
		larkcore.CodeError
		Bot feishuAccount `json:"bot"`
	}
	if err := jsonv2.Unmarshal(resp.RawBody, &out, chatappJSONOpts); err != nil {
		return feishuAccount{}, fmt.Errorf("the service answered with status %d", resp.StatusCode)
	}
	if out.Code != 0 {
		return feishuAccount{}, out.CodeError
	}
	return out.Bot, nil
}

func feishuRefusal(err error) error {
	if refused, ok := errors.AsType[larkcore.CodeError](err); ok && refused.Code == feishuNoBot {
		return fmt.Errorf("%w: %w", ErrNoBot, err)
	} else if ok && !feishuLater(refused.Code) {
		return fmt.Errorf("%w: %w", ErrToken, err)
	}
	return nil
}

func feishuLater(code int) bool {
	switch code {
	case feishuTooMany, feishuChatBusy, feishuInternal, feishuInternalIM:
		return true
	}
	return false
}

func feishuMessage(e *larkim.P2MessageReceiveV1, me string) (Message, bool) {
	if e == nil || e.Event == nil || e.Event.Message == nil || e.Event.Sender == nil || e.Event.Sender.SenderId == nil {
		return Message{}, false
	}
	m, from := e.Event.Message, larkcore.StringValue(e.Event.Sender.SenderId.OpenId)
	if from == "" || larkcore.StringValue(e.Event.Sender.SenderType) != "user" {
		return Message{}, false
	}
	out := Message{
		Address: Address{Chat: larkcore.StringValue(m.ChatId), Thread: larkcore.StringValue(m.ThreadId), Message: larkcore.StringValue(m.MessageId)},
		From:    Person{ID: from},
	}
	mentioned := false
	var names []string
	// From the last one, because @_user_1 is also the start of @_user_10.
	for _, who := range slices.Backward(m.Mentions) {
		name := "@" + larkcore.StringValue(who.Name)
		if who.Id != nil && me != "" && larkcore.StringValue(who.Id.OpenId) == me {
			mentioned, name = true, ""
		}
		names = append(names, larkcore.StringValue(who.Key), name)
	}
	if larkcore.StringValue(m.ChatType) != "p2p" {
		if !mentioned {
			return Message{}, false
		}
		out.Place = "a group"
	}
	text := feishuText(larkcore.StringValue(m.MessageType), larkcore.StringValue(m.Content))
	out.Text = strings.TrimSpace(strings.NewReplacer(names...).Replace(text))
	return out, true
}

// feishuText is the text of a plain or a formatted message, and empty for every other kind.
func feishuText(kind, content string) string {
	switch kind {
	case "text":
		if res := gjson.Get(content, "text"); res.Type == gjson.String {
			return res.Str
		}
		var body struct {
			Text string `json:"text"`
		}
		_ = jsonv2.Unmarshal([]byte(content), &body, chatappJSONOpts)
		return body.Text
	case "post":
		var body struct {
			Title   string `json:"title"`
			Content [][]struct {
				Tag    string `json:"tag"`
				Text   string `json:"text"`
				Href   string `json:"href"`
				UserID string `json:"user_id"`
			} `json:"content"`
		}
		_ = jsonv2.Unmarshal([]byte(content), &body, chatappJSONOpts)
		var out strings.Builder
		out.Grow(len(content))
		out.WriteString(body.Title)
		for _, parts := range body.Content {
			out.WriteByte('\n')
			for _, p := range parts {
				switch p.Tag {
				case "at":
					out.WriteString(p.UserID)
				case "a":
					out.WriteString(p.Text)
					out.WriteString(" (")
					out.WriteString(p.Href)
					out.WriteByte(')')
				default:
					out.WriteString(p.Text)
				}
			}
		}
		return out.String()
	}
	return ""
}

// SenderName needs the permission to read messages again, which files need too. In a group Feishu wants a further one, without which this fails.
func (f *feishu) SenderName(ctx context.Context, message string) (string, error) {
	resp, err := f.im.Message.Get(ctx, larkim.NewGetMessageReqBuilder().MessageId(message).UserIdType(larkim.UserIdTypeOpenId).WithSenderName(true).Build())
	if err != nil {
		return "", err
	}
	if !resp.Success() {
		return "", resp.CodeError
	}
	if resp.Data == nil || len(resp.Data.Items) == 0 || resp.Data.Items[0].Sender == nil {
		return "", nil
	}
	return larkcore.StringValue(resp.Data.Items[0].Sender.SenderName), nil
}

// files are the files of a message by what its content names.
func (f *feishu) files(message, kind, content string) []File {
	file := func(key, sort, name, mimeType string) File {
		return File{Name: name, MimeType: mimeType, open: func(ctx context.Context) (io.ReadCloser, error) {
			resp, err := f.im.MessageResource.Get(ctx, larkim.NewGetMessageResourceReqBuilder().MessageId(message).FileKey(key).Type(sort).Build())
			if err != nil {
				return nil, err
			}
			if !resp.Success() || resp.File == nil {
				return nil, resp.CodeError
			}
			return io.NopCloser(resp.File), nil
		}}
	}
	var body struct {
		ImageKey string `json:"image_key"`
		FileKey  string `json:"file_key"`
		FileName string `json:"file_name"`
		Content  [][]struct {
			ImageKey string `json:"image_key"`
			FileKey  string `json:"file_key"`
		} `json:"content"`
	}
	_ = jsonv2.Unmarshal([]byte(content), &body, chatappJSONOpts)
	var out []File
	switch {
	case kind == "image" && body.ImageKey != "":
		out = append(out, file(body.ImageKey, "image", "photo", ""))
	case kind == "audio" && body.FileKey != "":
		voice := file(body.FileKey, "file", "voice.ogg", audioType)
		voice.Voice = true
		out = append(out, voice)
	case kind == "file" && body.FileKey != "", kind == "media" && body.FileKey != "":
		out = append(out, file(body.FileKey, "file", body.FileName, ""))
	case kind == "post":
		for _, parts := range body.Content {
			for _, p := range parts {
				// A video has the key of its first picture as well.
				if p.FileKey != "" {
					out = append(out, file(p.FileKey, "file", "video.mp4", "video/mp4"))
				} else if p.ImageKey != "" {
					out = append(out, file(p.ImageKey, "image", "photo", ""))
				}
			}
		}
	}
	return out
}

func (f *feishu) SendFile(ctx context.Context, to Address, file Upload) error {
	var kind string
	var content map[string]string
	if err := withRetry(ctx, func() error {
		if file.picture() && len(file.Data) <= feishuPicture {
			resp, err := f.im.Image.Create(ctx, larkim.NewCreateImageReqBuilder().Body(
				larkim.NewCreateImageReqBodyBuilder().ImageType(larkim.CreateImageImageTypeMessage).Image(file.reader()).Build(),
			).Build())
			if err != nil {
				return err
			}
			if !resp.Success() || resp.Data == nil {
				return resp.CodeError
			}
			kind, content = larkim.MsgTypeImage, map[string]string{"image_key": larkcore.StringValue(resp.Data.ImageKey)}
			return nil
		}
		resp, err := f.im.File.Create(ctx, larkim.NewCreateFileReqBuilder().Body(
			larkim.NewCreateFileReqBodyBuilder().FileType(feishuFileType(file.Name)).FileName(file.Name).File(file.reader()).Build(),
		).Build())
		if err != nil {
			return err
		}
		if !resp.Success() || resp.Data == nil {
			return resp.CodeError
		}
		kind, content = larkim.MsgTypeFile, map[string]string{"file_key": larkcore.StringValue(resp.Data.FileKey)}
		return nil
	}, feishuAgain); err != nil {
		return err
	}
	return f.sendContent(ctx, to, kind, content, to.Thread != "")
}

// feishuFileType is the kind Feishu shows a file as.
func feishuFileType(name string) string {
	switch ext := strings.TrimPrefix(strings.ToLower(path.Ext(name)), "."); ext {
	case "pdf", "doc", "xls", "ppt", "mp4":
		return ext
	case "docx", "xlsx", "pptx":
		return ext[:3]
	}
	return larkim.CreateFileFileTypeStream
}

// feishuTag is how a text calls a person or everybody, which an answer must not do.
var feishuTag = regexp.MustCompile(`(?i)<(/?at\b)`)

func escapeFeishuTags(text string) string {
	if strings.IndexByte(text, '<') < 0 {
		return text
	}
	return feishuTag.ReplaceAllString(text, "<\u200b$1")
}

func (f *feishu) Send(ctx context.Context, to Address, text string) error {
	return sendParts(split(escapeFeishuTags(text), feishuLimit), func(i int, part string) error {
		return f.sendText(ctx, to, part, i == 0)
	})
}

// sendText sends one plain message. Only a reply stays in a topic. Elsewhere the first part says what it answers.
func (f *feishu) sendText(ctx context.Context, to Address, text string, first bool) error {
	return f.sendContent(ctx, to, larkim.MsgTypeText, map[string]string{"text": text}, first || to.Thread != "")
}

// SendAnswer sends text with its Markdown, which Feishu shows in a message of the kind "post". A part without any, or with something Feishu does not show, goes as plain text.
func (f *feishu) SendAnswer(ctx context.Context, to Address, text string) error {
	return sendParts(splitMarkdown(escapeFeishuTags(text), feishuLimit), func(i int, part string) error {
		if md, ok := asMarkdown(part, func(ast.Node, []byte) bool { return true }); ok {
			body := map[string]any{"zh_cn": map[string]any{"content": [][]map[string]string{{{"tag": "md", "text": md}}}}}
			err := f.sendContent(ctx, to, larkim.MsgTypePost, body, i == 0 || to.Thread != "")
			if err == nil {
				return nil
			}
			if later, _ := feishuAgain(err); later {
				return err
			}
		}
		return f.sendText(ctx, to, part, i == 0)
	})
}

// sendContent sends one message, as an answer to the one in to when asReply is set and that one still exists.
func (f *feishu) sendContent(ctx context.Context, to Address, kind string, body any, asReply bool) error {
	asReply = asReply && to.Message != ""
	content, err := jsonv2.Marshal(body, chatappJSONOpts)
	if err != nil {
		return err
	}
	// The same one again lets Feishu drop a message that arrived although the call failed.
	once := rand.Text()
	reply := func() error {
		resp, err := f.im.Message.Reply(ctx, larkim.NewReplyMessageReqBuilder().MessageId(to.Message).Body(
			larkim.NewReplyMessageReqBodyBuilder().MsgType(kind).Content(string(content)).ReplyInThread(to.Thread != "").Uuid(once).Build(),
		).Build())
		if err == nil && !resp.Success() {
			err = resp.CodeError
		}
		return err
	}
	write := func() error {
		resp, err := f.im.Message.Create(ctx, larkim.NewCreateMessageReqBuilder().ReceiveIdType(larkim.CreateMessageV1ReceiveIDTypeChatId).Body(
			larkim.NewCreateMessageReqBodyBuilder().ReceiveId(to.Chat).MsgType(kind).Content(string(content)).Uuid(once).Build(),
		).Build())
		if err == nil && !resp.Success() {
			err = resp.CodeError
		}
		return err
	}
	if asReply {
		err := withRetry(ctx, reply, feishuAgain)
		if refused, ok := errors.AsType[larkcore.CodeError](err); !ok || refused.Code != feishuGone {
			return err
		}
		// The message it answers was deleted meanwhile.
	}
	return withRetry(ctx, write, feishuAgain)
}

// feishuAgain reports whether a call that failed can work later.
func feishuAgain(err error) (bool, time.Duration) {
	refused, ok := errors.AsType[larkcore.CodeError](err)
	return !ok || feishuLater(refused.Code), 0
}

// Typing does nothing: Feishu has no sign for it.
func (f *feishu) Typing(context.Context, Address) error { return errNoTyping }

// feishuWorking is the reaction that shows a hand on a keyboard.
const feishuWorking = "Typing"

// Mark sets a reaction, for which an app needs its own permission. Without it nothing shows.
func (f *feishu) Mark(ctx context.Context, to Address) (func(context.Context), error) {
	resp, err := f.im.MessageReaction.Create(ctx, larkim.NewCreateMessageReactionReqBuilder().MessageId(to.Message).Body(
		larkim.NewCreateMessageReactionReqBodyBuilder().ReactionType(larkim.NewEmojiBuilder().EmojiType(feishuWorking).Build()).Build()).Build())
	if err != nil {
		return nil, err
	}
	if !resp.Success() || resp.Data == nil {
		return nil, resp.CodeError
	}
	id := larkcore.StringValue(resp.Data.ReactionId)
	return func(ctx context.Context) {
		_, _ = f.im.MessageReaction.Delete(ctx, larkim.NewDeleteMessageReactionReqBuilder().MessageId(to.Message).ReactionId(id).Build())
	}, nil
}
