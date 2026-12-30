package reviewdata

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/client"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

func UpperFirst(s string) string {
	if s == "" {
		return ""
	}
	if b := s[0]; b < utf8.RuneSelf {
		if b < 'a' || b > 'z' {
			return s
		}
		var out strings.Builder
		out.Grow(len(s))
		out.WriteByte(b - ('a' - 'A'))
		out.WriteString(s[1:])
		return out.String()
	}
	r, size := utf8.DecodeRuneInString(s)
	up := unicode.ToUpper(r)
	if up == r {
		return s
	}
	var out strings.Builder
	out.Grow(len(s) + utf8.UTFMax)
	out.WriteRune(up)
	out.WriteString(s[size:])
	return out.String()
}

// OpenReplyLink opens a link pressed in an assistant reply: a file in the editor, a URL where OpenWebLink says (Paseo assistant-file-links).
func OpenReplyLink(app *state.AppState, sessionID, url string) {
	OpenLink(app, ReplyLink(app, sessionID, url))
}

// ReplyLink says what url, a link in a reply of session sessionID, opens in the workspace on screen (tracked).
func ReplyLink(app *state.AppState, sessionID, url string) chatview.Link {
	root := SessionRoot(app, sessionID)
	return chatview.ClassifyLink(url, root).In(root, WorkspaceRoot(app))
}

// ReplyFile is the file session sessionID calls p, as the workspace on screen names it (tracked).
func ReplyFile(app *state.AppState, sessionID, p string) chatview.Link {
	root := SessionRoot(app, sessionID)
	return chatview.FileReference(p, root).In(root, WorkspaceRoot(app))
}

// SessionRoot is the folder of the workspace session sessionID works in, or of the workspace on screen when there is no such session (tracked). The split can show a session of another workspace than the one on screen.
func SessionRoot(app *state.AppState, sessionID string) string {
	if a := app.Session(sessionID); a != nil && a.WorkspaceID != "" {
		for _, ws := range app.Workspaces.Get() {
			if ws.ID == a.WorkspaceID {
				return ws.Cwd
			}
		}
	}
	return WorkspaceRoot(app)
}

func WorkspaceRoot(app *state.AppState) string {
	if ws := app.SelectedWorkspace(); ws != nil {
		return ws.Cwd
	}
	return ""
}

func OpenLink(app *state.AppState, l chatview.Link) {
	switch l.Kind {
	case chatview.LinkExternal:
		app.OpenWebLink(l.URL)
	case chatview.LinkFile:
		app.OpenFileReference(l)
	}
}

// hostPicturePixels is the longest side of a picture file read for a conversation, which shows it at most 240 points high. The viewer reads the file itself.
const hostPicturePixels = 1600

// HostImageData reads a picture of folder cwd from the host, no larger than a conversation shows it, for done, which gets nil when that fails, and the picture once a later connection brings it.
func HostImageData(cx *core.Scope, app *state.AppState, cwd, rel string, done func([]byte)) {
	FromHost(cx, app, 15*time.Second, func(ctx context.Context, cl *client.Client) ([]byte, error) {
		return cl.DownloadPicture(ctx, cwd, rel, hostPicturePixels)
	}, func(b []byte, err error) {
		if err != nil {
			b = nil
		}
		done(b)
	})
}

// FromHost reads something from the active host for a view that shows it as long as cx lives: unmounting it cancels the read and drops the result. What fails, as everything does without a connection, is read again with the next connection to that host. done gets every failure, and what was read once.
func FromHost[T any](cx *core.Scope, app *state.AppState, within time.Duration, read func(context.Context, *client.Client) (T, error), done func(T, error)) {
	host, parent, got := app.ActiveHostID.GetUntracked(), cx.Context(), false
	cx.Effect(func() {
		app.ConnGen.Get()
		cx.Untrack(func() {
			if got || app.ActiveHostID.GetUntracked() != host {
				return
			}
			cl := app.Client()
			if cl == nil {
				var none T
				done(none, errors.New(locales.DaemonNotConnected(cx)))
				return
			}
			go func() {
				ctx, cancel := context.WithTimeout(parent, within)
				defer cancel()
				v, err := read(ctx, cl)
				cx.Post(func() {
					if !got {
						got = err == nil
						done(v, err)
					}
				})
			}()
		})
	})
}

// ReplyImage shows an image a reply refers to: a URL the platform loads, or a workspace file read through the daemon (Paseo assistant-image/file-acquisition.ts).
func ReplyImage(cx *core.Scope, app *state.AppState, sessionID string, img textview.Image) core.Node {
	root := SessionRoot(app, sessionID)
	remote, rel := chatview.ImageSource(img.Src, root)
	return LinkedImage(cx, app, img, remote, root, rel)
}

// OpenReplyImage shows a picture of a reply large, with the other pictures of session sessionID.
func OpenReplyImage(app *state.AppState, sessionID string, img textview.Image) {
	app.OpenConversationPicture(sessionID, state.LinkedPicture(img.Src, img.Alt, "", app.PictureDirectory(sessionID)))
}

// AroundPicture is the style of a view around a picture of a text, which stands in the middle on its own and is as wide as it, at most as wide as the text.
var AroundPicture = core.Style{Width: core.FitContent, MaxWidth: core.Pct(100), AlignSelf: core.AlignCenter}

// linkedPicture shows a picture in its own size, at most 240 points tall and as wide as the text. pixels is zero for one whose size is known only once it is drawn. A width in percent alone is nothing in a line of text, which gives the picture the width of its content.
func linkedPicture(cx *core.Scope, src core.ImageSource, pixels core.Size) core.Node {
	size := core.NewSignal(cx, pixels)
	return core.Image{
		Source:     src,
		ResizeMode: core.Contain,
		Style:      core.Style{MaxWidth: core.Pct(100), AlignSelf: core.AlignCenter, CornerRadius: 6},
		StyleFunc: func() core.Style {
			n := size.Get()
			if n.Width <= 0 || n.Height <= 0 {
				return core.Style{Width: core.Pct(100), MinWidth: core.Pt(24), Height: core.Pt(240)}
			}
			aspect := n.Width / n.Height
			return core.Style{Width: core.Pt(min(n.Height, 240) * aspect), AspectRatio: float32(aspect)}
		},
		OnLoad: size.Set,
	}
}

// LinkedImage shows img from the URL remote, or else from the file rel of the folder root. The text view around it already names it by its alternative text.
func LinkedImage(cx *core.Scope, app *state.AppState, img textview.Image, remote, root, rel string) core.Node {
	if remote != "" {
		return linkedPicture(cx, core.ImageSource{URI: remote}, core.Size{})
	}
	data := core.NewSignalFunc(cx, []byte(nil), nil)
	failed := core.NewSignal(cx, false)
	if root != "" && rel != "" {
		HostImageData(cx, app, root, rel, func(b []byte) {
			if len(b) == 0 {
				failed.Set(true)
				return
			}
			data.Set(b)
		})
	} else {
		failed.Set(true)
	}
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return len(data.Get()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			var size core.Size
			b := core.Untracked(cx, data.Get)
			if cfg, _, err := image.DecodeConfig(bytes.NewReader(b)); err == nil {
				size = core.Size{Width: core.Points(cfg.Width), Height: core.Points(cfg.Height)}
			}
			return linkedPicture(cx, core.ImageSource{Data: b}, size)
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Text{
				ContentFunc: func() string {
					if failed.Get() {
						return NonEmpty(img.Alt, img.Src)
					}
					return ""
				},
				Style:     core.Style{FontSize: 12},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			}
		},
	}
}
