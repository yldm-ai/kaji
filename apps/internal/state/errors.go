package state

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const daemonPermissionDeniedPrefix = "permission denied: "

// UserError turns a daemon RPC error into plain language suitable for UI notices and toasts.
// Daemon authorization errors (such as "permission denied: set_daemon_config_request requires daemon.manage")
// are translated so raw RPC names and permission identifiers never appear in the interface,
// and so are a request that got no answer and a refusal whose code the daemon sent.
func (s *AppState) UserError(err error) string {
	if err == nil {
		return ""
	}
	if text := RefusalText(locales.For(s.Scope), err); text != "" {
		return text
	}
	return s.friendlyErrorText(err.Error())
}

// RefusalText says a refusal that the daemon sent with a code in the user's language. It is empty for a code that this app does not know or that only its caller can word, for an error that tells more than the refusal, such as what was done before it, and for an older daemon, which sends none: then the daemon's own English text is shown.
func RefusalText(m locales.Messages, err error) string {
	if refused := protocol.AsCheckoutError(err); refused != nil {
		return checkoutRefusal(m, refused)
	}
	if refused := protocol.AsProviderError(err); refused != nil && !refused.Wrapped {
		switch refused.Code {
		case protocol.ProviderErrNoModel:
			return m.ProviderNoModel()
		case protocol.ProviderErrNoAnswer:
			return m.ProviderNoAnswer(refused.Detail)
		case protocol.ProviderErrTimeout:
			return m.ProviderTimeout()
		}
	}
	if refused, ok := errors.AsType[*protocol.TailnetError](err); ok {
		switch refused.Code {
		case protocol.TailnetErrDemo:
			return m.TailnetDemo()
		case protocol.TailnetErrElsewhere:
			return m.TailnetElsewhere()
		}
	}
	return ""
}

func checkoutRefusal(m locales.Messages, refused *protocol.CheckoutError) string {
	forge := protocol.LookupForgeDefinition(refused.Forge)
	needsCLI := refused.Code == protocol.CheckoutErrForgeUnknownHost || refused.Code == protocol.CheckoutErrForgeCLIMissing || refused.Code == protocol.CheckoutErrForgeSignedOut
	if refused.Wrapped || needsCLI && forge.CLI == "" {
		return ""
	}
	switch refused.Code {
	case protocol.CheckoutErrNotGitRepo:
		return m.CheckoutNotGitRepo()
	case protocol.CheckoutErrFolderGone:
		return m.CheckoutFolderGone()
	case protocol.CheckoutErrNoForge:
		return m.CheckoutNoForge()
	case protocol.CheckoutErrForgeUnknownHost:
		return m.CheckoutForgeUnknownHost(forge.CLI)
	case protocol.CheckoutErrForgeCLIMissing:
		return m.CheckoutForgeCliMissing(forge.CLI)
	case protocol.CheckoutErrForgeSignedOut:
		return m.CheckoutForgeSignedOut(forge.CLI, forge.SignInCommandFor(refused.Host))
	case protocol.CheckoutErrForgeRateLimited:
		if refused.RetryAt != nil {
			return m.CheckoutForgeRateLimited(forge.DisplayName, refused.RetryAt.Local().Format("15:04"))
		}
	case protocol.CheckoutErrNothingToCommit:
		return m.CheckoutNothingToCommit()
	case protocol.CheckoutErrNoIdentity:
		return m.CheckoutNoIdentity()
	case protocol.CheckoutErrNoRemote:
		return m.ShipBlockNoRemote()
	}
	return ""
}

// SyncFailure is why a board's last sync failed: cause in the user's language when it is a refusal that the app knows, else text as the daemon has it.
func SyncFailure(cx *core.Scope, cause *protocol.CheckoutError, text string) string {
	if cause == nil {
		return text
	}
	return cmp.Or(checkoutRefusal(locales.For(cx), cause), text)
}

// friendlyErrorText translates raw daemon permission strings while leaving ordinary errors
// (including OS filesystem errors such as "sales.csv: permission denied") untouched.
func (s *AppState) friendlyErrorText(msg string) string {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return ""
	}
	if text := s.noAnswerText(msg); text != "" {
		return text
	}
	detail, ok := daemonPermissionDetail(msg)
	if !ok {
		return msg
	}
	host := cmp.Or(core.Untracked(s.Scope, s.ActiveHostName), "this computer")
	role := locales.AccessPresetOwner(s.Scope)
	action, required, hasReq := splitPermissionRequirement(detail)
	if strings.HasPrefix(action, "remote_desktop.") || strings.Contains(action, "remote_simulator") {
		return locales.RemoteDesktopNoPermission(s.Scope, host, role)
	}
	if action == protocol.MsgDaemonConfigSetReq ||
		(hasReq && (strings.Contains(required, string(protocol.PermDaemonManage)) ||
			strings.Contains(required, string(protocol.PermAccessManage)) ||
			strings.Contains(required, string(protocol.PermTunnelManage)))) {
		return locales.PermissionNeedsOwner(s.Scope, host, role)
	}
	return locales.PermissionDeniedHost(s.Scope, host)
}

// linkDown begins the error of a daemon that was to pass a request on to a computer whose link is down (hub.ErrHostNotConnected).
const linkDown = "connected host is not online"

// noAnswerText words the errors of a request that got no answer from its daemon, and is empty for every other error. Only the whole message counts: "git fetch: context deadline exceeded" is an answer, about what the daemon waited for itself. A connection that broke while the request was sent has what the network said behind it. It names no computer, as the request may have gone to another one than the active host.
func (s *AppState) noAnswerText(msg string) string {
	// What broke the connection may follow, as nothing told the client before it sent the request.
	if strings.HasPrefix(msg, client.ErrConnectionLost.Error()+": ") {
		return locales.RequestConnectionLost(s.Scope)
	}
	if text := s.hostAwayText(msg); text != "" {
		return text
	}
	switch msg {
	case context.DeadlineExceeded.Error(), client.ErrSilent.Error():
		return locales.RequestNoAnswer(s.Scope)
	case client.ErrConnectionLost.Error(), client.ErrUploadLost.Error(), client.ErrDownloadLost.Error():
		return locales.RequestConnectionLost(s.Scope)
	case errNotConnected.Error(), "not connected":
		return locales.DaemonNotConnected(s.Scope)
	}
	return ""
}

// hostAwayText words the error that linkDown begins, and is empty for every other one. The name of the computer comes first, and what the daemon knows of the reason, which can be the raw words of the system, stays behind it.
func (s *AppState) hostAwayText(msg string) string {
	detail, ok := strings.CutPrefix(msg, linkDown+": ")
	if !ok {
		return ""
	}
	var known []string
	s.Scope.Untrack(func() {
		// The active host can be the one that went away, and is not among the others.
		known = append(known, s.ActiveHostName())
		for _, h := range s.RemoteHosts() {
			known = append(known, h.Name)
		}
	})
	// The longest name wins, as "Box" also starts what is said of "Box: garage".
	name, reason := "", ""
	for _, n := range known {
		rest, named := strings.CutPrefix(detail, n)
		why, explained := strings.CutPrefix(rest, ": ")
		if named && len(n) > len(name) && (rest == "" || explained) {
			name, reason = n, why
		}
	}
	switch {
	case name == "":
		return ""
	case reason == "":
		return locales.PhoneOffline(s.Scope, name)
	}
	return locales.HostOfflineReason(s.Scope, name, reason)
}

// daemonPermissionDetail extracts the detail after "permission denied: " when msg is a daemon authorization denial, either directly or after a "<label>: " prefix. After a prefix it has to name what it requires, because a shell says "zsh: permission denied: ./setup.sh" of a file it may not run, and only that text helps then.
func daemonPermissionDetail(msg string) (string, bool) {
	if detail, ok := strings.CutPrefix(msg, daemonPermissionDeniedPrefix); ok {
		return detail, true
	}
	if _, after, ok := strings.Cut(msg, ": "+daemonPermissionDeniedPrefix); ok {
		_, _, requires := splitPermissionRequirement(after)
		return after, requires
	}
	return "", false
}

// splitPermissionRequirement splits "<action> requires <perms>" or "<action> require <perms>".
func splitPermissionRequirement(detail string) (action, required string, ok bool) {
	if a, req, found := strings.Cut(detail, " requires "); found {
		return strings.TrimSpace(a), strings.TrimSpace(req), true
	}
	if a, req, found := strings.Cut(detail, " require "); found {
		return strings.TrimSpace(a), strings.TrimSpace(req), true
	}
	return strings.TrimSpace(detail), "", false
}

// errorToastID returns a stable toast ID for an error message so repeated identical errors
// update the existing toast card in place instead of stacking duplicates.
func errorToastID(msg string) string {
	return "err:" + msg
}
