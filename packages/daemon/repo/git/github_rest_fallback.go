//go:build !js

package git

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var errNoGitHubRemote = errors.New("cannot resolve GitHub repository from git remote")

func asRateLimitError(host string, err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*RateLimitError](err); ok {
		return err
	}
	return &RateLimitError{Host: cmp.Or(host, "github.com"), ResetAt: time.Now().Add(time.Minute)}
}

// GitHub gives GraphQL and REST (core) separate hourly rate-limit buckets.
// When GraphQL is exhausted across the token pool and host login, these
// fallbacks keep pull request and issue reads running over REST via `gh api`.

// githubRepoFromRemote resolves (host, owner, name) from cwd's origin remote
// without calling `gh repo view`, which consumes GraphQL quota.
func (s *Service) githubRepoFromRemote(ctx context.Context, cwd string) (host, owner, name string, ok bool) {
	remote, ok := forgeRemote(s.RemoteURL(ctx, cwd))
	if !ok {
		return "", "", "", false
	}
	host = remote.Host
	if remote.SSH() && protocol.ForgeForCloudHost(host) == "" {
		host = defaultForgeResolver.sshHostname(ctx, host)
	}
	if id := defaultForgeResolver.resolveHost(ctx, host); id != "" && id != "github" {
		return "", "", "", false
	}
	owner, name = remote.Owner(), remote.Repo()
	if owner == "" || name == "" {
		return "", "", "", false
	}
	return protocol.ForgeWebHost("github", host), owner, name, true
}

func githubRepoAPIPath(owner, name string) string {
	return "repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name)
}

func runGitHubREST(ctx context.Context, cwd, host, endpoint string) ([]byte, error) {
	return runGHTimeout(ctx, cwd, 20*time.Second, githubHostArgs(host, "api", endpoint)...)
}

func runGitHubRESTWithHeaders(ctx context.Context, cwd, host, endpoint string) (int, http.Header, []byte, error) {
	out, runErr := runGHTimeout(ctx, cwd, 20*time.Second, githubHostArgs(host, "api", "--include", endpoint)...)
	status, headers, body := ParseCLIHTTPResponse(string(out))
	now := time.Now()
	if status == 403 || status == 429 {
		resetAt, _ := RetryAfter(headers, now, true)
		return status, headers, nil, &RateLimitError{Host: cmp.Or(host, "github.com"), ResetAt: resetAt}
	}
	if runErr != nil && status == 0 {
		if isForgeRateLimit(runErr) {
			return 0, headers, nil, &RateLimitError{Host: cmp.Or(host, "github.com"), ResetAt: now.Add(time.Minute)}
		}
		return 0, headers, nil, runErr
	}
	if status >= 400 {
		return status, headers, nil, fmt.Errorf("GitHub responded %d for %s", status, endpoint)
	}
	return status, headers, []byte(body), nil
}

type ghRESTUser struct {
	Login string `json:"login"`
}

func (u *ghRESTUser) name() string {
	if u == nil || u.Login == "" {
		return "ghost"
	}
	return u.Login
}

type ghRESTPullRepo struct {
	FullName string      `json:"full_name"`
	CloneURL string      `json:"clone_url"`
	HTMLURL  string      `json:"html_url"`
	SSHURL   string      `json:"ssh_url"`
	Owner    *ghRESTUser `json:"owner"`
}

type ghRESTPullRef struct {
	Ref  string          `json:"ref"`
	SHA  string          `json:"sha"`
	User *ghRESTUser     `json:"user"`
	Repo *ghRESTPullRepo `json:"repo"`
}

type ghRESTPull struct {
	Number         int           `json:"number"`
	Title          string        `json:"title"`
	Body           string        `json:"body"`
	State          string        `json:"state"`
	HTMLURL        string        `json:"html_url"`
	Draft          bool          `json:"draft"`
	Merged         bool          `json:"merged"`
	MergedAt       *time.Time    `json:"merged_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
	Mergeable      *bool         `json:"mergeable"`
	MergeableState string        `json:"mergeable_state"`
	MergeCommitSHA string        `json:"merge_commit_sha"`
	Additions      int           `json:"additions"`
	Deletions      int           `json:"deletions"`
	ChangedFiles   int           `json:"changed_files"`
	AutoMerge      any           `json:"auto_merge"`
	User           *ghRESTUser   `json:"user"`
	Head           ghRESTPullRef `json:"head"`
	Base           ghRESTPullRef `json:"base"`
}

func (p ghRESTPull) normalizedState() string {
	if p.Merged || p.MergedAt != nil {
		return "merged"
	}
	return strings.ToLower(p.State)
}

func (p ghRESTPull) toPullRequestInfo() protocol.PullRequestInfo {
	updated := p.UpdatedAt
	if updated.IsZero() {
		updated = time.Now().UTC()
	}
	author := ""
	if p.User != nil {
		author = p.User.Login
	}
	return protocol.PullRequestInfo{
		Forge:            "github",
		Number:           p.Number,
		Title:            p.Title,
		Body:             p.Body,
		State:            p.normalizedState(),
		URL:              p.HTMLURL,
		Author:           author,
		HeadBranch:       p.Head.Ref,
		BaseBranch:       p.Base.Ref,
		HeadSHA:          p.Head.SHA,
		MergedAt:         p.MergedAt,
		Draft:            p.Draft,
		Mergeable:        p.Mergeable,
		MergeStateStatus: strings.ToUpper(p.MergeableState),
		AutoMerge:        p.AutoMerge != nil,
		Additions:        p.Additions,
		Deletions:        p.Deletions,
		ChangedFiles:     p.ChangedFiles,
		UpdatedAt:        updated,
	}
}

type ghRESTCheckRunsResp struct {
	CheckRuns []struct {
		ID         int64  `json:"id"`
		NodeID     string `json:"node_id"`
		Name       string `json:"name"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		DetailsURL string `json:"details_url"`
		HTMLURL    string `json:"html_url"`
	} `json:"check_runs"`
}

type ghRESTCombinedStatus struct {
	Statuses []struct {
		ID        int64  `json:"id"`
		NodeID    string `json:"node_id"`
		Context   string `json:"context"`
		State     string `json:"state"`
		TargetURL string `json:"target_url"`
	} `json:"statuses"`
}

type ghRESTIssueComment struct {
	ID        int64       `json:"id"`
	NodeID    string      `json:"node_id"`
	Body      string      `json:"body"`
	HTMLURL   string      `json:"html_url"`
	CreatedAt time.Time   `json:"created_at"`
	User      *ghRESTUser `json:"user"`
}

type ghRESTReview struct {
	ID                int64       `json:"id"`
	NodeID            string      `json:"node_id"`
	Body              string      `json:"body"`
	State             string      `json:"state"`
	HTMLURL           string      `json:"html_url"`
	SubmittedAt       *time.Time  `json:"submitted_at"`
	AuthorAssociation string      `json:"author_association"`
	User              *ghRESTUser `json:"user"`
}

type ghRESTReviewComment struct {
	ID                  int64       `json:"id"`
	NodeID              string      `json:"node_id"`
	InReplyToID         int64       `json:"in_reply_to_id"`
	Body                string      `json:"body"`
	Path                string      `json:"path"`
	Line                *int        `json:"line"`
	OriginalLine        *int        `json:"original_line"`
	StartLine           *int        `json:"start_line"`
	HTMLURL             string      `json:"html_url"`
	PullRequestReviewID int64       `json:"pull_request_review_id"`
	CreatedAt           time.Time   `json:"created_at"`
	User                *ghRESTUser `json:"user"`
}

// ghRESTChecks reads the checks of a commit. A part that cannot be read is an error, because without it a failed check would look like one that is not there, and the commit as if it had passed.
func ghRESTChecks(ctx context.Context, cwd, host, repoPath, sha string) ([]protocol.CICheck, []protocol.ChangeRequestCheck, error) {
	if sha == "" {
		return nil, nil, nil
	}
	var ci []protocol.CICheck
	var watch []protocol.ChangeRequestCheck
	add := func(c protocol.CICheck, id string) {
		ci = append(ci, c)
		watch = append(watch, protocol.ChangeRequestCheck{ID: id, Name: c.Name, URL: httpURL(c.URL), State: ciCheckWatchState(c)})
	}
	commit := repoPath + "/commits/" + url.PathEscape(sha)
	const perPage = 100

	for page := 1; ; page++ {
		out, err := runGitHubREST(ctx, cwd, host, fmt.Sprintf("%s/check-runs?per_page=%d&page=%d", commit, perPage, page))
		if err != nil {
			return nil, nil, err
		}
		var runs ghRESTCheckRunsResp
		if err := json.Unmarshal(out, &runs); err != nil {
			return nil, nil, err
		}
		for _, r := range runs.CheckRuns {
			add(protocol.CICheck{
				Name:       r.Name,
				Status:     strings.ToLower(r.Status),
				Conclusion: strings.ToLower(r.Conclusion),
				URL:        cmp.Or(r.DetailsURL, r.HTMLURL),
			}, cmp.Or(r.NodeID, "check-"+strconv.FormatInt(r.ID, 10)))
		}
		if len(runs.CheckRuns) < perPage {
			break
		}
	}

	out, err := runGitHubREST(ctx, cwd, host, fmt.Sprintf("%s/status?per_page=%d", commit, perPage))
	if err != nil {
		return nil, nil, err
	}
	var st ghRESTCombinedStatus
	if err := json.Unmarshal(out, &st); err != nil {
		return nil, nil, err
	}
	for _, s := range st.Statuses {
		c := protocol.CICheck{Name: s.Context, Status: "completed", URL: s.TargetURL}
		switch strings.ToLower(s.State) {
		case "success":
			c.Conclusion = "success"
		case "failure", "error":
			c.Conclusion = "failure"
		case "pending":
			c.Status = "in_progress"
		default:
			c.Status = "queued"
		}
		add(c, cmp.Or(s.NodeID, "status-"+strconv.FormatInt(s.ID, 10)))
	}
	return ci, watch, nil
}

func ghRESTReviewDecision(reviews []ghRESTReview) string {
	latest := map[string]string{}
	order := []string{}
	for _, r := range reviews {
		state := strings.ToUpper(r.State)
		if state != "APPROVED" && state != "CHANGES_REQUESTED" && state != "DISMISSED" {
			continue
		}
		if r.AuthorAssociation != "" {
			switch r.AuthorAssociation {
			case "OWNER", "MEMBER", "COLLABORATOR":
			default:
				continue
			}
		}
		who := r.User.name()
		if _, seen := latest[who]; !seen {
			order = append(order, who)
		}
		latest[who] = state
	}
	decision := ""
	for _, who := range order {
		switch latest[who] {
		case "CHANGES_REQUESTED":
			return "changes_requested"
		case "APPROVED":
			decision = "approved"
		}
	}
	return decision
}

// readGitHubChangeRequestREST reads a watched GitHub PR snapshot over REST when GraphQL is rate-limited.
func (s *Service) readGitHubChangeRequestREST(ctx context.Context, host, owner, repo string, number int) (protocol.ChangeRequestSnapshot, error) {
	repoPath := githubRepoAPIPath(owner, repo)
	n := strconv.Itoa(number)
	_, _, prBody, err := runGitHubRESTWithHeaders(ctx, "", host, repoPath+"/pulls/"+n)
	if err != nil {
		return protocol.ChangeRequestSnapshot{}, err
	}
	var pr ghRESTPull
	if err := json.Unmarshal(prBody, &pr); err != nil {
		return protocol.ChangeRequestSnapshot{}, err
	}
	if pr.Number == 0 && pr.State == "" {
		return protocol.ChangeRequestSnapshot{}, fmt.Errorf("pull request #%d not found", number)
	}

	snap := protocol.ChangeRequestSnapshot{
		ChangeRequestStatus: protocol.ChangeRequestStatus{
			State:            pr.normalizedState(),
			HeadSha:          pr.Head.SHA,
			ChecksState:      "neutral",
			Checks:           []protocol.ChangeRequestCheck{},
			Mergeable:        pr.Mergeable,
			MergeStateStatus: strings.ToUpper(pr.MergeableState),
			Title:            pr.Title,
		},
		Activity: []protocol.ChangeRequestActivity{},
	}

	if pr.normalizedState() == "merged" {
		// Until then GitHub gives the commit of a merge that it only tried.
		snap.MergeCommit = pr.MergeCommitSHA
	}

	_, checks, err := ghRESTChecks(ctx, "", host, repoPath, pr.Head.SHA)
	if err != nil {
		return protocol.ChangeRequestSnapshot{}, err
	}
	snap.Checks = append(snap.Checks, checks...)
	snap.ChecksState = rollupChecksState(checks)

	if out, err := runGitHubREST(ctx, "", host, repoPath+"/issues/"+n+"/comments?per_page=100"); err == nil {
		var comments []ghRESTIssueComment
		if json.Unmarshal(out, &comments) == nil {
			for _, c := range comments {
				id := cmp.Or(c.NodeID, "comment-"+strconv.FormatInt(c.ID, 10))
				snap.Activity = append(snap.Activity, protocol.ChangeRequestActivity{ID: id, Kind: "comment", URL: c.HTMLURL})
			}
		}
	} else if isForgeRateLimit(err) {
		return protocol.ChangeRequestSnapshot{}, asRateLimitError(host, err)
	}

	if out, err := runGitHubREST(ctx, "", host, repoPath+"/pulls/"+n+"/reviews?per_page=100"); err == nil {
		var reviews []ghRESTReview
		if json.Unmarshal(out, &reviews) == nil {
			snap.ReviewDecision = strings.ToUpper(ghRESTReviewDecision(reviews))
			for _, r := range reviews {
				if r.SubmittedAt == nil || strings.EqualFold(r.State, "PENDING") {
					continue
				}
				kind := "review"
				if strings.EqualFold(r.State, "APPROVED") {
					kind = "approval"
				}
				id := cmp.Or(r.NodeID, "review-"+strconv.FormatInt(r.ID, 10))
				snap.Activity = append(snap.Activity, protocol.ChangeRequestActivity{ID: id, Kind: kind, URL: r.HTMLURL})
			}
		}
	} else if isForgeRateLimit(err) {
		return protocol.ChangeRequestSnapshot{}, asRateLimitError(host, err)
	}

	if out, err := runGitHubREST(ctx, "", host, repoPath+"/pulls/"+n+"/comments?per_page=100"); err == nil {
		var comments []ghRESTReviewComment
		if json.Unmarshal(out, &comments) == nil {
			for _, c := range comments {
				id := cmp.Or(c.NodeID, "inline-"+strconv.FormatInt(c.ID, 10))
				snap.Activity = append(snap.Activity, protocol.ChangeRequestActivity{ID: id, Kind: "inline comment", URL: c.HTMLURL})
			}
		}
	} else if isForgeRateLimit(err) {
		return protocol.ChangeRequestSnapshot{}, asRateLimitError(host, err)
	}

	return snap, nil
}

// listGitHubPRsREST lists pull requests via GitHub REST API when `gh pr list` hits GraphQL rate limits.
func (s *Service) listGitHubPRsREST(ctx context.Context, cwd, state string, limit int) ([]protocol.PullRequestInfo, error) {
	host, owner, name, ok := s.githubRepoFromRemote(ctx, cwd)
	if !ok {
		return nil, errNoGitHubRemote
	}
	wantMerged := strings.EqualFold(state, "merged")
	apiState := strings.ToLower(state)
	switch apiState {
	case "", "open":
		apiState = "open"
	case "closed", "merged":
		apiState = "closed"
	case "all":
		apiState = "all"
	default:
		apiState = "open"
	}
	q := url.Values{
		"state":     {apiState},
		"sort":      {"updated"},
		"direction": {"desc"},
		"per_page":  {strconv.Itoa(pageLimit(limit, 30, 100))},
	}
	out, err := runGitHubREST(ctx, cwd, host, githubRepoAPIPath(owner, name)+"/pulls?"+q.Encode())
	if err != nil {
		return nil, err
	}
	var raw []ghRESTPull
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	res := make([]protocol.PullRequestInfo, 0, len(raw))
	for _, r := range raw {
		if wantMerged && r.MergedAt == nil && !r.Merged {
			continue
		}
		res = append(res, r.toPullRequestInfo())
	}
	return res, nil
}

// lookupGitHubPRREST finds the pull request for cwd's current branch via REST.
func (s *Service) lookupGitHubPRREST(ctx context.Context, cwd string) (*protocol.PullRequestInfo, error) {
	host, owner, name, ok := s.githubRepoFromRemote(ctx, cwd)
	if !ok {
		return nil, errNoGitHubRemote
	}
	branch := s.CurrentBranch(ctx, cwd)
	if branch == "" {
		return nil, nil
	}
	repoPath := githubRepoAPIPath(owner, name)
	q := url.Values{
		"head":     {owner + ":" + branch},
		"state":    {"all"},
		"per_page": {"10"},
	}
	out, err := runGitHubREST(ctx, cwd, host, repoPath+"/pulls?"+q.Encode())
	if err != nil {
		return nil, err
	}
	var list []ghRESTPull
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		// Fork PRs have a different head owner than the base repository.
		qOpen := url.Values{"state": {"open"}, "per_page": {"100"}}
		if openOut, openErr := runGitHubREST(ctx, cwd, host, repoPath+"/pulls?"+qOpen.Encode()); openErr == nil {
			var openList []ghRESTPull
			if json.Unmarshal(openOut, &openList) == nil {
				for _, p := range openList {
					if p.Head.Ref == branch {
						list = append(list, p)
					}
				}
			}
		} else if isForgeRateLimit(openErr) {
			return nil, openErr
		}
	}
	if len(list) == 0 {
		return nil, nil
	}
	chosen := list[0]
	for _, p := range list[1:] {
		if p.State == "open" && chosen.State != "open" {
			chosen = p
			break
		}
	}
	pr := chosen.toPullRequestInfo()
	if ci, _, err := ghRESTChecks(ctx, cwd, host, repoPath, pr.HeadSHA); err == nil {
		pr.Checks = ci
	}
	return &pr, nil
}

// prChecksREST fetches one pull request and its CI checks over REST.
func (s *Service) prChecksREST(ctx context.Context, cwd string, number int) (*protocol.PullRequestInfo, error) {
	if number <= 0 {
		pr, err := s.lookupGitHubPRREST(ctx, cwd)
		if err != nil || pr == nil {
			return pr, err
		}
		number = pr.Number
	}
	host, owner, name, ok := s.githubRepoFromRemote(ctx, cwd)
	if !ok {
		return nil, errNoGitHubRemote
	}
	repoPath := githubRepoAPIPath(owner, name)
	n := strconv.Itoa(number)
	out, err := runGitHubREST(ctx, cwd, host, repoPath+"/pulls/"+n)
	if err != nil {
		return nil, err
	}
	var raw ghRESTPull
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	if raw.Number == 0 {
		return nil, fmt.Errorf("pull request #%d not found", number)
	}
	pr := raw.toPullRequestInfo()
	if pr.Checks, _, err = ghRESTChecks(ctx, cwd, host, repoPath, pr.HeadSHA); err != nil {
		return nil, err
	}
	if revOut, err := runGitHubREST(ctx, cwd, host, repoPath+"/pulls/"+n+"/reviews?per_page=100"); err == nil {
		var reviews []ghRESTReview
		if json.Unmarshal(revOut, &reviews) == nil {
			pr.ReviewDecision = ghRESTReviewDecision(reviews)
		}
	}
	return &pr, nil
}

// prCheckoutTargetREST resolves PR checkout metadata over REST when GraphQL is rate-limited.
func (s *Service) prCheckoutTargetREST(ctx context.Context, repoRoot string, number int) (PullRequestCheckoutTarget, error) {
	host, owner, name, ok := s.githubRepoFromRemote(ctx, repoRoot)
	if !ok {
		return PullRequestCheckoutTarget{}, errNoGitHubRemote
	}
	out, err := runGitHubREST(ctx, repoRoot, host, githubRepoAPIPath(owner, name)+"/pulls/"+strconv.Itoa(number))
	if err != nil {
		return PullRequestCheckoutTarget{}, err
	}
	var pr ghRESTPull
	if err := json.Unmarshal(out, &pr); err != nil {
		return PullRequestCheckoutTarget{}, err
	}
	if pr.Number == 0 {
		return PullRequestCheckoutTarget{}, fmt.Errorf("pull request #%d not found", number)
	}
	t := PullRequestCheckoutTarget{
		Number:      pr.Number,
		BaseRefName: pr.Base.Ref,
		HeadRefName: pr.Head.Ref,
		RemoteNames: s.remotesForRepository(ctx, repoRoot, owner+"/"+name),
	}
	if pr.Head.User != nil {
		t.HeadOwner = pr.Head.User.Login
	}
	if pr.Head.Repo != nil {
		if t.HeadOwner == "" && pr.Head.Repo.Owner != nil {
			t.HeadOwner = pr.Head.Repo.Owner.Login
		}
		t.HeadRepoURL = cmp.Or(pr.Head.Repo.CloneURL, pr.Head.Repo.HTMLURL)
		t.HeadRepoSSHURL = pr.Head.Repo.SSHURL
		if pr.Base.Repo != nil && pr.Head.Repo.FullName != "" && pr.Base.Repo.FullName != "" {
			t.IsCrossRepository = !strings.EqualFold(pr.Head.Repo.FullName, pr.Base.Repo.FullName)
		} else if pr.Head.Repo.FullName != "" {
			t.IsCrossRepository = !strings.EqualFold(pr.Head.Repo.FullName, owner+"/"+name)
		}
	}
	return t, nil
}

// prActivityREST reads a PR's comments, reviews and inline review comments over REST.
func (s *Service) prActivityREST(ctx context.Context, cwd string, number int) (protocol.PRTimeline, error) {
	if number <= 0 {
		pr, err := s.lookupGitHubPRREST(ctx, cwd)
		if err != nil {
			return protocol.PRTimeline{}, err
		}
		if pr == nil {
			return protocol.PRTimeline{}, errors.New("no pull request for the current branch")
		}
		number = pr.Number
	}
	host, owner, name, ok := s.githubRepoFromRemote(ctx, cwd)
	if !ok {
		return protocol.PRTimeline{}, errNoGitHubRemote
	}
	repoPath := githubRepoAPIPath(owner, name)
	n := strconv.Itoa(number)
	tl := protocol.PRTimeline{Number: number}

	commentsOut, err := runGitHubREST(ctx, cwd, host, repoPath+"/issues/"+n+"/comments?per_page=100")
	if err != nil {
		return protocol.PRTimeline{}, err
	}
	var comments []ghRESTIssueComment
	if err := json.Unmarshal(commentsOut, &comments); err != nil {
		return protocol.PRTimeline{}, err
	}
	for _, c := range comments {
		tl.Items = append(tl.Items, protocol.PRTimelineItem{
			ID:        cmp.Or(c.NodeID, "comment-"+strconv.FormatInt(c.ID, 10)),
			Kind:      "comment",
			Author:    c.User.name(),
			Body:      c.Body,
			URL:       c.HTMLURL,
			CreatedAt: c.CreatedAt,
		})
	}

	reviewsOut, err := runGitHubREST(ctx, cwd, host, repoPath+"/pulls/"+n+"/reviews?per_page=100")
	if err != nil {
		return protocol.PRTimeline{}, err
	}
	var reviews []ghRESTReview
	if err := json.Unmarshal(reviewsOut, &reviews); err != nil {
		return protocol.PRTimeline{}, err
	}
	tl.ReviewDecision = ghRESTReviewDecision(reviews)
	reviewNodeIDs := make(map[int64]string, len(reviews))
	for _, r := range reviews {
		id := cmp.Or(r.NodeID, "review-"+strconv.FormatInt(r.ID, 10))
		reviewNodeIDs[r.ID] = id
		if r.SubmittedAt == nil || strings.EqualFold(r.State, "PENDING") {
			continue
		}
		tl.Items = append(tl.Items, protocol.PRTimelineItem{
			ID:          id,
			Kind:        "review",
			Author:      r.User.name(),
			Body:        r.Body,
			URL:         r.HTMLURL,
			CreatedAt:   *r.SubmittedAt,
			ReviewState: strings.ToLower(r.State),
		})
	}

	inlineOut, err := runGitHubREST(ctx, cwd, host, repoPath+"/pulls/"+n+"/comments?per_page=100")
	if err != nil {
		return protocol.PRTimeline{}, err
	}
	var inline []ghRESTReviewComment
	if err := json.Unmarshal(inlineOut, &inline); err != nil {
		return protocol.PRTimeline{}, err
	}
	rootNodeID := make(map[int64]string, len(inline))
	for _, c := range inline {
		if c.InReplyToID == 0 {
			rootNodeID[c.ID] = cmp.Or(c.NodeID, "thread-"+strconv.FormatInt(c.ID, 10))
		}
	}
	for _, c := range inline {
		threadKey := c.ID
		if c.InReplyToID != 0 {
			threadKey = c.InReplyToID
		}
		threadID := cmp.Or(rootNodeID[threadKey], "thread-"+strconv.FormatInt(threadKey, 10))
		line, start := 0, 0
		if c.Line != nil {
			line = *c.Line
		} else if c.OriginalLine != nil {
			line = *c.OriginalLine
		}
		if c.StartLine != nil {
			start = *c.StartLine
		}
		tl.Items = append(tl.Items, protocol.PRTimelineItem{
			ID:         cmp.Or(c.NodeID, "inline-"+strconv.FormatInt(c.ID, 10)),
			Kind:       "review_comment",
			Author:     c.User.name(),
			Body:       c.Body,
			URL:        c.HTMLURL,
			CreatedAt:  c.CreatedAt,
			ReviewID:   reviewNodeIDs[c.PullRequestReviewID],
			ThreadID:   threadID,
			Path:       c.Path,
			Line:       line,
			StartLine:  start,
			IsOutdated: c.Line == nil && c.OriginalLine != nil,
		})
	}
	sortTimeline(tl.Items)
	return tl, nil
}

// listGitHubIssuesREST lists repository issues over REST when `gh issue list` hits GraphQL rate limits.
func (s *Service) listGitHubIssuesREST(ctx context.Context, cwd, state string, limit int) ([]protocol.ForgeIssue, error) {
	host, owner, name, ok := s.githubRepoFromRemote(ctx, cwd)
	if !ok {
		return nil, errNoGitHubRemote
	}
	if state == "" {
		state = "open"
	}
	limit = pageLimit(limit, 30, 100)
	q := url.Values{
		"state":    {strings.ToLower(state)},
		"per_page": {strconv.Itoa(limit)},
	}
	out, err := runGitHubREST(ctx, cwd, host, githubRepoAPIPath(owner, name)+"/issues?"+q.Encode())
	if err != nil {
		return nil, err
	}
	var raw []githubIssueAPI
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	res := make([]protocol.ForgeIssue, 0, len(raw))
	for _, r := range raw {
		if r.PullRequest != nil {
			continue
		}
		res = append(res, r.toIssue())
	}
	return res, nil
}

// getGitHubIssueREST fetches a single issue over REST when `gh issue view` hits GraphQL rate limits.
func (s *Service) getGitHubIssueREST(ctx context.Context, cwd string, number int) (*protocol.ForgeIssue, error) {
	host, owner, name, ok := s.githubRepoFromRemote(ctx, cwd)
	if !ok {
		return nil, errNoGitHubRemote
	}
	out, err := runGitHubREST(ctx, cwd, host, githubRepoAPIPath(owner, name)+"/issues/"+strconv.Itoa(number))
	if err != nil {
		return nil, err
	}
	var raw githubIssueAPI
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	is := raw.toIssue()
	return &is, nil
}

// prTimelineREST fetches reviews and conversation comments for PRTimeline over REST.
func (s *Service) prTimelineREST(ctx context.Context, cwd string, number int) ([]protocol.PullRequestTimelineItem, error) {
	tl, err := s.prActivityREST(ctx, cwd, number)
	if err != nil {
		return nil, err
	}
	var items []protocol.PullRequestTimelineItem
	for _, it := range tl.Items {
		switch it.Kind {
		case "review":
			items = append(items, protocol.PullRequestTimelineItem{Kind: "review", Author: it.Author, State: it.ReviewState, Body: it.Body, CreatedAt: it.CreatedAt})
		case "comment":
			items = append(items, protocol.PullRequestTimelineItem{Kind: "comment", Author: it.Author, Body: it.Body, URL: it.URL, CreatedAt: it.CreatedAt})
		}
	}
	return items, nil
}
