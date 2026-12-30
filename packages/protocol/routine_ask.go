package protocol

import (
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/cloudflare/ahocorasick"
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

	webAddress = regexp.MustCompile(`https?://\S+`)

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

var (
	riskyContextPatterns = []string{
		"api key", "billing", "credential", "cannot be undone", "charg",
		"diverged", "deploy", "destructive", "delete", "drop", "discard",
		"email", "e-mail", "force", "irreversibl", "merge", "overwrite",
		"password", "private key", "prod", "publish", "paid", "purchas",
		"purge", "post", "rewrit", "releas", "remove", "reset",
		"secret", "send", "truncate", "unless you", "wipe",
	}
	riskyContextMaxLen  = maxPatternLen(riskyContextPatterns)
	riskyContextMatcher = sync.OnceValue(func() *ahocorasick.Matcher {
		return ahocorasick.NewStringMatcher(riskyContextPatterns)
	})

	askPhrasePatterns = []string{
		"awaiting your", "confirm whether", "let me know", "need your",
		"please ", "ready for your", "say the word", "tell me",
		"up to you", "waiting for your", "your call",
	}
	askPhraseMaxLen  = maxPatternLen(askPhrasePatterns)
	askPhraseMatcher = sync.OnceValue(func() *ahocorasick.Matcher {
		return ahocorasick.NewStringMatcher(askPhrasePatterns)
	})

	stepContextPatterns = []string{
		"will", "would", "i'll", "i'd", "going to", "plan", "propos",
		"suggest", "recommend", "next", "could", "can", "option", "either",
		"alternativ", "instead", "risk", "delet", "drop", "remov", "wip",
		"overwrit", "reset", "migrat", "merg", "cost", "spend", "buy",
		"budget", "send", "email", "e-mail", "customer", "user", "$",
	}
	stepContextMaxLen  = maxPatternLen(stepContextPatterns)
	stepContextMatcher = sync.OnceValue(func() *ahocorasick.Matcher {
		return ahocorasick.NewStringMatcher(stepContextPatterns)
	})
)

func maybeRiskyContext(s string) bool {
	return ahocorasickContainsString(riskyContextMatcher(), s, riskyContextMaxLen)
}

func matchesRiskyContext(s string) bool {
	return maybeRiskyContext(s) && riskyContext.MatchString(s)
}

func maybeAskPhrase(s string) bool {
	return ahocorasickContainsString(askPhraseMatcher(), s, askPhraseMaxLen)
}

func matchesStepContext(s string) bool {
	return ahocorasickContainsString(stepContextMatcher(), s, stepContextMaxLen) && stepContext.MatchString(s)
}

// appendRoutineSentences splits text into sentences in lower case, a line of its own ending one too, appending to dst.
func appendRoutineSentences(dst []string, text string) []string {
	if strings.Contains(text, "http://") || strings.Contains(text, "https://") {
		text = webAddress.ReplaceAllString(text, " ")
	}
	if needsRoutineReplace(text) {
		text = routineReplacer.Replace(text)
	}
	text = lowerStringFast(text)
	out := dst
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
		return plain || matchesRiskyContext(sentence) || matchesStepContext(sentence)
	}
	return maybeAskPhrase(sentence) && askPhrase.MatchString(sentence)
}

func isASCIITokenSep(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '\v', '\f', ',', ';', ':', '.', '?', '!', '(', ')', '"':
		return true
	}
	return false
}

func appendRoutineWords(dst []string, s string) []string {
	i := 0
	n := len(s)
	for i < n {
		for i < n {
			c := s[i]
			if c < utf8.RuneSelf {
				if !isASCIITokenSep(c) {
					break
				}
				i++
				continue
			}
			r, sz := utf8.DecodeRuneInString(s[i:])
			if !unicode.IsSpace(r) {
				break
			}
			i += sz
		}
		if i >= n {
			break
		}
		start := i
		for i < n {
			c := s[i]
			if c < utf8.RuneSelf {
				if isASCIITokenSep(c) {
					break
				}
				i++
				continue
			}
			r, sz := utf8.DecodeRuneInString(s[i:])
			if unicode.IsSpace(r) {
				break
			}
			i += sz
		}
		dst = append(dst, s[start:i])
	}
	return dst
}

// isListItemLine reports whether s matches `^\s*([-*+•]|\d+[.)]|[a-z][.)])\s+\S`.
func isListItemLine(s string) bool {
	i := 0
	n := len(s)
	for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\f') {
		i++
	}
	if i >= n {
		return false
	}
	c := s[i]
	switch {
	case c == '-' || c == '*' || c == '+':
		i++
	case strings.HasPrefix(s[i:], "•"):
		i += len("•")
	case c >= '0' && c <= '9':
		for i < n && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i >= n || (s[i] != '.' && s[i] != ')') {
			return false
		}
		i++
	case c >= 'a' && c <= 'z':
		i++
		if i >= n || (s[i] != '.' && s[i] != ')') {
			return false
		}
		i++
	default:
		return false
	}
	wsStart := i
	for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\f') {
		i++
	}
	return i > wsStart && i < n
}

// stripCodeBlocks replaces fenced ```...``` (or unclosed ```...) spans with "\n", matching `(?s)```.*?(```|$)`.
func stripCodeBlocks(s string) string {
	idx := strings.Index(s, "```")
	if idx < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	pos := 0
	for idx >= 0 {
		at := pos + idx
		b.WriteString(s[pos:at])
		b.WriteByte('\n')
		afterOpen := at + 3
		closeIdx := strings.Index(s[afterOpen:], "```")
		if closeIdx < 0 {
			return b.String()
		}
		pos = afterOpen + closeIdx + 3
		idx = strings.Index(s[pos:], "```")
	}
	b.WriteString(s[pos:])
	return b.String()
}

// isBaseBranchTarget reports whether w is a recognized base branch name following "against" or "targeting".
func isBaseBranchTarget(w string) bool {
	if rest, ok := strings.CutPrefix(w, "origin/"); ok {
		w = rest
	}
	return w == "main" || w == "master" || w == "develop"
}

// routineTokens reports whether every word of s is one of routineWords, and which of the actions that the policy allows it names: a push, a commit or a pull request, or going on.
func routineTokens(s string) (pushes, goesOn, known bool) {
	if strings.Contains(s, "’") {
		s = strings.ReplaceAll(s, "’", "'")
	}
	s = lowerStringFast(s)
	if strings.Contains(s, " can ") || strings.Contains(s, " leave ") || strings.Contains(s, " hand ") {
		s = othersOpen.ReplaceAllString(s, "")
	}
	var wordBuf [32]string
	words := appendRoutineWords(wordBuf[:0], s)
	begins, rest := false, false
	prevWord := ""
	for i, w := range words {
		w = strings.Trim(w, "`*'–—-")
		if w == "" || isPlainNumber(w) || isWorkBranch(w) {
			prevWord = w
			continue
		}
		after := ""
		if i+1 < len(words) {
			after = words[i+1]
		}
		if (prevWord == "against" || prevWord == "targeting") && isBaseBranchTarget(w) {
			prevWord = "branch"
			continue
		}
		if w == "merge-request" || w == "merge-requests" {
			pushes = true
			prevWord = "request"
			continue
		}
		if w == "merge" && (strings.Trim(after, "`*'–—-") == "request" || strings.Trim(after, "`*'–—-") == "requests") {
			pushes = true
			prevWord = "pull"
			continue
		}
		if !routineWords[w] {
			return false, false, false
		}
		pushes = pushes || pushWords[w] || w == "pull" && strings.HasPrefix(after, "request")
		begins, rest = begins || beginWords[w], rest || restWords[w]
		goesOn = goesOn || goOnWords[w] || w == "go-ahead" || w == "keep" && after == "going" || w == "go" && (after == "ahead" || after == "on") || w == "move" && (after == "on" || after == "forward")
		prevWord = w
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
		if matchesRiskyContext(s) || onlyGoesOn && !slices.Contains(asked, s) && matchesStepContext(s) {
			return false
		}
	}
	return true
}

func appendAsked(dst, sentences []string) []string {
	for _, s := range sentences {
		if asks(s) {
			dst = append(dst, s)
		}
	}
	return dst
}

// RoutineAsk reports whether text, which a session wrote to say what it needs, only asks whether to push, to open a pull request or to go on.
func RoutineAsk(text string) bool {
	// What was cut off could say anything.
	if strings.HasSuffix(strings.TrimSpace(text), "…") {
		return false
	}
	var sentBuf [16]string
	sentences := appendRoutineSentences(sentBuf[:0], text)
	var askedBuf [8]string
	asked := appendAsked(askedBuf[:0], sentences)
	if len(asked) == 0 {
		// "Permission to push the branch".
		asked = sentences
	}
	return routineAmong(sentences, asked)
}

// trailingParagraphs returns the trailing non-empty paragraph (plus any preceding header paragraph if trailing paragraphs are list items)
// without splitting the whole reply when only the tail is needed.
func trailingParagraphs(reply string) (tail string, isWhole bool) {
	// Find trailing non-empty \n\n-separated segments from the end.
	var tailBuf [8]string
	var parts []string
	end := len(reply)
	onlyOne := true
	for end > 0 {
		idx := strings.LastIndex(reply[:end], "\n\n")
		var seg string
		if idx >= 0 {
			seg = reply[idx+2 : end]
			end = idx
		} else {
			seg = reply[:end]
			end = 0
		}
		if strings.TrimSpace(seg) == "" {
			continue
		}
		if len(parts) == 0 {
			parts = append(tailBuf[:0], seg)
		} else {
			parts = append(parts, seg)
		}
		if !isListItemLine(seg) {
			// Check whether there is any earlier non-empty paragraph before end.
			if end > 0 && strings.TrimSpace(reply[:end]) != "" {
				onlyOne = false
			}
			break
		}
	}
	if len(parts) == 0 {
		return "", true
	}
	if len(parts) == 1 {
		return parts[0], onlyOne
	}
	slices.Reverse(parts)
	return strings.Join(parts, "\n"), onlyOne
}

// TrailingAsk returns what a session asks at the end of its reply, empty when it asks nothing there, and whether that is routine.
func TrailingAsk(reply string) (ask string, routine bool) {
	if strings.IndexByte(reply, '\r') >= 0 {
		reply = strings.ReplaceAll(reply, "\r\n", "\n")
	}
	hasFence := strings.Contains(reply, "```")
	trimmed := strings.TrimSpace(reply)
	if trimmed == "" {
		return "", false
	}
	// Fast path: when any fenced code blocks end before the trailing paragraph (even fence count
	// before tail and no fence inside tail), check whether the tail asks anything before copying
	// and stripping the whole reply.
	if hasFence {
		tailCand, _ := trailingParagraphs(trimmed)
		if tailCand != "" && strings.HasSuffix(trimmed, tailCand) && !strings.Contains(tailCand, "```") {
			prefixLen := len(trimmed) - len(tailCand)
			if strings.Count(trimmed[:prefixLen], "```")%2 == 0 {
				var candSentBuf [8]string
				if !slices.ContainsFunc(appendRoutineSentences(candSentBuf[:0], tailCand), asks) {
					return "", false
				}
			}
		}
		reply = strings.TrimSpace(stripCodeBlocks(reply))
	} else {
		reply = trimmed
	}
	if reply == "" {
		return "", false
	}
	tail, isWhole := trailingParagraphs(reply)
	if tail == "" {
		return "", false
	}
	var tailSentBuf [8]string
	tailSentences := appendRoutineSentences(tailSentBuf[:0], tail)
	if !slices.ContainsFunc(tailSentences, asks) {
		return "", false
	}
	var sentBuf [32]string
	var sentences []string
	if isWhole {
		sentences = tailSentences
	} else {
		sentences = appendRoutineSentences(sentBuf[:0], reply)
	}
	var askedBuf [8]string
	asked := appendAsked(askedBuf[:0], sentences)
	options := false
	if strings.IndexByte(tail, '\n') >= 0 {
		open := false
		var lineSentBuf [8]string
		for line := range strings.Lines(tail) {
			if open && isListItemLine(line) {
				options = true
				break
			}
			if !open && slices.ContainsFunc(appendRoutineSentences(lineSentBuf[:0], line), asks) {
				open = true
			}
		}
	}
	return PlainMarkdown(tail), !options && routineAmong(sentences, asked)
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
