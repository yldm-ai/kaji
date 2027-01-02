//go:build !js

package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// MaxGitHubStates is how many pull requests ReadGitHubStates asks for in one request.
const MaxGitHubStates = 50

// GitHubState is what ReadGitHubStates found out about a pull request, or why it could not.
type GitHubState struct {
	State       string
	Title       string
	ChecksState string
	MergeCommit string
	Err         error
}

// ReadGitHubStates reads where pull requests of one GitHub host stand, by their canonical URL. It is one GraphQL request for all of them, in whichever repositories they are. The error is of the whole request; a RateLimitError beside answers says that they used up the quota.
func (s *Service) ReadGitHubStates(ctx context.Context, host string, refs []protocol.ChangeRequestRef) (map[string]GitHubState, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	if len(refs) > MaxGitHubStates {
		return nil, fmt.Errorf("at most %d pull requests can be read at once", MaxGitHubStates)
	}
	args := []string{"api", "graphql", "--include", "-f", "query=" + gitHubStatesQuery(refs)}
	if host != "github.com" {
		args = append(args, "--hostname", host)
	}
	wd, _ := os.Getwd()
	out, runErr := runGHTimeout(ctx, wd, 30*time.Second, args...)
	status, headers, body := ParseCLIHTTPResponse(string(out))
	now := time.Now()
	first := gjson.Get(body, "errors.0")
	if status == 403 || status == 429 || strings.EqualFold(first.Get("type").String(), "RATE_LIMITED") || isForgeRateLimit(errors.New(first.Get("message").String())) {
		resetAt, _ := RetryAfter(headers, now, true)
		return nil, &RateLimitError{Host: host, ResetAt: resetAt}
	}
	switch {
	case status >= 400:
		return nil, fmt.Errorf("GitHub responded HTTP %d", status)
	case gjson.Get(body, "data").IsObject():
		// gh fails as well when only some of the pull requests cannot be read; the others are in the answer.
	case runErr != nil:
		return nil, runErr
	default:
		return nil, fmt.Errorf("GitHub gave no data: %s", first.Get("message").String())
	}
	states := make(map[string]GitHubState, len(refs))
	for i, ref := range refs {
		alias := fmt.Sprintf("p%d", i)
		pr := gjson.Get(body, "data."+alias+".pullRequest")
		if !pr.IsObject() {
			states[ref.URL] = GitHubState{Err: gitHubStateError(body, alias)}
			continue
		}
		st := GitHubState{State: strings.ToLower(pr.Get("state").String()), Title: pr.Get("title").String(), ChecksState: "neutral", MergeCommit: pr.Get("mergeCommit.oid").String()}
		if checks := pr.Get("statusCheckRollup.state").String(); checks != "" {
			st.ChecksState = changeRequestCheckState(checks)
		}
		states[ref.URL] = st
	}
	if resetAt, ok := RetryAfter(headers, now, false); ok && !spareGitHubToken(host) {
		return states, &RateLimitError{Host: host, ResetAt: resetAt}
	}
	return states, nil
}

func gitHubStatesQuery(refs []protocol.ChangeRequestRef) string {
	quote := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}
	var q strings.Builder
	q.WriteString("query {")
	for i, ref := range refs {
		owner, name, _ := strings.Cut(ref.ProjectPath, "/")
		fmt.Fprintf(&q, "\n  p%d: repository(owner: %s, name: %s) { pullRequest(number: %d) { ...where } }", i, quote(owner), quote(name), ref.Number)
	}
	q.WriteString("\n}\nfragment where on PullRequest { title state mergeCommit { oid } statusCheckRollup { state } }")
	return q.String()
}

// gitHubStateError is what GitHub says about the part of the answer that is missing under alias.
func gitHubStateError(body, alias string) error {
	list := gjson.Get(body, "errors").Array()
	if i := slices.IndexFunc(list, func(e gjson.Result) bool { return e.Get("path.0").String() == alias }); i >= 0 {
		return errors.New(list[i].Get("message").String())
	}
	return errors.New("pull request not found")
}
