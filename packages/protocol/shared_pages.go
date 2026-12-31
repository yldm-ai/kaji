package protocol

import (
	"cmp"
	"strings"
	"time"
)

// Shared pages: visuals that a person made public at an address of a pages server (apps/pages). The daemon holds the server's address and the key for it, and does the sharing for every client. A request to share comes from a person's press; nothing gives agents, bots or tools a way to it.
const (
	MsgSharedPageListReq     = "shared_page.list.request"
	MsgSharedPageListResp    = "shared_page.list.response"
	MsgSharedPageServerReq   = "shared_page.server.request"
	MsgSharedPageServerResp  = "shared_page.server.response"
	MsgSharedPagePrepareReq  = "shared_page.prepare.request"
	MsgSharedPagePrepareResp = "shared_page.prepare.response"
	MsgSharedPageShareReq    = "shared_page.share.request"
	MsgSharedPageShareResp   = "shared_page.share.response"
	MsgSharedPageChangeReq   = "shared_page.change.request"
	MsgSharedPageChangeResp  = "shared_page.change.response"
	MsgSharedPageStopReq     = "shared_page.stop.request"
	MsgSharedPageStopResp    = "shared_page.stop.response"

	// MsgSharedPagesChangedEvent tells clients to list the shared pages again; it carries no payload.
	MsgSharedPagesChangedEvent = "shared_page.changed"
)

const (
	// SharedPageDefaultDays is how long a page is shared unless the person picks otherwise.
	SharedPageDefaultDays = 7
	// MaxSharedPageTitle is the longest title, in UTF-16 units as the server counts them.
	MaxSharedPageTitle = 200
	// MinSharedPagePasscode is the shortest passcode that a pages server takes.
	MinSharedPagePasscode = 8
)

// SharedPageDays are the times a person picks from, as far as the server allows them.
var SharedPageDays = []int{1, SharedPageDefaultDays, 30, 90}

// SharedPage is a page that visitors can open, or could until the server's operator took it down.
type SharedPage struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	// Title, SessionID and VisualID are empty for a page that another computer shared with the same key: the server does not list titles.
	Title     string    `json:"title,omitempty"`
	SessionID string    `json:"sessionId,omitempty"`
	VisualID  string    `json:"visualId,omitempty"`
	Views     int       `json:"views"`
	Passcode  bool      `json:"passcode,omitempty"`
	Removed   bool      `json:"removed,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitzero"`
	UpdatedAt time.Time `json:"updatedAt,omitzero"`
	ExpiresAt time.Time `json:"expiresAt,omitzero"`
}

// SharedPageList is what is shared from the pages server of this daemon.
type SharedPageList struct {
	// Server is the address of the pages server, "" when there is none. Clients offer to share only with one.
	Server string       `json:"server,omitempty"`
	Pages  []SharedPage `json:"pages"`
	// MaxDays is the longest time the server shares a page for, 0 while it is not known.
	MaxDays int `json:"maxDays,omitempty"`
	// Problem says why the server did not answer. Pages then holds what the daemon remembers, without views.
	Problem *SharedPageError `json:"problem,omitempty"`
}

// SharedPageServerRequest sets the pages server and the key for it. An empty Key keeps the one the daemon has for the same address, and an empty Address removes the server.
type SharedPageServerRequest struct {
	Address string `json:"address"`
	Key     string `json:"key,omitempty"`
	// Forget goes on although pages are shared on the server so far, which then can no longer be stopped from here.
	Forget bool `json:"forget,omitempty"`
}

// SharedPagePrepareRequest asks what would leave the computer if a visual were shared.
type SharedPagePrepareRequest struct {
	SessionID string `json:"sessionId"`
	VisualID  string `json:"visualId"`
}

// SharedPagePrepared is what a person sees before they share.
type SharedPagePrepared struct {
	Title string `json:"title"`
	Bytes int    `json:"bytes"`
	// Hash is VisualHash of the visual's page as it is now.
	Hash string `json:"hash"`
	// Secrets names what looks like a secret in the page, such as ACCESS_KEY or the name of a saved secret.
	Secrets []string `json:"secrets,omitempty"`
	// Home is set when the page names the user's home folder, and with it the account.
	Home bool `json:"home,omitempty"`
	// WebPictures is set when the page shows pictures from the web, which a shared page leaves out.
	WebPictures bool `json:"webPictures,omitempty"`
}

// Sensitive reports whether the page holds something that a person has to allow expressly.
func (p SharedPagePrepared) Sensitive() bool { return len(p.Secrets) > 0 || p.Home }

// SharedPageShareRequest makes a visual public.
type SharedPageShareRequest struct {
	SessionID string `json:"sessionId"`
	VisualID  string `json:"visualId"`
	// Hash is VisualHash of the page that the person saw. Another page than that one is not shared.
	Hash  string `json:"hash"`
	Title string `json:"title"`
	// Update is the ID of a shared page that gets this visual under its address, "" for an address of its own.
	Update string `json:"update,omitempty"`
	// Days is how long the page is shared from now on. 0 keeps the time of the page that is updated.
	Days int `json:"days,omitempty"`
	// Passcode is what visitors have to enter, "" for none, or on an update for the one the page has.
	Passcode string `json:"passcode,omitempty"`
	// AllowSensitive says that the person was told of what SharedPagePrepared found and shares it all the same.
	AllowSensitive bool `json:"allowSensitive,omitempty"`
}

// SharedPageChangeRequest changes how a page is shared. What is unset stays.
type SharedPageChangeRequest struct {
	ID   string `json:"id"`
	Days int    `json:"days,omitempty"`
	// Passcode is the new one; "" takes it away.
	Passcode *string `json:"passcode,omitempty"`
}

type SharedPageStopRequest struct {
	ID string `json:"id"`
}

type SharedPageStopResponse struct {
	// Later is set when visitors can no longer open the page, but the server could not delete its content yet and does so within the hour.
	Later bool `json:"later,omitempty"`
}

const sharedPageErrPrefix = "shared_page_"

// Codes of a SharedPageError. The first ones come from the daemon, the others from the server.
const (
	SharedPageErrNoServer    = sharedPageErrPrefix + "no_server"
	SharedPageErrUnreachable = sharedPageErrPrefix + "unreachable"
	// SharedPageErrNotAServer is an address where something else than a pages server answers.
	SharedPageErrNotAServer = sharedPageErrPrefix + "not_a_server"
	// SharedPageErrUnconfirmed is a request to share that the server may have carried out although no answer came: the visual may be public.
	SharedPageErrUnconfirmed = sharedPageErrPrefix + "unconfirmed"
	// SharedPageErrInUse refuses to leave a server that has pages of this daemon (SharedPageServerRequest.Forget).
	SharedPageErrInUse = sharedPageErrPrefix + "in_use"
	// SharedPageErrChanged is a visual that is no longer what the person saw.
	SharedPageErrChanged   = sharedPageErrPrefix + "changed"
	SharedPageErrSensitive = sharedPageErrPrefix + "sensitive"

	SharedPageErrUnauthorized = sharedPageErrPrefix + "unauthorized"
	SharedPageErrNotFound     = sharedPageErrPrefix + "not_found"
	SharedPageErrTooMany      = sharedPageErrPrefix + "too_many_pages"
	SharedPageErrNoSpace      = sharedPageErrPrefix + "no_space"
	SharedPageErrTooLarge     = sharedPageErrPrefix + "too_large"
	SharedPageErrTooOften     = sharedPageErrPrefix + "too_often"
	SharedPageErrBlocked      = sharedPageErrPrefix + "blocked"
	SharedPageErrInvalid      = sharedPageErrPrefix + "invalid"
)

// SharedPageError is why something about shared pages could not be done.
type SharedPageError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *SharedPageError) Error() string { return e.Message }

// ServerSharedPageError is a refusal of the pages server, which names its codes without the prefix.
func ServerSharedPageError(code, message string) *SharedPageError {
	return &SharedPageError{Code: sharedPageErrPrefix + code, Message: PreviewText(cmp.Or(message, code))}
}

// Is matches errors of the same code.
func (e *SharedPageError) Is(target error) bool {
	t, ok := target.(*SharedPageError)
	return ok && t.Code == e.Code
}

// IsSharedPageErrorCode reports whether code is one of a SharedPageError.
func IsSharedPageErrorCode(code string) bool { return strings.HasPrefix(code, sharedPageErrPrefix) }
