package reviewdata

import (
	"crypto/rand"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ShareForm is what the dialog that makes a visual public and its phone sheet share. Nothing leaves the computer before Press.
type ShareForm struct {
	Cx  *core.Scope
	App *state.AppState
	// session, visual and page are what the person looks at.
	session, visual string
	page            func() string
	// Found is what would go out, nil until the host said so.
	Found *core.Signal[*protocol.SharedPagePrepared]
	Title *core.Signal[string]
	// Update is the ID of the shared page to replace, "" for a new address.
	Update *core.Signal[string]
	// Days is 0 to keep the time of the page that is replaced.
	Days     *core.Signal[int]
	Locked   *core.Signal[bool]
	Passcode *core.Signal[string]
	Problem  *core.Signal[string]
	Busy     *core.Signal[bool]
	// Shared is the page once it is public.
	Shared *core.Signal[*protocol.SharedPage]
	// refused is on when the host found something secret that Found does not name, as in a new title.
	refused *core.Signal[bool]
}

// NewShareForm asks the active host what would leave the computer if the page of a visual were shared.
func NewShareForm(cx *core.Scope, app *state.AppState, session, visual string, page func() string) *ShareForm {
	f := &ShareForm{Cx: cx, App: app, session: session, visual: visual, page: page,
		Found: core.NewSignalFunc(cx, (*protocol.SharedPagePrepared)(nil), nil), Title: core.NewSignal(cx, ""), Update: core.NewSignal(cx, ""), Days: core.NewSignal(cx, protocol.SharedPageDefaultDays),
		Locked: core.NewSignal(cx, false), Passcode: core.NewSignal(cx, NewPasscode()), Problem: core.NewSignal(cx, ""), Busy: core.NewSignal(cx, false),
		Shared: core.NewSignalFunc(cx, (*protocol.SharedPage)(nil), nil), refused: core.NewSignal(cx, false)}
	for _, p := range core.Untracked(cx, f.Pages) {
		if p.VisualID == visual {
			f.PickPage(p.ID)
			break
		}
	}
	app.SharedPages.Prepare(session, visual, func(found protocol.SharedPagePrepared, err error) {
		if err == nil && found.Hash != protocol.VisualHash(page()) {
			err = &protocol.SharedPageError{Code: protocol.SharedPageErrChanged}
		}
		if err != nil {
			f.Problem.Set(state.SharedPageProblem(cx, err))
			return
		}
		f.Found.Set(&found)
		if f.Title.GetUntracked() == "" {
			f.Title.Set(found.Title)
		}
	})
	return f
}

// NewPasscode is a passcode that nobody guesses and that is easy to pass on.
func NewPasscode() string { return strings.ToLower(rand.Text()[:12]) }

// Pages are the shared pages of this chat, which the visual can replace (tracked).
func (f *ShareForm) Pages() []protocol.SharedPage {
	var out []protocol.SharedPage
	for _, p := range f.App.SharedPages.List.Get().Pages {
		if p.SessionID == f.session && !p.Removed {
			out = append(out, p)
		}
	}
	return out
}

// Replaced is the page that Update names (tracked).
func (f *ShareForm) Replaced() (protocol.SharedPage, bool) {
	for _, p := range f.Pages() {
		if p.ID == f.Update.Get() {
			return p, true
		}
	}
	return protocol.SharedPage{}, false
}

// PickPage chooses the page to replace, "" for a new address. One that is replaced keeps its time.
func (f *ShareForm) PickPage(id string) {
	f.Update.Set(id)
	if id == "" {
		f.Days.Set(protocol.SharedPageDefaultDays)
	} else {
		f.Days.Set(0)
	}
}

// Choices are the IDs PickPage takes, the new address first (tracked).
func (f *ShareForm) Choices() []string {
	out := []string{""}
	for _, p := range f.Pages() {
		out = append(out, p.ID)
	}
	return out
}

// ChoiceLabel names one of Choices (tracked).
func (f *ShareForm) ChoiceLabel(id string) string {
	for _, p := range f.Pages() {
		if p.ID == id {
			return locales.VisualShareUpdates(f.Cx, p.Title)
		}
	}
	return locales.VisualShareNewAddress(f.Cx)
}

// Times are the days to choose from, with 0 first where the page has a time already (tracked).
func (f *ShareForm) Times() []int {
	days := f.App.SharedPages.Days()
	if _, ok := f.Replaced(); ok {
		return append([]int{0}, days...)
	}
	return days
}

// TimeLabel names one of Times (tracked).
func (f *ShareForm) TimeLabel(days int) string {
	if days == 0 {
		p, _ := f.Replaced()
		return SharedUntil(f.Cx, p.ExpiresAt)
	}
	return locales.SharedPagesDays(f.Cx, days)
}

// PasscodeLabel says whether the passcode takes the place of another (tracked).
func (f *ShareForm) PasscodeLabel() string {
	if p, ok := f.Replaced(); ok && p.Passcode {
		return locales.VisualShareNewPasscode(f.Cx)
	}
	return locales.SharedPagesPasscode(f.Cx)
}

// Short reports whether the passcode is too short (tracked).
func (f *ShareForm) Short() bool {
	return f.Locked.Get() && utf8.RuneCountInString(f.Passcode.Get()) < protocol.MinSharedPagePasscode
}

func (f *ShareForm) ShortHint() string {
	return locales.VisualShareShort(f.Cx, strconv.Itoa(protocol.MinSharedPagePasscode))
}

// Warnings say what to look at before the page is public (tracked).
func (f *ShareForm) Warnings() []string {
	var out []string
	found := f.Found.Get()
	if found == nil {
		return nil
	}
	if len(found.Secrets) > 0 {
		out = append(out, locales.VisualShareSecrets(f.Cx, strings.Join(found.Secrets, ", ")))
	} else if f.refused.Get() {
		out = append(out, locales.VisualShareSecret(f.Cx))
	}
	if found.Home {
		out = append(out, locales.VisualShareHome(f.Cx))
	}
	return out
}

// Pictures reports whether pictures of the visual will be missing (tracked).
func (f *ShareForm) Pictures() bool { found := f.Found.Get(); return found != nil && found.WebPictures }

// Sensitive reports whether the person has to allow something (tracked).
func (f *ShareForm) Sensitive() bool { return len(f.Warnings()) > 0 }

// PressLabel says what Press does (tracked).
func (f *ShareForm) PressLabel() string {
	if f.Sensitive() {
		return locales.VisualSharePressAnyway(f.Cx)
	}
	return locales.VisualSharePress(f.Cx)
}

// NotReady reports whether Press has nothing to do yet (tracked).
func (f *ShareForm) NotReady() bool {
	return f.Found.Get() == nil || f.Busy.Get() || f.Short() || strings.TrimSpace(f.Title.Get()) == ""
}

// Press makes the page public.
func (f *ShareForm) Press() {
	if core.Untracked(f.Cx, f.NotReady) {
		return
	}
	f.Cx.Untrack(func() {
		req := protocol.SharedPageShareRequest{SessionID: f.session, VisualID: f.visual, Hash: protocol.VisualHash(f.page()), Title: strings.TrimSpace(f.Title.Get()), Update: f.Update.Get(), Days: f.Days.Get(), AllowSensitive: f.Sensitive()}
		if f.Locked.Get() {
			req.Passcode = f.Passcode.Get()
		}
		f.Busy.Set(true)
		f.Problem.Set("")
		f.App.SharedPages.Share(req, func(p protocol.SharedPage, err error) {
			f.Busy.Set(false)
			switch {
			case errors.Is(err, &protocol.SharedPageError{Code: protocol.SharedPageErrSensitive}):
				f.refused.Set(true)
			case err != nil:
				f.Problem.Set(state.SharedPageProblem(f.Cx, err))
			default:
				f.Shared.Set(&p)
			}
		})
	})
}

// SharedAddress is the address of the page that is public now, and SharedPasscode the passcode it just got, which is shown nowhere else (tracked).
func (f *ShareForm) SharedAddress() string {
	if p := f.Shared.Get(); p != nil {
		return p.Address
	}
	return ""
}

func (f *ShareForm) SharedPasscode() string {
	if f.Shared.Get() == nil || !f.Locked.Get() {
		return ""
	}
	return f.Passcode.Get()
}

// CopySharedAddress puts the address of a shared page on the clipboard.
func CopySharedAddress(cx *core.Scope, app *state.AppState, address string) {
	cx.SetClipboard(address)
	app.NotifyInfo(locales.SharedPagesCopied(cx))
}

// SharedUntil says when a page expires.
func SharedUntil(cx *core.Scope, at time.Time) string {
	return locales.SharedPagesUntil(cx, i18n.FormatDate(i18n.Language(cx), at.Local(), i18n.DateOptions{Skeleton: "MMMd"}))
}
