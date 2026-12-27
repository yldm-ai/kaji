package protocol

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Routine asks: a session that was given its work asks whether to push, to open a pull request or to go on. The standing policy answers these, so nobody has to. Everything else is for a person.
//
// Note: why a list of known words decides instead of a list of dangerous ones, see .agents/notes/implemented/feature/2026-12-27-routine-asks-are-answered-by-policy.md.

// DispatchedWorkPolicy tells a session that was given its work what it does without asking.
const DispatchedWorkPolicy = "This work was given to you to finish without supervision. When it changes code in a repository with a remote, commit it, push your branch and open a pull request that is ready for review, not a draft, as soon as it is complete and its tests pass. Do not ask whether to push, to open the pull request or to go on with the next step: the answer is yes. Do not merge the pull request yourself. What the task says goes first where it says otherwise. Ask, and wait for the answer, only when a real decision is missing: what the product should do, spending money, deleting or overwriting something that cannot be brought back, or sending something to people or services outside the project."

// RoutineAnswer is what a session that asked a routine question is told.
const RoutineAnswer = "Yes, go on without asking. By standing policy, push your branch and open a pull request that is ready for review, not a draft, once the work is complete; do not merge it. If your task says otherwise, follow the task. This covers nothing else: still ask before a product decision, spending money, anything destructive, or sending something outside the project."

// SessionDispatched reports whether a was given its work by a session, a script, a board, a schedule or a control center, rather than by a person who sits in front of it. ws is its workspace.
func SessionDispatched(a SessionSnapshot, ws Workspace) bool {
	if a.SideChatOf != "" || a.Labels["kaji.bot_role"] != "" {
		return false
	}
	if a.Labels[LabelTaskKey] != "" || a.ParentSessionID != "" || a.Labels[LabelScheduleID] != "" || a.Labels[LabelScheduleRun] != "" || ws.BoardCardID != "" || ws.CreatorSessionID != "" {
		return true
	}
	kind := string(ws.CreatedBy)
	if by := a.Labels[LabelDispatchedBy]; by != "" {
		kind = ParseTaskDispatcher(by).Kind
	}
	switch kind {
	case TaskBySession, TaskByBoard, string(ProvenanceCLI), string(ProvenanceMCPSession), string(ProvenanceSchedule):
		return true
	}
	return false
}

func wordSet(words string) map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsSeq(words) {
		out[w] = true
	}
	return out
}

var (
	// routineWords are all the words a routine ask may have. One that is not here makes the ask a matter for a person, so words that name a choice, a cost or a risk are left out on purpose, and so are what, which and how, which ask for more than a yes.
	routineWords = wordSet(`
		a an the this that these those it its it's them they and or to of for on in as at with by from if so then also now just both all everything
		i i'd i'll i'm me my we us our you you'd your
		is are am be do does don't not no yes ok okay sure please should shall can could may would will want like need ready good fine done complete completed finished
		let know tell confirm confirmation whether approval approve permission allowed waiting before after first already
		push pushing pushed commit committing commits committed open opening opened create creating raise raising
		pr prs pull request requests branch branches remote origin github gitlab repo repository change changes code diff fix work draft review reviewed reviewing look against targeting
		continue continuing proceed proceeding go going ahead on keep resume move forward next step steps phase part rest remaining task tasks
		leave wait hold off stop here local locally later instead recommended only
		have has yet once say word go-ahead start starting begin beginning implement implementing implementation run running test tests suite`)
	// routineRefusals are the words by which an option says that the session should not go on.
	routineRefusals = wordSet("no not don't leave wait hold off stop later local locally draft first before only instead review reviewing look")
	pushWords       = wordSet("push pushing pr prs commit committing")
	goOnWords       = wordSet("continue continuing proceed proceeding resume implement implementing")
	// beginWords go on only with what the task has left, see routineTokens.
	beginWords = wordSet("start starting begin beginning")
	restWords  = wordSet("next step steps phase part rest remaining implementation task tasks")

	// othersOpen is what is left to somebody else, who opens the pull request once the branch is there: "so that Alex can open the PR", "or leave it to Alex".
	othersOpen = regexp.MustCompile(`\b(so( that)? [\w-]+ can (open|create|raise|review) (it|(the|a) (pr|pull request))|(or|and) (leave|hand) (it|that|this) (to|over to) [\w-]+)\b`)

	routineReplacer = strings.NewReplacer("’", "'", "‘", "'", "`", "", "*", "", "？", "?\n", "。", ".\n", "！", "!\n")

	baseBranch   = regexp.MustCompile(`\b(against|targeting) (origin/)?(main|master|develop)\b`)
	webAddress   = regexp.MustCompile(`https?://\S+`)
	codeBlock    = regexp.MustCompile("(?s)```.*?(```|$)")
	pullRequests = regexp.MustCompile(`\bmerge[- ]request`)
	listItem     = regexp.MustCompile(`^\s*([-*+•]|\d+[.)]|[a-z][.)])\s+\S`)

	// askPhrase starts a request that has no question mark.
	askPhrase = regexp.MustCompile(`\b(let me know|tell me|please (confirm|approve|decide|choose|advise)|(waiting for|awaiting|need|ready for) your|say the word|confirm whether|your call|up to you)\b`)
	// courtesy closes a finished reply and asks for nothing.
	courtesy = regexp.MustCompile(`\blet me know if (you|there|anything|something)\b`)

	// riskyContext beside an ask means that even a push or the next step can do harm.
	riskyContext = regexp.MustCompile(`\b(force|forced|force-push\w*|diverged|rewrit\w+ (the )?history|secrets?|credentials?|passwords?|api keys?|private keys?|deploy\w*|production|prod|publish\w*|releas\w+|irreversibl\w+|destructive\w*|cannot be undone|billing|paid|purchas\w+|charg(e|ed|es)|unless you|(will|would|must|to|then|i'll|i'd) (also )?(delete|drop|remove|wipe|overwrite|discard|reset|purge|truncate|send|email|e-mail|post|merge))\b`)
	// stepContext beside "should I continue?" says what comes next, which is then what the answer would allow.
	stepContext = regexp.MustCompile(`\b(will|would|i'll|i'd|going to|plan\w*|propos\w*|suggest\w*|recommend\w*|next|could|can|options?|either|alternativ\w*|instead|risk\w*|delet\w*|drop\w*|remov\w*|wip(e|es|ing)|overwrit\w*|reset\w*|migrat\w*|merg(e|es|ing)|cost\w*|spend\w*|buy|budget\w*|send\w*|email\w*|e-mail\w*|customers?|users?)\b|\$\d`)
)

func isPlainNumber(w string) bool {
	if len(w) > 0 && w[0] == '#' {
		w = w[1:]
	}
	if len(w) == 0 {
		return false
	}
	for i := 0; i < len(w); i++ {
		if w[i] < '0' || w[i] > '9' {
			return false
		}
	}
	return true
}

func isWorkBranch(w string) bool {
	prefix, rest, ok := strings.Cut(w, "/")
	if !ok || len(rest) == 0 {
		return false
	}
	switch prefix {
	case "feat", "feature", "fix", "bugfix", "hotfix", "chore", "docs", "refactor", "perf", "test", "ci", "kaji":
	default:
		return false
	}
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '/' || c == '-') {
			return false
		}
	}
	return true
}

func lowerStringFast(s string) string {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 {
			return strings.ToLower(s)
		}
		if c >= 'A' && c <= 'Z' {
			b := make([]byte, len(s))
			copy(b, s[:i])
			for j := i; j < len(s); j++ {
				ch := s[j]
				if ch >= 0x80 {
					return strings.ToLower(s)
				}
				if ch >= 'A' && ch <= 'Z' {
					ch += 'a' - 'A'
				}
				b[j] = ch
			}
			return string(b)
		}
	}
	return s
}

func needsRoutineReplace(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '`' || c == '*' || c >= 0x80 {
			return true
		}
	}
	return false
}

func isASCIIOrUnicodeSpaceAt(s string) bool {
	c := s[0]
	if c < 0x80 {
		return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
	}
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsSpace(r)
}

// maybeRiskyContext is a zero-alloc prefilter that rejects lowercase sentences containing none of
// the required keyword stems of riskyContext before running the regexp engine.
func maybeRiskyContext(s string) bool {
	n := len(s)
	for i := 0; i < n; i++ {
		switch s[i] {
		case 'a':
			if strings.HasPrefix(s[i:], "api key") {
				return true
			}
		case 'b':
			if strings.HasPrefix(s[i:], "billing") {
				return true
			}
		case 'c':
			if strings.HasPrefix(s[i:], "credential") || strings.HasPrefix(s[i:], "cannot be undone") || strings.HasPrefix(s[i:], "charg") {
				return true
			}
		case 'd':
			if strings.HasPrefix(s[i:], "diverged") || strings.HasPrefix(s[i:], "deploy") || strings.HasPrefix(s[i:], "destructive") ||
				strings.HasPrefix(s[i:], "delete") || strings.HasPrefix(s[i:], "drop") || strings.HasPrefix(s[i:], "discard") {
				return true
			}
		case 'e':
			if strings.HasPrefix(s[i:], "email") || strings.HasPrefix(s[i:], "e-mail") {
				return true
			}
		case 'f':
			if strings.HasPrefix(s[i:], "force") {
				return true
			}
		case 'i':
			if strings.HasPrefix(s[i:], "irreversibl") {
				return true
			}
		case 'm':
			if strings.HasPrefix(s[i:], "merge") {
				return true
			}
		case 'o':
			if strings.HasPrefix(s[i:], "overwrite") {
				return true
			}
		case 'p':
			if strings.HasPrefix(s[i:], "password") || strings.HasPrefix(s[i:], "private key") || strings.HasPrefix(s[i:], "prod") ||
				strings.HasPrefix(s[i:], "publish") || strings.HasPrefix(s[i:], "paid") || strings.HasPrefix(s[i:], "purchas") ||
				strings.HasPrefix(s[i:], "purge") || strings.HasPrefix(s[i:], "post") {
				return true
			}
		case 'r':
			if strings.HasPrefix(s[i:], "rewrit") || strings.HasPrefix(s[i:], "releas") || strings.HasPrefix(s[i:], "remove") || strings.HasPrefix(s[i:], "reset") {
				return true
			}
		case 's':
			if strings.HasPrefix(s[i:], "secret") || strings.HasPrefix(s[i:], "send") {
				return true
			}
		case 't':
			if strings.HasPrefix(s[i:], "truncate") {
				return true
			}
		case 'u':
			if strings.HasPrefix(s[i:], "unless you") {
				return true
			}
		case 'w':
			if strings.HasPrefix(s[i:], "wipe") {
				return true
			}
		}
	}
	return false
}

func matchesRiskyContext(s string) bool {
	return maybeRiskyContext(s) && riskyContext.MatchString(s)
}

func maybeAskPhrase(s string) bool {
	n := len(s)
	for i := 0; i < n; i++ {
		switch s[i] {
		case 'a':
			if strings.HasPrefix(s[i:], "awaiting your") {
				return true
			}
		case 'c':
			if strings.HasPrefix(s[i:], "confirm whether") {
				return true
			}
		case 'l':
			if strings.HasPrefix(s[i:], "let me know") {
				return true
			}
		case 'n':
			if strings.HasPrefix(s[i:], "need your") {
				return true
			}
		case 'p':
			if strings.HasPrefix(s[i:], "please ") {
				return true
			}
		case 'r':
			if strings.HasPrefix(s[i:], "ready for your") {
				return true
			}
		case 's':
			if strings.HasPrefix(s[i:], "say the word") {
				return true
			}
		case 't':
			if strings.HasPrefix(s[i:], "tell me") {
				return true
			}
		case 'u':
			if strings.HasPrefix(s[i:], "up to you") {
				return true
			}
		case 'w':
			if strings.HasPrefix(s[i:], "waiting for your") {
				return true
			}
		case 'y':
			if strings.HasPrefix(s[i:], "your call") {
				return true
			}
		}
	}
	return false
}

// routineSentences splits text into sentences in lower case, a line of its own ending one too.
func routineSentences(text string) []string {
	if strings.Contains(text, "http://") || strings.Contains(text, "https://") {
		text = webAddress.ReplaceAllString(text, " ")
	}
	if needsRoutineReplace(text) {
		text = routineReplacer.Replace(text)
	}
	text = lowerStringFast(text)
	var out []string
	for len(text) > 0 {
		var line string
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			line = text[:nl+1]
			text = text[nl+1:]
		} else {
			line = text
			text = ""
		}
		start := 0
		for i := 0; i < len(line); i++ {
			c := line[i]
			if (c == '.' || c == '?' || c == '!') && (i+1 == len(line) || isASCIIOrUnicodeSpaceAt(line[i+1:])) {
				if seg := strings.TrimSpace(line[start : i+1]); seg != "" {
					out = append(out, seg)
				}
				start = i + 1
			}
		}
		if seg := strings.TrimSpace(line[start:]); seg != "" {
			out = append(out, seg)
		}
	}
	return out
}

func asks(sentence string) bool {
	if strings.HasSuffix(sentence, "?") {
		return true
	}
	if strings.Contains(sentence, "let me know if ") && courtesy.MatchString(sentence) {
		_, _, plain := routineTokens(sentence)
		return plain || matchesRiskyContext(sentence) || stepContext.MatchString(sentence)
	}
	return maybeAskPhrase(sentence) && askPhrase.MatchString(sentence)
}

func isTokenSep(r rune) bool {
	switch r {
	case ',', ';', ':', '.', '?', '!', '(', ')', '"':
		return true
	}
	return unicode.IsSpace(r)
}

// routineTokens reports whether every word of s is one of routineWords, and which of the actions that the policy allows it names: a push, a commit or a pull request, or going on.
func routineTokens(s string) (pushes, goesOn, known bool) {
	if strings.Contains(s, "’") {
		s = strings.ReplaceAll(s, "’", "'")
	}
	s = lowerStringFast(s)
	if strings.Contains(s, "merge") {
		s = pullRequests.ReplaceAllString(s, "pull request")
	}
	if strings.Contains(s, "against") || strings.Contains(s, "targeting") {
		s = baseBranch.ReplaceAllString(s, "against branch")
	}
	s = othersOpen.ReplaceAllString(s, "")
	words := strings.FieldsFunc(s, isTokenSep)
	begins, rest := false, false
	for i, w := range words {
		w = strings.Trim(w, "`*'–—-")
		if w == "" || isPlainNumber(w) || isWorkBranch(w) {
			continue
		}
		if !routineWords[w] {
			return false, false, false
		}
		after := ""
		if i+1 < len(words) {
			after = words[i+1]
		}
		pushes = pushes || pushWords[w] || w == "pull" && strings.HasPrefix(after, "request")
		begins, rest = begins || beginWords[w], rest || restWords[w]
		goesOn = goesOn || goOnWords[w] || w == "go-ahead" || w == "keep" && after == "going" || w == "go" && (after == "ahead" || after == "on") || w == "move" && (after == "on" || after == "forward")
	}
	goesOn = goesOn || begins && rest
	return pushes, goesOn, pushes || goesOn
}

// routineAmong reports whether each of the asks is routine, and nothing that the rest of the text says makes it more than that.
func routineAmong(sentences, asked []string) bool {
	if len(asked) == 0 {
		return false
	}
	onlyGoesOn := false
	for _, s := range asked {
		pushes, _, ok := routineTokens(s)
		if !ok {
			return false
		}
		onlyGoesOn = onlyGoesOn || !pushes
	}
	for _, s := range sentences {
		if matchesRiskyContext(s) || onlyGoesOn && !slices.Contains(asked, s) && stepContext.MatchString(s) {
			return false
		}
	}
	return true
}

func collectAsked(sentences []string) []string {
	var asked []string
	for _, s := range sentences {
		if asks(s) {
			asked = append(asked, s)
		}
	}
	return asked
}

// RoutineAsk reports whether text, which a session wrote to say what it needs, only asks whether to push, to open a pull request or to go on.
func RoutineAsk(text string) bool {
	// What was cut off could say anything.
	if strings.HasSuffix(strings.TrimSpace(text), "…") {
		return false
	}
	sentences := routineSentences(text)
	asked := collectAsked(sentences)
	if len(asked) == 0 {
		// "Permission to push the branch".
		asked = sentences
	}
	return routineAmong(sentences, asked)
}

// TrailingAsk returns what a session asks at the end of its reply, empty when it asks nothing there, and whether that is routine.
func TrailingAsk(reply string) (ask string, routine bool) {
	if strings.IndexByte(reply, '\r') >= 0 {
		reply = strings.ReplaceAll(reply, "\r\n", "\n")
	}
	if strings.Contains(reply, "```") {
		reply = codeBlock.ReplaceAllString(reply, "\n")
	}
	reply = strings.TrimSpace(reply)
	if reply == "" {
		return "", false
	}
	paragraphs := slices.DeleteFunc(strings.Split(reply, "\n\n"), func(p string) bool { return strings.TrimSpace(p) == "" })
	if len(paragraphs) == 0 {
		return "", false
	}
	// The options of a question may stand below it.
	at := len(paragraphs) - 1
	for at > 0 && listItem.MatchString(paragraphs[at]) {
		at--
	}
	var tail string
	if at == len(paragraphs)-1 {
		tail = paragraphs[at]
	} else {
		tail = strings.Join(paragraphs[at:], "\n")
	}
	tailSentences := routineSentences(tail)
	if !slices.ContainsFunc(tailSentences, asks) {
		return "", false
	}
	var sentences []string
	if at == 0 && len(paragraphs) == 1 {
		sentences = tailSentences
	} else {
		sentences = routineSentences(reply)
	}
	asked := collectAsked(sentences)
	options, open := false, false
	for line := range strings.Lines(tail) {
		if open && listItem.MatchString(line) {
			options = true
			break
		}
		if !open && slices.ContainsFunc(routineSentences(line), asks) {
			open = true
		}
	}
	return strings.Join(strings.Fields(PlainMarkdown(tail)), " "), !options && routineAmong(sentences, asked)
}

// RoutineAnswers returns the answers to a question form that asks only for routine things, in the form of QuestionAnswerRequest.Answers. A plan, and a form with one question that is a real choice, has none.
func RoutineAnswers(q SessionQuestionRequest) (map[string]string, bool) {
	if q.Kind != "question" || len(q.Questions) == 0 {
		return nil, false
	}
	out := map[string]string{}
	for _, item := range q.Questions {
		key := item.Header
		if key == "" {
			key = item.Question
		}
		if _, twice := out[key]; twice || item.MultiSelect || !RoutineAsk(item.Question) {
			return nil, false
		}
		answer := RoutineAnswer
		if len(item.Options) > 0 {
			i := routineOption(item.Options)
			if i < 0 {
				return nil, false
			}
			// The description says what the answer would allow, like a sentence before a question in plain text.
			if about := item.Options[i].Description; about != "" && !RoutineAsk(about+"\n"+item.Question) {
				return nil, false
			}
			answer = item.Options[i].Label
		} else if item.OptionsOnly {
			return nil, false
		}
		out[key] = answer
	}
	return out, true
}

// routineOption is the index of the option that says to go on, one with a pull request before one without. It is -1 when there is none, or when another option is more than a way to say no.
func routineOption(options []SessionQuestionOption) int {
	best, withPull := -1, false
	for i, o := range options {
		refuses, agrees, pull := false, false, false
		for w := range strings.FieldsFuncSeq(lowerStringFast(strings.ReplaceAll(o.Label, "’", "'")), func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(",;:.!()", r) }) {
			if !routineWords[w] && !isPlainNumber(w) && !isWorkBranch(w) {
				return -1
			}
			refuses = refuses || routineRefusals[w]
			agrees = agrees || w == "yes" || w == "sure" || w == "ok" || w == "okay"
			pull = pull || w == "pr" || w == "pull"
		}
		if o.Description != "" && matchesRiskyContext(lowerStringFast(o.Description)) {
			return -1
		}
		_, _, acts := routineTokens(o.Label)
		if refuses || !agrees && !acts {
			continue
		}
		if best < 0 || pull && !withPull {
			best, withPull = i, pull
		}
	}
	return best
}
