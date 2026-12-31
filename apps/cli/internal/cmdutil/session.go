//go:build !js

package cmdutil

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AnswerLost reports whether err leaves open if the daemon did what it was asked for.
func AnswerLost(err error) bool {
	return errors.Is(err, client.ErrConnectionLost) || errors.Is(err, context.DeadlineExceeded)
}

// SendAgain adds to the error of a message whose answer was lost how to send it again so that it arrives only once.
func SendAgain(err error, messageID string) error {
	if !AnswerLost(err) {
		return err
	}
	return fmt.Errorf("%w\nThe session may have got the message. To send it again so that it arrives only once, add --message-id %s to the same command", err, messageID)
}

// ResolveSession accepts a full ID, an ID prefix (with or without the "se-" prefix) or an exact title, like Paseo's session lookup. What names one session by its title and another by its ID is ambiguous, since IDs are made of letters and digits that a short title can have too.
func ResolveSession(ctx context.Context, cl *client.Client, ref string) (protocol.SessionSnapshot, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return protocol.SessionSnapshot{}, errors.New("session ID is required")
	}
	if snap, err := cl.GetSession(ctx, ref); err == nil {
		return snap, nil
	}
	list, err := cl.ListSessions(ctx, "", true)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	return matchSession(list, ref)
}

func matchSession(list []protocol.SessionSnapshot, ref string) (protocol.SessionSnapshot, error) {
	prefixed := "se-" + ref
	matchIdx := -1
	var ambigIDs []string
	for i := range list {
		a := &list[i]
		if a.ID == ref {
			return *a, nil
		}
		if strings.HasPrefix(a.ID, ref) || strings.HasPrefix(a.ID, prefixed) || strings.EqualFold(strings.TrimSpace(a.Title), ref) {
			if matchIdx < 0 {
				matchIdx = i
			} else {
				if ambigIDs == nil {
					ambigIDs = []string{list[matchIdx].ID, a.ID}
				} else {
					ambigIDs = append(ambigIDs, a.ID)
				}
			}
		}
	}
	if ambigIDs != nil {
		sort.Strings(ambigIDs)
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q is ambiguous: %s", ref, strings.Join(ambigIDs, ", "))
	}
	if matchIdx >= 0 {
		return list[matchIdx], nil
	}
	return protocol.SessionSnapshot{}, fmt.Errorf("session not found: %s (use \"kaji ls -a%s\" to list sessions)", ref, OnArg())
}

// AmbientTargetsDaemon reports whether KAJI_SESSION_ID / KAJI_WORKSPACE_ID describe the daemon this command talks to. They belong to the daemon that launched the process, so a command aimed elsewhere with --host, --home or --on has no caller there.
func AmbientTargetsDaemon() bool {
	return FlagHost == "" && FlagHome == "" && FlagOn == ""
}

// ResolveCallerSessionID returns the session running this command ($KAJI_SESSION_ID) after confirming the daemon knows it, or "".
func ResolveCallerSessionID(ctx context.Context, cl *client.Client) string {
	id := strings.TrimSpace(os.Getenv("KAJI_SESSION_ID"))
	if id == "" || !AmbientTargetsDaemon() {
		return ""
	}
	ag, err := cl.GetSession(ctx, id)
	if err != nil || ag.ID != id {
		return ""
	}
	return id
}

// requestCodes are the codes that the daemon answers a repeated request with, in words.
var requestCodes = strings.NewReplacer(
	"workspace_request_key_conflict", "this key was used before for a different request; repeat that one unchanged, or take another key",
	"session_request_key_conflict", "this key was used before for a different message or session; repeat that one unchanged, or take another key",
	"workspace_request_outcome_unknown", "the daemon went away while it did this before, so it is not known whether that worked; look for it, or take another key",
	"session_request_outcome_unknown", "the daemon went away while it did this before, so it is not known whether that worked; look for it, or take another key",
)

// ErrorText is what a command that failed with err tells the person.
func ErrorText(err error) string { return requestCodes.Replace(err.Error()) }
