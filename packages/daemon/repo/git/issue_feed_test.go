//go:build !js

package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// answerForgeCLI answers forge API reads by their endpoint and records them.
func answerForgeCLI(t *testing.T, answer func(endpoint string, query url.Values) (string, error)) *[]string {
	t.Helper()
	installFakeForgeCLI(t, nil, nil)
	var asked []string
	forgeCLI = func(_ context.Context, _, _ string, args ...string) (string, error) {
		if len(args) < 2 || args[0] != "api" {
			return "", fmt.Errorf("unexpected call %v", args)
		}
		asked = append(asked, args[1])
		path, query, _ := strings.Cut(args[1], "?")
		v, err := url.ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		return answer(path, v)
	}
	return &asked
}

func numbers(issues []FeedIssue) []int {
	var out []int
	for _, i := range issues {
		out = append(out, i.Number)
	}
	return out
}

func TestReadIssueFeedOfGitHub(t *testing.T) {
	repo, _ := newForgeRepo(t, "https://github.com/acme/rocket.git", "work")
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	// A page is full of 100, the pull requests among them included.
	page := func(from, n int) string {
		var list []map[string]any
		for i := from; i < from+n; i++ {
			is := map[string]any{"number": i, "title": "T", "state": "open", "html_url": fmt.Sprintf("https://github.com/acme/rocket/issues/%d", i), "updated_at": start.Add(time.Duration(i) * time.Minute), "author_association": "MEMBER"}
			switch i % 3 {
			case 1:
				is["author_association"] = "CONTRIBUTOR"
			case 2:
				is["pull_request"] = map[string]any{}
			}
			list = append(list, is)
		}
		b, _ := json.Marshal(list)
		return string(b)
	}
	total := 130
	asked := answerForgeCLI(t, func(path string, q url.Values) (string, error) {
		if path != "repos/acme/rocket/issues" {
			return "", errors.New("unexpected " + path)
		}
		p, from := 0, 0
		fmt.Sscan(q.Get("page"), &p)
		if since, err := time.Parse(time.RFC3339, q.Get("since")); err == nil {
			from = int(since.Sub(start) / time.Minute)
		}
		from += (p - 1) * 100
		return page(from, min(100, max(0, total-from))), nil
	})
	svc := NewService()
	feed, err := svc.ReadIssueFeed(t.Context(), repo, "good first issue", time.Time{})
	if err != nil || !feed.Complete || len(feed.Issues) != 87 || !feed.Next.Equal(start.Add(129*time.Minute)) {
		t.Fatalf("%d issues up to %v, complete %v, %v", len(feed.Issues), feed.Next, feed.Complete, err)
	}
	if feed.Issues[0].Outside || !feed.Issues[1].Outside || slices.Contains(numbers(feed.Issues), 2) {
		t.Fatalf("issues: %+v", feed.Issues[:2])
	}
	if q := (*asked)[0]; !strings.Contains(q, "state=open") || !strings.Contains(q, "labels=good+first+issue") || strings.Contains(q, "since") {
		t.Errorf("asked %s", q)
	}

	// What changed is read the oldest change first, so a long list goes on where it stopped.
	*asked, total = nil, 1000
	feed, err = svc.ReadIssueFeed(t.Context(), repo, "good first issue", start)
	// Each page starts with the last change of the one before.
	if err != nil || feed.Complete || !feed.Next.Equal(start.Add(495*time.Minute)) || len(*asked) != 5 {
		t.Fatalf("up to %v, complete %v, %d pages, %v", feed.Next, feed.Complete, len(*asked), err)
	}
	if q := (*asked)[0]; !strings.Contains(q, "state=all") || !strings.Contains(q, "since=2026-12-01T10%3A00%3A00Z") || !strings.Contains(q, "direction=asc") || strings.Contains(q, "labels") {
		t.Errorf("asked %s", q)
	}
}

func TestReadIssueFeedOfOtherForges(t *testing.T) {
	const updated = `"updated_at":"2026-12-01T10:00:00Z"`
	for _, c := range []struct {
		forge, origin, list, private, public string
	}{
		{"gitlab", "https://gitlab.com/acme/rocket.git", `[{"iid":3,"title":"Leak","description":"Fuel","state":"opened","web_url":"https://gitlab.com/acme/rocket/-/issues/3",` + updated + `}]`, `{"visibility":"private"}`, `{"visibility":"public"}`},
		{"codeberg", "https://codeberg.org/acme/rocket.git", `[{"number":3,"title":"Leak","body":"Fuel","state":"open","html_url":"https://codeberg.org/acme/rocket/issues/3",` + updated + `}]`, `{"private":true}`, `{"private":false}`},
	} {
		for _, private := range []bool{true, false} {
			repo, _ := newForgeRepo(t, c.origin, "work")
			answerForgeCLI(t, func(path string, q url.Values) (string, error) {
				switch {
				case strings.HasSuffix(path, "/issues"):
					if q.Get("page") != "1" {
						return "[]", nil
					}
					return c.list, nil
				case private:
					return c.private, nil
				}
				return c.public, nil
			})
			feed, err := NewService().ReadIssueFeed(t.Context(), repo, "", time.Time{})
			if err != nil || len(feed.Issues) != 1 || !feed.Complete || feed.Next.IsZero() {
				t.Fatalf("%s: %+v, %v", c.forge, feed, err)
			}
			if i := feed.Issues[0]; i.Number != 3 || i.State != "open" || i.Body != "Fuel" || i.URL == "" || i.Outside == private {
				t.Errorf("%s, private %v: %+v", c.forge, private, i)
			}
		}
	}
}

func TestOpenIssueOnEveryForge(t *testing.T) {
	for _, c := range []struct {
		origin, answer, endpoint, url string
		labels                        any
	}{
		{"https://github.com/acme/rocket.git", `{"number":9,"html_url":"https://github.com/acme/rocket/issues/9","state":"open"}`, "repos/acme/rocket/issues", "https://github.com/acme/rocket/issues/9", []any{"bug"}},
		{"https://gitlab.com/acme/rocket.git", `{"iid":9,"web_url":"https://gitlab.com/acme/rocket/-/issues/9","state":"opened"}`, "projects/:fullpath/issues", "https://gitlab.com/acme/rocket/-/issues/9", "bug"},
		{"https://codeberg.org/acme/rocket.git", `{"number":9,"html_url":"https://codeberg.org/acme/rocket/issues/9","state":"open"}`, "repos/acme/rocket/issues", "https://codeberg.org/acme/rocket/issues/9", []any{float64(12)}},
	} {
		repo, _ := newForgeRepo(t, c.origin, "work")
		answerForgeCLI(t, func(string, url.Values) (string, error) {
			return `[{"id":11,"name":"docs"},{"id":12,"name":"bug"}]`, nil
		})
		answer := c.answer
		sent := installFakeForgeInput(t, func(recordedRequest) (string, error) { return answer, nil })
		issue, err := NewService().OpenIssue(t.Context(), repo, "Leak", "Fuel", "bug")
		if err != nil || issue.Number != 9 || issue.URL != c.url || issue.State != "open" {
			t.Fatalf("%s: %+v, %v", c.origin, issue, err)
		}
		reqs := sent.requests()
		if len(reqs) != 1 || !slices.Contains(reqs[0].Args, c.endpoint) || reqs[0].Body["title"] != "Leak" || fmt.Sprint(reqs[0].Body["labels"]) != fmt.Sprint(c.labels) {
			t.Errorf("%s: sent %+v", c.origin, reqs)
		}
		// tea reports a refusal as an answer.
		answer = `{"message":"you may not"}`
		if _, err := NewService().OpenIssue(t.Context(), repo, "Leak", "Fuel", ""); err == nil {
			t.Errorf("%s: a refusal opened an issue", c.origin)
		}
	}
}

// Gitea sends the newest first, so where one reading ends early says nothing about the older changes.
func TestReadIssueFeedOfGiteaMissesNoChange(t *testing.T) {
	repo, _ := newForgeRepo(t, "https://codeberg.org/acme/rocket.git", "work")
	start, total := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), maxFeedChanged+120
	answerForgeCLI(t, func(path string, q url.Values) (string, error) {
		if !strings.HasSuffix(path, "/issues") {
			return `{"private":true}`, nil
		}
		page := 0
		fmt.Sscan(q.Get("page"), &page)
		list := []map[string]any{}
		for n := total - (page-1)*giteaIssuePage; n > max(0, total-page*giteaIssuePage); n-- {
			list = append(list, map[string]any{"number": n, "title": "Leak", "state": "open", "html_url": fmt.Sprintf("https://codeberg.org/acme/rocket/issues/%d", n), "updated_at": start.Add(time.Duration(n) * time.Minute)})
		}
		b, err := json.Marshal(list)
		return string(b), err
	})
	feed, err := NewService().ReadIssueFeed(t.Context(), repo, "", start)
	if err != nil || !feed.Complete || len(feed.Issues) != total || !feed.Next.Equal(start.Add(time.Duration(total)*time.Minute)) {
		t.Fatalf("%d of %d changes up to %v, complete %v, %v", len(feed.Issues), total, feed.Next, feed.Complete, err)
	}
	// The open issues of a new board stay limited.
	if feed, err := NewService().ReadIssueFeed(t.Context(), repo, "", time.Time{}); err != nil || feed.Complete || len(feed.Issues) != maxFeedOpen {
		t.Fatalf("%d open issues, complete %v, %v", len(feed.Issues), feed.Complete, err)
	}
}

// An issue that changes while the pages are read moves to the end, and all behind it move up by one: the one after a page would be on neither.
func TestReadIssueFeedMissesNothingThatMovesMeanwhile(t *testing.T) {
	repo, _ := newForgeRepo(t, "https://github.com/acme/rocket.git", "work")
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	type change struct {
		number int
		at     time.Time
	}
	var changes []change
	for i := range 250 {
		// Many changes in one second, as a script that labels issues leaves them, fill more than a page.
		changes = append(changes, change{i + 1, start.Add(time.Duration(max(0, i-120)) * time.Second)})
	}
	last := start.Add(time.Hour)
	reads := 0
	answerForgeCLI(t, func(_ string, q url.Values) (string, error) {
		since, err := time.Parse(time.RFC3339, q.Get("since"))
		if err != nil {
			return "", err
		}
		page := 0
		fmt.Sscan(q.Get("page"), &page)
		var list []map[string]any
		for _, c := range changes {
			if !c.at.Before(since) {
				list = append(list, map[string]any{"number": c.number, "title": "T", "state": "open", "updated_at": c.at, "author_association": "MEMBER"})
			}
		}
		list = list[min(len(list), (page-1)*githubIssuePage):min(len(list), page*githubIssuePage)]
		if reads++; reads == 2 {
			moved := slices.IndexFunc(changes, func(c change) bool { return c.number == 150 })
			changes = append(slices.Delete(changes, moved, moved+1), change{150, last})
		}
		b, err := json.Marshal(list)
		return string(b), err
	})
	feed, err := NewService().ReadIssueFeed(t.Context(), repo, "", start)
	if err != nil || !feed.Complete || !feed.Next.Equal(last) {
		t.Fatalf("up to %v, complete %v, %v", feed.Next, feed.Complete, err)
	}
	got := numbers(feed.Issues)
	slices.Sort(got)
	if len(got) != 250 || len(slices.Compact(got)) != 250 {
		for n := 1; n <= 250; n++ {
			if !slices.Contains(got, n) {
				t.Errorf("issue %d was skipped", n)
			}
		}
		t.Fatalf("%d issues, want each of 250 once", len(got))
	}
}

// openIssueList answers for a forge with the open issues from the highest number down, and calls after when a page was answered. Those that pulls names are pull requests.
func openIssueList(t *testing.T, open *[]int, size int, pulls func(int) bool, after func(asked int)) *[]string {
	t.Helper()
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	reads := 0
	return answerForgeCLI(t, func(path string, q url.Values) (string, error) {
		if !strings.HasSuffix(path, "/issues") {
			return `{"private":true,"visibility":"private"}`, nil
		}
		page := 0
		fmt.Sscan(q.Get("page"), &page)
		list := []map[string]any{}
		for _, n := range (*open)[min(len(*open), (page-1)*size):min(len(*open), page*size)] {
			is := map[string]any{"number": n, "iid": n, "title": "Leak", "state": "open", "updated_at": start.Add(time.Duration(n) * time.Minute), "author_association": "MEMBER"}
			if pulls(n) {
				is["pull_request"] = map[string]any{}
			}
			list = append(list, is)
		}
		reads++
		after(reads)
		b, err := json.Marshal(list)
		return string(b), err
	})
}

// An issue that is closed after its page was read moves all behind it up by one. The one that moves to the page before has not changed itself, so no later reading would bring it.
func TestReadIssueFeedMissesNoOpenIssueWhenAnotherIsClosed(t *testing.T) {
	none := func(int) bool { return false }
	for _, c := range []struct {
		name, origin string
		size         int
		pulls        func(int) bool
	}{
		{"github", "https://github.com/acme/rocket.git", githubIssuePage, none},
		{"github pull request", "https://github.com/acme/rocket.git", githubIssuePage, func(n int) bool { return n == 140 }},
		{"gitlab", "https://gitlab.com/acme/rocket.git", gitlabIssuePage, none},
		{"codeberg", "https://codeberg.org/acme/rocket.git", giteaIssuePage, none},
	} {
		t.Run(c.name, func(t *testing.T) {
			repo, _ := newForgeRepo(t, c.origin, "work")
			var open, want []int
			for n := 150; n > 0; n-- {
				open = append(open, n)
				if n != 140 {
					want = append(want, n)
				}
			}
			openIssueList(t, &open, c.size, c.pulls, func(asked int) {
				if asked == 1 {
					open = slices.Clone(want)
				}
			})
			feed, err := NewService().ReadIssueFeed(t.Context(), repo, "", time.Time{})
			if err != nil || !feed.Complete {
				t.Fatalf("complete %v, %v", feed.Complete, err)
			}
			if got := numbers(feed.Issues); !slices.Equal(got, want) {
				for _, n := range want {
					if !slices.Contains(got, n) {
						t.Errorf("issue %d was skipped", n)
					}
				}
				t.Errorf("%d issues, want the %d that are open", len(got), len(want))
			}
		})
	}
}

func TestReadIssueFeedAsksNoMoreThanItNeeds(t *testing.T) {
	repo, _ := newForgeRepo(t, "https://github.com/acme/rocket.git", "work")
	var open []int
	for n := 1000; n > 0; n-- {
		open = append(open, n)
	}
	none := func(int) bool { return false }
	// Two pages are the limit, and the first is compared.
	asked := openIssueList(t, &open, githubIssuePage, none, func(int) {})
	if feed, err := NewService().ReadIssueFeed(t.Context(), repo, "", time.Time{}); err != nil || feed.Complete || len(feed.Issues) != maxFeedOpen || len(*asked) != 3 {
		t.Errorf("%d issues of a large repository, complete %v, %d requests, %v", len(feed.Issues), feed.Complete, len(*asked), err)
	}
	few := open[:40]
	asked = openIssueList(t, &few, githubIssuePage, none, func(int) {})
	if feed, err := NewService().ReadIssueFeed(t.Context(), repo, "", time.Time{}); err != nil || !feed.Complete || len(feed.Issues) != 40 || len(*asked) != 1 {
		t.Errorf("%d issues of a small repository, complete %v, %d requests, %v", len(feed.Issues), feed.Complete, len(*asked), err)
	}
	// A list that never stands still is no list to begin with, and the next sync tries again.
	asked = openIssueList(t, &open, githubIssuePage, none, func(int) { open = open[1:] })
	if feed, err := NewService().ReadIssueFeed(t.Context(), repo, "", time.Time{}); err == nil || len(*asked) != 2*maxOpenRounds {
		t.Errorf("%d issues after %d requests, %v", len(feed.Issues), len(*asked), err)
	}
}
