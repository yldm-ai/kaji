//go:build !js

package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReviewInput is a review to submit: an event (protocol.PRReview*), a summary body and inline comments on the new side of the diff.
type ReviewInput struct {
	Event    string
	Body     string
	Comments []protocol.ForgePRReviewComment
	// HeadSHA pins the review to the head commit the reviewer read; empty reviews the current head.
	HeadSHA string
}

// unsupportedForgeWrite reports a write the forge's CLI or API cannot perform.
func unsupportedForgeWrite(forge, what string) error {
	return fmt.Errorf("%s does not support %s: %w", protocol.LookupForgeDefinition(forge).DisplayName, what, errors.ErrUnsupported)
}

// ReplyToChangeRequestThread posts a reply to a review thread of a change request in cwd's repository.
func (s *Service) ReplyToChangeRequestThread(ctx context.Context, req protocol.ForgePRThreadReplyRequest) error {
	body := strings.TrimSpace(req.Body)
	if strings.TrimSpace(req.ThreadID) == "" {
		return errors.New("review thread id is required")
	}
	if body == "" {
		return errors.New("reply text is required")
	}
	f, number, err := s.changeRequestTarget(ctx, req.Cwd, req.Number)
	if err != nil {
		return err
	}
	return f.ReplyToThread(ctx, req.Cwd, number, req.ThreadID, body)
}

// SetChangeRequestThreadResolved resolves or reopens a review thread of a change request in cwd's repository.
func (s *Service) SetChangeRequestThreadResolved(ctx context.Context, req protocol.ForgePRThreadResolveRequest) error {
	if strings.TrimSpace(req.ThreadID) == "" {
		return errors.New("review thread id is required")
	}
	f, number, err := s.changeRequestTarget(ctx, req.Cwd, req.Number)
	if err != nil {
		return err
	}
	return f.SetThreadResolved(ctx, req.Cwd, number, req.ThreadID, req.Resolved)
}

// SubmitChangeRequestReview submits a review on a change request in cwd's repository. A comment review needs a summary or inline comments, and a change request needs a summary, as GitHub requires. With ExpectedHeadSHA the review is refused when the head moved and is pinned to that commit.
func (s *Service) SubmitChangeRequestReview(ctx context.Context, req protocol.ForgePRReviewRequest) error {
	in, err := normalizeReviewInput(req)
	if err != nil {
		return err
	}
	f, number, err := s.changeRequestTarget(ctx, req.Cwd, req.Number)
	if err != nil {
		return err
	}
	if strings.TrimSpace(req.ExpectedHeadSHA) != "" {
		if in.HeadSHA, err = s.requireHead(ctx, f, req.Cwd, number, req.ExpectedHeadSHA); err != nil {
			return err
		}
	}
	return f.SubmitReview(ctx, req.Cwd, number, in)
}

func normalizeReviewInput(req protocol.ForgePRReviewRequest) (ReviewInput, error) {
	in := ReviewInput{Event: strings.ToUpper(strings.TrimSpace(req.Event)), Body: strings.TrimSpace(req.Body)}
	if in.Event == "" {
		in.Event = protocol.PRReviewComment
	}
	switch in.Event {
	case protocol.PRReviewComment, protocol.PRReviewApprove, protocol.PRReviewRequestChanges:
	default:
		return ReviewInput{}, fmt.Errorf("unsupported review event %q", req.Event)
	}
	for _, c := range req.Comments {
		c.Path = strings.TrimSpace(c.Path)
		c.Body = strings.TrimSpace(c.Body)
		if c.Path == "" || c.Line <= 0 || c.Body == "" {
			return ReviewInput{}, errors.New("inline review comments need a path, a line and text")
		}
		if c.StartLine >= c.Line {
			c.StartLine = 0
		}
		in.Comments = append(in.Comments, c)
	}
	switch {
	case in.Event == protocol.PRReviewComment && in.Body == "" && len(in.Comments) == 0:
		return ReviewInput{}, errors.New("a comment review needs a summary or inline comments")
	case in.Event == protocol.PRReviewRequestChanges && in.Body == "":
		return ReviewInput{}, errors.New("requesting changes needs a summary")
	}
	return in, nil
}

// changeRequestTarget resolves cwd's forge adapter and the change request number; 0 means the current branch's change request.
func (s *Service) changeRequestTarget(ctx context.Context, cwd string, number int) (Forge, int, error) {
	f, err := s.changeRequestForgeFor(ctx, cwd)
	if err != nil {
		return nil, 0, err
	}
	if number > 0 {
		return f, number, nil
	}
	pr, err := f.CurrentPR(ctx, cwd)
	if err != nil {
		return nil, 0, err
	}
	if pr == nil {
		return nil, 0, fmt.Errorf("no %s for the current branch", protocol.LookupForgeDefinition(f.ID()).ChangeRequestNoun)
	}
	return f, pr.Number, nil
}

// --- GitHub: GraphQL mutations through gh ---

const (
	ghThreadReplyMutation = `mutation($threadId: ID!, $body: String!) {
  addPullRequestReviewThreadReply(input: {pullRequestReviewThreadId: $threadId, body: $body}) { comment { id url } }
}`
	ghResolveThreadMutation = `mutation($threadId: ID!) {
  resolveReviewThread(input: {threadId: $threadId}) { thread { id isResolved } }
}`
	ghUnresolveThreadMutation = `mutation($threadId: ID!) {
  unresolveReviewThread(input: {threadId: $threadId}) { thread { id isResolved } }
}`
	ghPullRequestIDQuery = `query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) { pullRequest(number: $number) { id } }
}`
	ghAddReviewMutation = `mutation($pullRequestId: ID!, $event: PullRequestReviewEvent!, $body: String, $threads: [DraftPullRequestReviewThread], $commitOID: GitObjectID) {
  addPullRequestReview(input: {pullRequestId: $pullRequestId, event: $event, body: $body, threads: $threads, commitOID: $commitOID}) { pullRequestReview { id url } }
}`
)

// githubGraphQL sends one GraphQL request as a JSON body through `gh api graphql --input -`, so variables of any shape (review threads) keep their types, and decodes the data object into out.
func githubGraphQL(ctx context.Context, cwd, host, query string, vars map[string]any, out any) error {
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return err
	}
	args := []string{"api", "graphql", "--input", "-"}
	if host != "" && host != "github.com" {
		args = append(args, "--hostname", host)
	}
	stdout, err := forgeCLIInput(ctx, cwd, "gh", body, args...)
	if err != nil {
		return err
	}
	var resp struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &resp); err != nil {
		return fmt.Errorf("gh api graphql returned invalid JSON: %w", err)
	}
	if len(resp.Errors) > 0 {
		return errors.New(resp.Errors[0].Message)
	}
	if out == nil || len(resp.Data) == 0 {
		return nil
	}
	return json.Unmarshal(resp.Data, out)
}

// githubTarget returns the GitHub host and owner/name of cwd's origin, falling back to gh's own repository resolution when origin is not on a recognized forge.
func (g githubForge) githubTarget(ctx context.Context, cwd string) (host, owner, name string, err error) {
	if info := g.svc.ForgeInfo(ctx, cwd); info != nil && info.ID == "github" {
		if o, n, ok := strings.Cut(info.RepoPath, "/"); ok && o != "" && n != "" {
			return info.Host, o, n, nil
		}
	}
	owner, name, err = g.svc.GitHubRepo(ctx, cwd)
	return "", owner, name, err
}

func (g githubForge) ReplyToThread(ctx context.Context, cwd string, _ int, threadID, body string) error {
	host, _, _, err := g.githubTarget(ctx, cwd)
	if err != nil {
		return err
	}
	return githubGraphQL(ctx, cwd, host, ghThreadReplyMutation, map[string]any{"threadId": threadID, "body": body}, nil)
}

func (g githubForge) SetThreadResolved(ctx context.Context, cwd string, _ int, threadID string, resolved bool) error {
	host, _, _, err := g.githubTarget(ctx, cwd)
	if err != nil {
		return err
	}
	mutation := ghUnresolveThreadMutation
	if resolved {
		mutation = ghResolveThreadMutation
	}
	return githubGraphQL(ctx, cwd, host, mutation, map[string]any{"threadId": threadID}, nil)
}

// SubmitReview looks up the pull request's node id and submits addPullRequestReview with the inline comments as draft threads on the RIGHT side.
func (g githubForge) SubmitReview(ctx context.Context, cwd string, number int, in ReviewInput) error {
	host, owner, name, err := g.githubTarget(ctx, cwd)
	if err != nil {
		return err
	}
	var pr struct {
		Repository struct {
			PullRequest *struct {
				ID string `json:"id"`
			} `json:"pullRequest"`
		} `json:"repository"`
	}
	if err := githubGraphQL(ctx, cwd, host, ghPullRequestIDQuery, map[string]any{"owner": owner, "name": name, "number": number}, &pr); err != nil {
		return err
	}
	if pr.Repository.PullRequest == nil || pr.Repository.PullRequest.ID == "" {
		return fmt.Errorf("pull request #%d not found", number)
	}
	return githubGraphQL(ctx, cwd, host, ghAddReviewMutation, githubReviewVariables(pr.Repository.PullRequest.ID, in), nil)
}

// githubReviewVariables builds the addPullRequestReview variables; a multi-line comment sets startLine and startSide, and a pinned head sets commitOID.
func githubReviewVariables(prID string, in ReviewInput) map[string]any {
	threads := make([]map[string]any, 0, len(in.Comments))
	for _, c := range in.Comments {
		t := map[string]any{"path": c.Path, "line": c.Line, "side": "RIGHT", "body": c.Body}
		if c.StartLine > 0 {
			t["startLine"] = c.StartLine
			t["startSide"] = "RIGHT"
		}
		threads = append(threads, t)
	}
	vars := map[string]any{"pullRequestId": prID, "event": in.Event, "threads": threads}
	if in.Body != "" {
		vars["body"] = in.Body
	}
	if in.HeadSHA != "" {
		vars["commitOID"] = in.HeadSHA
	}
	return vars
}

// --- GitLab: REST through glab api ---

// glabJSON sends a JSON body to a GitLab REST endpoint of cwd's project (glab expands :fullpath from the checkout).
func glabJSON(ctx context.Context, cwd, method, endpoint string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	_, err = forgeCLIInput(ctx, cwd, "glab", b, "api", "--method", method, "-H", "Content-Type: application/json", "--input", "-", endpoint)
	return err
}

func gitlabMREndpoint(number int) (string, error) {
	ref, err := gitlabNumberArg(number)
	if err != nil {
		return "", err
	}
	return "projects/:fullpath/merge_requests/" + ref, nil
}

func gitlabDiscussionID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" || strings.ContainsAny(id, "/?#&") || strings.HasPrefix(id, "-") {
		return "", fmt.Errorf("invalid GitLab discussion id %q", id)
	}
	return id, nil
}

func (gitlabForge) ReplyToThread(ctx context.Context, cwd string, number int, threadID, body string) error {
	mr, err := gitlabMREndpoint(number)
	if err != nil {
		return err
	}
	id, err := gitlabDiscussionID(threadID)
	if err != nil {
		return err
	}
	return glabJSON(ctx, cwd, "POST", mr+"/discussions/"+id+"/notes", map[string]any{"body": body})
}

func (gitlabForge) SetThreadResolved(ctx context.Context, cwd string, number int, threadID string, resolved bool) error {
	mr, err := gitlabMREndpoint(number)
	if err != nil {
		return err
	}
	id, err := gitlabDiscussionID(threadID)
	if err != nil {
		return err
	}
	return glabJSON(ctx, cwd, "PUT", mr+"/discussions/"+id, map[string]any{"resolved": resolved})
}

// SubmitReview maps a review onto GitLab: inline comments become diff discussions positioned on the MR's diff_refs, APPROVE an approval, which GitLab refuses with 409 when a pinned head is no longer the merge request's head, and the summary a note. GitLab takes these one by one, so a review that is sent again after one of them failed leaves out what is there already. The summary goes last: nothing after it can fail and have it posted twice. GitLab has no REST "request changes".
func (g gitlabForge) SubmitReview(ctx context.Context, cwd string, number int, in ReviewInput) error {
	if in.Event == protocol.PRReviewRequestChanges {
		return unsupportedForgeWrite("gitlab", "requesting changes")
	}
	mr, err := gitlabMREndpoint(number)
	if err != nil {
		return err
	}
	if len(in.Comments) > 0 {
		if err := gitlabPostComments(ctx, cwd, mr, in.Comments); err != nil {
			return err
		}
	}
	if in.Event == protocol.PRReviewApprove {
		if err := gitlabApprove(ctx, cwd, mr, in.HeadSHA); err != nil {
			return err
		}
	}
	if in.Body != "" {
		return glabJSON(ctx, cwd, "POST", mr+"/notes", map[string]any{"body": in.Body})
	}
	return nil
}

// gitlabPostComments posts the inline comments that the user does not have on the merge request's head yet.
func gitlabPostComments(ctx context.Context, cwd, mr string, comments []protocol.ForgePRReviewComment) error {
	var detail struct {
		DiffRefs *struct {
			BaseSHA  string `json:"base_sha"`
			HeadSHA  string `json:"head_sha"`
			StartSHA string `json:"start_sha"`
		} `json:"diff_refs"`
	}
	if err := forgeCLIJSON(ctx, cwd, "glab", &detail, "api", mr); err != nil {
		return err
	}
	if detail.DiffRefs == nil {
		return errors.New("GitLab did not report the merge request's diff refs")
	}
	diffs, err := gitlabPages[gitlabFileDiff](ctx, cwd, "api", mr+"/diffs")
	if err != nil {
		return err
	}
	discussions, err := gitlabPages[struct {
		Notes []gitlabThreadNote `json:"notes"`
	}](ctx, cwd, "api", mr+"/discussions")
	if err != nil {
		return err
	}
	var me struct {
		Username string `json:"username"`
	}
	posted := func(c protocol.ForgePRReviewComment) (bool, error) {
		for _, d := range discussions {
			if len(d.Notes) == 0 {
				continue
			}
			n := d.Notes[0]
			if p := n.Position; p == nil || p.HeadSHA != detail.DiffRefs.HeadSHA || p.NewPath != c.Path || p.NewLine == nil || *p.NewLine != c.Line || strings.TrimSpace(n.Body) != c.Body {
				continue
			}
			if me.Username == "" {
				if err := forgeCLIJSON(ctx, cwd, "glab", &me, "api", "user"); err != nil {
					return false, err
				}
			}
			if n.Author.Username == me.Username {
				return true, nil
			}
		}
		return false, nil
	}
	for _, c := range comments {
		if have, err := posted(c); err != nil {
			return err
		} else if have {
			continue
		}
		pos := map[string]any{
			"position_type": "text",
			"base_sha":      detail.DiffRefs.BaseSHA,
			"head_sha":      detail.DiffRefs.HeadSHA,
			"start_sha":     detail.DiffRefs.StartSHA,
			"old_path":      c.Path,
			"new_path":      c.Path,
			"new_line":      c.Line,
		}
		if i := slices.IndexFunc(diffs, func(d gitlabFileDiff) bool { return d.NewPath == c.Path }); i >= 0 {
			pos["old_path"] = diffs[i].OldPath
			if old := diffs[i].oldLine(c.Line); old > 0 {
				pos["old_line"] = old
			}
		}
		if err := glabJSON(ctx, cwd, "POST", mr+"/discussions", map[string]any{"body": c.Body, "position": pos}); err != nil {
			return err
		}
	}
	return nil
}

// gitlabApprove approves the merge request, pinned to head when there is one. GitLab refuses a second approval of the same user.
func gitlabApprove(ctx context.Context, cwd, mr, head string) error {
	var approvals struct {
		UserHasApproved bool `json:"user_has_approved"`
	}
	if err := forgeCLIJSON(ctx, cwd, "glab", &approvals, "api", mr+"/approvals"); err != nil || approvals.UserHasApproved {
		return err
	}
	if head != "" {
		return glabJSON(ctx, cwd, "POST", mr+"/approve", map[string]any{"sha": head})
	}
	_, err := forgeCLI(ctx, cwd, "glab", "api", "--method", "POST", mr+"/approve")
	return err
}

// gitlabFileDiff is a changed file of a merge request; Diff has its hunks, and nothing when GitLab leaves out a large one. Not every GitLab says that it did, with Collapsed or TooLarge.
type gitlabFileDiff struct {
	OldPath   string `json:"old_path"`
	NewPath   string `json:"new_path"`
	OldMode   string `json:"a_mode"`
	NewMode   string `json:"b_mode"`
	Diff      string `json:"diff"`
	NewFile   bool   `json:"new_file"`
	Renamed   bool   `json:"renamed_file"`
	Collapsed bool   `json:"collapsed"`
	TooLarge  bool   `json:"too_large"`
}

var hunkStart = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)`)

// oldLine returns the number that a line of the new side has on the old one, which GitLab wants for an unchanged line, or 0 for an added line and where the diff does not say.
func (d gitlabFileDiff) oldLine(line int) int {
	// Without a diff, only a rename or another mode explains why the file is listed; otherwise its changes were left out.
	if d.NewFile || d.Diff == "" && (d.Collapsed || d.TooLarge || !d.Renamed && d.OldMode == d.NewMode) {
		return 0
	}
	oldNext, newNext := 1, 1
	for text := range strings.SplitSeq(d.Diff, "\n") {
		if m := hunkStart.FindStringSubmatch(text); m != nil {
			start, _ := strconv.Atoi(m[2])
			if line < start {
				break
			}
			oldNext, _ = strconv.Atoi(m[1])
			newNext = start
			continue
		}
		switch {
		case strings.HasPrefix(text, "-"):
			oldNext++
		case strings.HasPrefix(text, "+"):
			if newNext == line {
				return 0
			}
			newNext++
		case strings.HasPrefix(text, " "):
			if newNext == line {
				return oldNext
			}
			oldNext++
			newNext++
		}
	}
	return oldNext + line - newNext
}

// --- Gitea family: REST through tea api ---

// ReplyToThread is not offered by the Gitea API, which has no reply-to-review-comment endpoint.
func (g giteaForge) ReplyToThread(context.Context, string, int, string, string) error {
	return unsupportedForgeWrite(g.id, "replying to review threads")
}

// SetThreadResolved is not offered by the Gitea API: conversations are resolved from the web UI only.
func (g giteaForge) SetThreadResolved(context.Context, string, int, string, bool) error {
	return unsupportedForgeWrite(g.id, "resolving review threads")
}

// giteaReviewEvents maps the review events onto Gitea's ReviewStateType.
var giteaReviewEvents = map[string]string{
	protocol.PRReviewComment:        "COMMENT",
	protocol.PRReviewApprove:        "APPROVED",
	protocol.PRReviewRequestChanges: "REQUEST_CHANGES",
}

// SubmitReview posts repos/{owner}/{repo}/pulls/{index}/reviews with the inline comments at their new-side line, pinned to commit_id when the head is pinned.
func (g giteaForge) SubmitReview(ctx context.Context, cwd string, number int, in ReviewInput) error {
	repoPath, _ := giteaRepoAPIPath(ctx, cwd)
	comments := make([]map[string]any, 0, len(in.Comments))
	for _, c := range in.Comments {
		comments = append(comments, map[string]any{"path": c.Path, "body": c.Body, "new_position": c.Line})
	}
	review := map[string]any{"event": giteaReviewEvents[in.Event], "body": in.Body, "comments": comments}
	if in.HeadSHA != "" {
		review["commit_id"] = in.HeadSHA
	}
	return giteaAPIWrite(ctx, cwd, "POST", repoPath+"/pulls/"+strconv.Itoa(number)+"/reviews", review)
}
