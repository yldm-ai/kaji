package state

import (
	"cmp"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const daemonPermissionDeniedPrefix = "permission denied: "

// UserError turns a daemon RPC error into plain language suitable for UI notices and toasts.
// Daemon authorization errors (such as "permission denied: set_daemon_config_request requires daemon.manage")
// are translated so raw RPC names and permission identifiers never appear in the interface.
func (s *AppState) UserError(err error) string {
	if err == nil {
		return ""
	}
	return s.friendlyErrorText(err.Error())
}

// friendlyErrorText translates raw daemon permission strings while leaving ordinary errors
// (including OS filesystem errors such as "sales.csv: permission denied") untouched.
func (s *AppState) friendlyErrorText(msg string) string {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return ""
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
