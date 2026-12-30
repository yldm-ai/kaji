package protocol

import (
	"strings"
	"testing"
)

func TestRoutineAsk(t *testing.T) {
	for _, text := range []string{
		"Should I push?",
		"Should I push the branch and open a PR?",
		"All tests pass. Should I push `fix/login-redirect` and open a pull request against main?",
		"Do you want me to commit and push these changes, or leave them local?",
		"Permission to push the branch and open a merge request",
		"Let me know if you'd like me to push this and open a PR.",
		"Shall I open the PR as a draft or ready for review?",
		"Step 1 is complete and its tests pass. Should I continue with step 2?",
		"OK to proceed?",
		"May I go ahead?",
		"Want me to push the branch so Muse can open the PR?",
		"Shall I open the PR or leave it to Muse?",
		"Should I push the branch so that Muse can open the merge request?",
		"Should I run the tests and continue?",
		"Would you like me to continue with the implementation?",
		"Should I go ahead and implement the fix?",
		"Should I start on the next part?",
		"Want me to keep going?",
		"Just say the word and I will push.",
		"Ready for your go-ahead to push.",
	} {
		if !RoutineAsk(text) {
			t.Errorf("not routine: %q", text)
		}
	}
	for _, text := range []string{
		"",
		"Should I drop the old users table?",
		"Should I push and delete the old branch?",
		"Should I force push?",
		"The branch has diverged, so this needs a force-push. Should I push?",
		"Should I push to main?",
		"Should I push to origin/main?",
		"Should I merge the PR?",
		"Should I merge, request a review or wait?",
		"Should I push so that Muse can merge the PR?",
		"Should I push so that Muse can deploy it?",
		"Should I push or leave it to Muse to delete the branch?",
		"Should I start the server?",
		"Should I run the migration and continue?",
		"Should I start over?",
		"Should I run it?",
		"Should I push and then merge the pull request?",
		"Pushing deploys to production. Should I push?",
		"The diff contains an API key. Should I push?",
		"The next step deletes the staging data. Should I continue?",
		"I will migrate the accounts now. Continue?",
		"The larger node costs $40 a day. Should I proceed?",
		"I would email the customers next. Shall I go ahead?",
		"Should I use a modal or a page for the settings?",
		"Which branch should I push to?",
		"How should I continue?",
		"Should I open the PR upstream?",
		"Should I push? Should I also drop the cache table?",
		"Should I push the branch? It also…",
		"要推送吗？",
	} {
		if RoutineAsk(text) {
			t.Errorf("routine: %q", text)
		}
	}
}

func TestTrailingAsk(t *testing.T) {
	for _, c := range []struct {
		reply   string
		asks    bool
		routine bool
	}{
		{"The redirect is fixed and I removed the unused helper. All 42 tests pass.\n\nShould I push the branch and open a PR?", true, true},
		{"Fixed.\n\n- `a.go`: the redirect\n- `b.go`: its test\n\nWant me to push?", true, true},
		{"Why did it fail? The cache was stale.\n\nIt is fixed and pushed.", false, false},
		{"Done. The pull request is open.", false, false},
		{"Done. Let me know if you have any questions.", false, false},
		{"```sh\nwhat?\n```", false, false},
		{"", false, false},
		{"All 42 tests pass.\n\nThe branch is ready. Just say the word and I will push.", true, true},
		{"Everything is in place.\n\nReady for your go-ahead to drop the old table.", true, false},
		{"The old table is unused.\n\nShould I drop it?", true, false},
		{"Should I drop the old table?\n\nAlso, should I push?", true, false},
		{"Should I push?\n\n1. Push and open a PR\n2. Rewrite it with the new API", true, false},
		{"Two layouts work. Which one do you prefer?\n\n- tabs\n- a list", true, false},
		{"已经完成。要删除旧表吗？", true, false},
	} {
		ask, routine := TrailingAsk(c.reply)
		if (ask != "") != c.asks || routine != c.routine {
			t.Errorf("TrailingAsk(%q) = %q, %v", c.reply, ask, routine)
		}
	}
}

func TestRoutineAnswers(t *testing.T) {
	form := func(question string, options ...string) SessionQuestionRequest {
		item := SessionQuestionItem{Header: "Next", Question: question}
		for _, o := range options {
			item.Options = append(item.Options, SessionQuestionOption{Label: o})
		}
		return SessionQuestionRequest{Kind: "question", Questions: []SessionQuestionItem{item}}
	}
	for _, c := range []struct {
		form SessionQuestionRequest
		want string
	}{
		{form("Should I push the branch?"), RoutineAnswer},
		{form("Should I push the branch?", "No", "Yes"), "Yes"},
		{form("Should I push and open a PR?", "Push only", "Push", "Push and open PR (Recommended)", "Leave it local"), "Push and open PR (Recommended)"},
		{form("Should I open the PR?", "Open a draft PR", "Open a ready PR"), "Open a ready PR"},
		{form("Should I push?", "Push", "Push and merge"), ""},
		{form("Should I push?", "Push", "Start over with SQLite"), ""},
		{form("Should I push?", "Not now", "Later"), ""},
		{form("Should I delete the bucket?", "Yes", "No"), ""},
	} {
		got, ok := RoutineAnswers(c.form)
		if ok != (c.want != "") || got["Next"] != c.want {
			t.Errorf("%+v: %q, %v, want %q", c.form.Questions, got, ok, c.want)
		}
	}
	// What an option says it does counts like a sentence beside the question.
	for _, c := range []struct {
		question, description, want string
	}{
		{"Should I continue?", "Go on with the refactoring", "Yes"},
		{"Should I continue?", "Drops the old table and creates it again", ""},
		{"Should I push the branch?", "Your next pull request will show it", "Yes"},
		{"Should I push the branch?", "This deploys to production", ""},
	} {
		q := form(c.question, "Yes", "No")
		q.Questions[0].Options[0].Description = c.description
		if got, ok := RoutineAnswers(q); ok != (c.want != "") || got["Next"] != c.want {
			t.Errorf("%q with %q: %q, %v, want %q", c.question, c.description, got, ok, c.want)
		}
	}
	plan := form("Should I continue?")
	plan.Kind = "plan"
	two := form("Should I push?")
	two.Questions = append(two.Questions, SessionQuestionItem{Header: "Data", Question: "Should I wipe the data?"})
	many := form("Should I push?", "Yes", "No")
	many.Questions[0].MultiSelect = true
	for _, q := range []SessionQuestionRequest{plan, two, many, {Kind: "question", Title: "Should I push?"}} {
		if got, ok := RoutineAnswers(q); ok {
			t.Errorf("%+v is answered with %q", q, got)
		}
	}
	// The policy's own answer never asks anything, or a session that repeats it would be answered again.
	if strings.Contains(RoutineAnswer, "?") {
		t.Error("the answer asks a question")
	}
}

func TestSessionDispatched(t *testing.T) {
	labels := func(by TaskDispatcher) SessionSnapshot {
		return SessionSnapshot{Labels: map[string]string{LabelDispatchedBy: by.Label()}}
	}
	for name, c := range map[string]struct {
		snap SessionSnapshot
		ws   Workspace
		want bool
	}{
		"the app":          {SessionSnapshot{}, Workspace{CreatedBy: ProvenanceUser}, false},
		"a phone":          {labels(TaskDispatcher{Kind: string(ProvenanceOtherClient)}), Workspace{}, false},
		"unknown":          {SessionSnapshot{}, Workspace{}, false},
		"the command line": {SessionSnapshot{}, Workspace{CreatedBy: ProvenanceCLI}, true},
		"another host":     {labels(TaskDispatcher{Kind: TaskBySession, SessionID: "se-1"}), Workspace{}, true},
		"a task":           {SessionSnapshot{Labels: map[string]string{LabelTaskKey: "X-1"}}, Workspace{CreatedBy: ProvenanceUser}, true},
		"a session":        {SessionSnapshot{ParentSessionID: "se-1"}, Workspace{}, true},
		"a side chat":      {SessionSnapshot{ParentSessionID: "se-1", SideChatOf: "se-1"}, Workspace{}, false},
		"a board":          {SessionSnapshot{}, Workspace{BoardCardID: "c"}, true},
	} {
		if got := SessionDispatched(c.snap, c.ws); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
