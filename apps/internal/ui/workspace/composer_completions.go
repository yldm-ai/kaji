package workspace

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// How many rows of each kind a composer list offers, each kind up to its own cap so that no kind crowds out another; sessions follow sessionRefSuggestions.
const (
	completionFiles = 12
	// completionCommands leaves room after the daemon's ten built-in commands for the provider's and plugins' own on a bare "/".
	completionCommands = 14
	completionPrompts  = 8
	completionSkills   = 12
	completionForge    = 12
	completionAgents   = 8
	completionProjects = 5
	// completionSlashKaji caps each of the forge items and board cards "/" lists after the commands; "#" lists all the forge's items.
	completionSlashKaji = 5
)

// completionKind is what a composer completion row stands for, in the order a list shows them.
type completionKind uint8

const (
	completionFile completionKind = iota
	completionSubagent
	completionSession
	completionProject
	completionMessage
	completionCommand
	completionPrompt
	completionSkill
	completionForgeItem
	completionBoardCard
)

// completion is one composer completion row; the field of its Kind holds it.
type completion struct {
	Kind     completionKind
	File     protocol.FileEntry
	Subagent protocol.SubagentDefinition
	Session  state.SessionRefCandidate
	Project  protocol.Project
	Message  state.MessageMention
	Command  protocol.SlashCommand
	Prompt   protocol.SavedPrompt
	Skill    protocol.AgentSkill
	Forge    protocol.ForgeItem
	Card     protocol.BoardCard
}

// completionSources is what the composer completes from. Prompts, Sessions and Messages match the query themselves, as the state does for its other pickers.
type completionSources struct {
	Files     []protocol.FileEntry
	Subagents []protocol.SubagentDefinition
	Sessions  func(query string) []state.SessionRefCandidate
	Projects  []protocol.Project
	Messages  func(query string) []state.MessageMention
	Commands  []protocol.SlashCommand
	Prompts   func(query string) []protocol.SavedPrompt
	Skills    []protocol.AgentSkill
	Forge     []protocol.ForgeItem
	Cards     []protocol.BoardCard
}

// Each trigger lists one family of rows: "@" files, the provider's subagents, sessions, projects and messages of the conversation, "/" slash commands and saved prompts, then the forge's items to attach and the board cards to run, "$" skills, "#" the forge's issues and change requests.
const (
	triggerMention = "@"
	triggerSlash   = "/"
	triggerSkill   = "$"
	triggerForge   = "#"
)

// completionByteFreqRank ranks ASCII bytes by typical frequency in workspace paths and prose (lower = rarer = better IndexByte anchor).
var completionByteFreqRank = [128]uint8{
	' ': 28, '\t': 27, '\n': 27, '/': 27,
	'e': 26, 't': 25, 'a': 24, 'o': 23, 'i': 22, 'n': 21, 's': 20, 'r': 19,
	'l': 18, 'd': 17, 'c': 16, 'u': 15, 'm': 14, 'p': 13, 'h': 12, 'g': 11,
	'b': 10, 'f': 9, 'y': 8, 'w': 7, 'k': 6, 'v': 5, 'x': 4, 'z': 3, 'j': 2, 'q': 1,
	'-': 18, '_': 18, '.': 15,
	'0': 14, '1': 13, '2': 12, '3': 11, '4': 10, '5': 9, '6': 8, '7': 7, '8': 6, '9': 5,
}

// foldQuery precomputes ASCII case-insensitive search metadata for an already-lowercased query so matching across thousands of workspace files avoids repeating per-query work.
type foldQuery struct {
	q                  string
	ascii              bool
	unicodeFold        bool // the query has an i or a k, the only ASCII letters that strings.ToLower makes of others: U+0130 and U+212A
	anchorOff          int
	anchorLo, anchorHi byte
}

func NewFoldQuery(lowerQuery string) foldQuery {
	fq := foldQuery{q: lowerQuery}
	if lowerQuery == "" {
		fq.ascii = true
		return fq
	}
	if !IsASCIIString(lowerQuery) {
		return fq
	}
	fq.ascii = true
	fq.unicodeFold = strings.ContainsAny(lowerQuery, "ik")
	bestOff := 0
	bestRank := uint8(255)
	for i := 0; i < len(lowerQuery); i++ {
		r := completionByteFreqRank[lowerQuery[i]]
		if r < bestRank {
			bestRank = r
			bestOff = i
			if r == 0 {
				break
			}
		}
	}
	lo := lowerQuery[bestOff]
	hi := lo
	if lo >= 'a' && lo <= 'z' {
		hi = lo - ('a' - 'A')
	}
	fq.anchorOff = bestOff
	fq.anchorLo = lo
	fq.anchorHi = hi
	return fq
}

func (fq foldQuery) Matches(s string) bool {
	n := len(fq.q)
	if n == 0 {
		return true
	}
	if !fq.ascii || fq.unicodeFold && !IsASCIIString(s) {
		return strings.Contains(strings.ToLower(s), fq.q)
	}
	if len(s) < n {
		return false
	}
	off := fq.anchorOff
	aLo, aHi := fq.anchorLo, fq.anchorHi
	q := fq.q
	limit := len(s) - n
	for i := 0; i <= limit; {
		rem := s[i+off : limit+off+1]
		var idx int
		if aLo == aHi {
			idx = strings.IndexByte(rem, aLo)
		} else {
			iLo := strings.IndexByte(rem, aLo)
			switch {
			case iLo == 0:
				idx = 0
			case iLo > 0:
				if iHi := strings.IndexByte(rem[:iLo], aHi); iHi >= 0 {
					idx = iHi
				} else {
					idx = iLo
				}
			default:
				idx = strings.IndexByte(rem, aHi)
			}
		}
		if idx < 0 {
			return false
		}
		i += idx
		if n == 1 {
			return true
		}
		matched := true
		for j := 0; j < n; j++ {
			if j == off {
				continue
			}
			if AsciiLowerByte(s[i+j]) != q[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
		i++
	}
	return false
}

// containsFold reports whether s contains lowerQuery (already lowercased) case-insensitively without allocating for ASCII queries.
func containsFold(s, lowerQuery string) bool {
	return NewFoldQuery(lowerQuery).Matches(s)
}

// match is how well a name answers a query, from not at all to being the same.
type match uint8

const (
	matchNone match = iota
	// matchElsewhere is a match beside the name, as in a file's folders.
	matchElsewhere
	matchInside
	matchWord
	matchPrefix
	matchExact
)

// match grades name for the query. An empty query finds every name alike.
func (fq foldQuery) match(name string) match {
	n := len(fq.q)
	switch {
	case n == 0:
		return matchElsewhere
	case !fq.Matches(name):
		return matchNone
	case !fq.startsAt(name, 0):
		if fq.startsWord(name) {
			return matchWord
		}
		return matchInside
	case len(name) == n:
		return matchExact
	}
	return matchPrefix
}

func (fq foldQuery) startsAt(s string, i int) bool {
	n := len(fq.q)
	if len(s)-i < n {
		return false
	}
	sub := s[i : i+n]
	if fq.ascii {
		for j := 0; j < n; j++ {
			b := sub[j]
			if b >= 0x80 {
				return strings.EqualFold(sub, fq.q)
			}
			if AsciiLowerByte(b) != fq.q[j] {
				return false
			}
		}
		return true
	}
	return strings.EqualFold(sub, fq.q)
}

// startsWord reports whether a word inside s starts with the query: after a sign or a space, or at the capital letter of a camelCase name.
func (fq foldQuery) startsWord(s string) bool {
	var before rune
	for i, r := range s {
		inWord := unicode.IsLetter(before) || unicode.IsDigit(before)
		if i > 0 && (!inWord || unicode.IsUpper(r) && !unicode.IsUpper(before)) && fq.startsAt(s, i) {
			return true
		}
		before = r
	}
	return false
}

// matchFile grades a file by its name, with or without its extension, and then by its folders.
func (fq foldQuery) matchFile(f *protocol.FileEntry) match {
	if !fq.Matches(f.Path) {
		return matchNone
	}
	m := fq.match(f.Name)
	if m == matchPrefix && f.Name[len(fq.q)] == '.' {
		return matchExact
	}
	return max(m, matchElsewhere)
}

// appendBest appends up to limit wrapped items from list, best matches first and otherwise in list order, using stack-allocated buckets for typical composer limits.
func appendBest[T, U any](out []U, list []T, limit int, grade func(*T) match, wrap func(T) U) []U {
	if limit <= 0 || len(list) == 0 {
		return out
	}
	const stackLimit = 16
	if limit <= stackLimit {
		var found [matchExact + 1][stackLimit]int
		var counts [matchExact + 1]int
		for i := range list {
			m := grade(&list[i])
			if m == matchNone || counts[m] == limit {
				continue
			}
			found[m][counts[m]] = i
			counts[m]++
			if m == matchExact && counts[m] == limit {
				break
			}
		}
		takeTotal := 0
		for m := matchExact; m > matchNone; m-- {
			takeTotal += min(counts[m], limit-takeTotal)
			if takeTotal == limit {
				break
			}
		}
		if takeTotal == 0 {
			return out
		}
		if cap(out)-len(out) < takeTotal {
			grown := make([]U, len(out), len(out)+takeTotal)
			copy(grown, out)
			out = grown
		}
		added := 0
		for m := matchExact; m > matchNone && added < takeTotal; m-- {
			n := min(counts[m], takeTotal-added)
			for _, idx := range found[m][:n] {
				out = append(out, wrap(list[idx]))
			}
			added += n
		}
		return out
	}
	var found [matchExact + 1][]int
	for i := range list {
		m := grade(&list[i])
		if m == matchNone || len(found[m]) == limit {
			continue
		}
		found[m] = append(found[m], i)
		if m == matchExact && len(found[m]) == limit {
			break
		}
	}
	added := 0
	for m := matchExact; m > matchNone && added < limit; m-- {
		for _, idx := range found[m][:min(len(found[m]), limit-added)] {
			out = append(out, wrap(list[idx]))
			added++
		}
	}
	return out
}

// best is up to limit of list, those that grade finds the best first and otherwise in the order of list.
func best[T any](list []T, limit int, grade func(*T) match) []T {
	return appendBest(nil, list, limit, grade, func(v T) T { return v })
}

// completions lists the rows the trigger offers for the query typed after it, of each kind the best matches first.
func completions(trigger, query string, src completionSources) []completion {
	q := strings.ToLower(query)
	fq := NewFoldQuery(q)
	var out []completion
	switch trigger {
	case triggerMention:
		out = appendBest(out, src.Files, completionFiles, fq.matchFile, func(f protocol.FileEntry) completion {
			return completion{Kind: completionFile, File: f}
		})
		out = appendBest(out, src.Subagents, completionAgents, func(a *protocol.SubagentDefinition) match { return fq.match(a.Name) }, func(a protocol.SubagentDefinition) completion {
			return completion{Kind: completionSubagent, Subagent: a}
		})
		if src.Sessions != nil {
			for i, a := range src.Sessions(query) {
				if i == sessionRefSuggestions {
					break
				}
				out = append(out, completion{Kind: completionSession, Session: a})
			}
		}
		for _, p := range best(src.Projects, completionProjects, func(p *protocol.Project) match { return fq.match(p.Name) }) {
			out = append(out, completion{Kind: completionProject, Project: p})
		}
		if src.Messages != nil {
			for _, m := range src.Messages(query) {
				out = append(out, completion{Kind: completionMessage, Message: m})
			}
		}
	case triggerSlash:
		// A provider can list a command the daemon lists too; the first one stands.
		var seen, listed map[string]bool
		if len(src.Commands) > 0 {
			seen = make(map[string]bool, len(src.Commands))
			listed = make(map[string]bool, min(len(src.Commands), completionCommands))
		}
		out = appendBest(out, src.Commands, completionCommands, func(cmd *protocol.SlashCommand) match {
			name := strings.TrimPrefix(cmd.Name, "/")
			if seen[name] {
				return matchNone
			}
			seen[name] = true
			return fq.match(name)
		}, func(cmd protocol.SlashCommand) completion {
			listed[strings.TrimPrefix(cmd.Name, "/")] = true
			return completion{Kind: completionCommand, Command: cmd}
		})
		// A built-in saved prompt named like a listed command (the review prompt behind /review) would show a second row of the same name, so the command stands for it; the user's own prompts stay listed, as their row inserts the prompt where the command would run instead.
		if src.Prompts != nil {
			out = appendBest(out, src.Prompts(query), completionPrompts, func(sp *protocol.SavedPrompt) match {
				if listed[sp.Name] && (sp.Scope == protocol.PromptScopeBuiltin || sp.ShadowsBuiltin()) {
					return matchNone
				}
				return max(fq.match(sp.Name), matchElsewhere)
			}, func(sp protocol.SavedPrompt) completion {
				return completion{Kind: completionPrompt, Prompt: sp}
			})
		}
		// "/issue" and "/board" lead to the forge's items and the board cards, as words find their titles.
		out = appendBest(out, src.Forge, completionSlashKaji, func(it *protocol.ForgeItem) match {
			m := fq.matchForgeItem(it)
			if strings.HasPrefix("issue", q) {
				m = max(m, matchElsewhere)
			}
			return m
		}, func(it protocol.ForgeItem) completion {
			return completion{Kind: completionForgeItem, Forge: it}
		})
		out = appendBest(out, src.Cards, completionSlashKaji, func(c *protocol.BoardCard) match {
			m := fq.match(c.Title)
			if strings.HasPrefix("board", q) {
				m = max(m, matchElsewhere)
			}
			return m
		}, func(c protocol.BoardCard) completion {
			return completion{Kind: completionBoardCard, Card: c}
		})
	case triggerSkill:
		out = appendBest(out, src.Skills, completionSkills, func(sk *protocol.AgentSkill) match { return fq.match(sk.Name) }, func(sk protocol.AgentSkill) completion {
			return completion{Kind: completionSkill, Skill: sk}
		})
	case triggerForge:
		out = appendBest(out, src.Forge, completionForge, fq.matchForgeItem, func(it protocol.ForgeItem) completion {
			return completion{Kind: completionForgeItem, Forge: it}
		})
	}
	return out
}

// matchForgeItem grades an issue or change request by its number, where the query is one, and by the words of its title.
func (fq foldQuery) matchForgeItem(it *protocol.ForgeItem) match {
	m := fq.match(it.Title)
	if fq.q == "" || fq.q[0] < '0' || fq.q[0] > '9' {
		return m
	}
	var buf [20]byte
	num := strconv.AppendInt(buf[:0], int64(it.Number), 10)
	if len(num) == len(fq.q) && string(num) == fq.q {
		return matchExact
	}
	if len(num) >= len(fq.q) && string(num[:len(fq.q)]) == fq.q {
		return max(m, matchPrefix)
	}
	return m
}

// forgeItemMatches reports whether a forge item answers lowercase query q: "12" finds issue or change request 12 and the items whose number starts with it, words find titles.
func forgeItemMatches(it protocol.ForgeItem, q string) bool {
	return q == "" || strings.HasPrefix(strconv.Itoa(it.Number), q) || containsFold(it.Title, q)
}

// slashCommandText is a command as the composer sends it: the daemon lists its own commands without the slash, providers with it.
func slashCommandText(name string) string { return "/" + strings.TrimPrefix(name, "/") }

// suggestion is the row a completion shows, and the text that replaces the trigger and the query when it is chosen; a forge, project or message row inserts nothing, as choosing it attaches the item, nor does a board card's, which puts the card's prompt in the draft (see ComposerTriggers).
func (c completion) suggestion(cx *core.Scope) chat.Suggestion {
	switch c.Kind {
	case completionFile:
		icon := lucide.FileText
		if c.File.IsDir {
			icon = lucide.Folder
		}
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: c.File.Path, Label: c.File.Name, Detail: c.File.Path, Insert: "@" + c.File.Path + " "}, Icon: icon}
	case completionSubagent:
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "subagent:" + c.Subagent.Name, Label: "@" + c.Subagent.Name, Detail: c.Subagent.Description, Insert: c.Subagent.Mention + " "}, Icon: lucide.Bot}
	case completionSession:
		return sessionRefSuggestion(cx, c.Session)
	case completionProject:
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "project:" + c.Project.ID, Label: "@" + c.Project.Name, Detail: c.Project.Path}, Icon: lucide.FolderGit2}
	case completionMessage:
		detail := locales.ComposerMentionAnswer(cx)
		if c.Message.Own {
			detail = locales.ComposerMentionOwn(cx)
		}
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "message:" + c.Message.ItemID, Label: c.Message.Excerpt, Detail: detail}, Icon: lucide.MessageSquareQuote}
	case completionCommand:
		name := slashCommandText(c.Command.Name)
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "cmd:" + name, Label: name, Detail: c.Command.Description, Insert: name + " "}, Icon: lucide.Terminal}
	case completionPrompt:
		// Saved prompts, picked by a token that marks where the prompt goes while the daemon renders it, or while its field form is open (see state.PromptsState).
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "prompt:" + c.Prompt.Name, Label: "/" + c.Prompt.Name, Detail: savedPromptDetail(cx, c.Prompt), Insert: state.PromptMention(c.Prompt.Name) + " "}, Icon: lucide.ScrollText}
	case completionSkill:
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "skill:" + c.Skill.Name, Label: "$" + c.Skill.Name, Detail: c.Skill.Description, Insert: "Use skill `" + c.Skill.Name + "`: "}, Icon: lucide.Sparkles}
	case completionForgeItem:
		icon := lucide.CircleDot
		if c.Forge.Kind == protocol.ForgeItemChangeRequest {
			icon = lucide.GitPullRequest
		}
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "forge:" + c.Forge.Kind + ":" + strconv.Itoa(c.Forge.Number), Label: state.ForgeItemLabel(c.Forge), Detail: c.Forge.State}, Icon: icon}
	case completionBoardCard:
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "board:" + c.Card.ID, Label: c.Card.Title, Detail: locales.ComposerBoards(cx)}, Icon: lucide.SquareKanban}
	}
	return chat.Suggestion{}
}

// ComposerTriggers are the composer's lists after "@", "/", "$" and "#". Choosing a project or a message after "@" attaches it. "#" lists nothing without a forge for the workspace's checkout, and choosing one of its rows attaches the item to the prompt instead of inserting text; "/" lists those items too, and the To do cards of the workspace's project boards while a session is on screen, one of which runs in its chat.
func ComposerTriggers(cx *core.Scope, app *state.AppState) []chat.Trigger {
	// shown is what each trigger last listed, so that an accepted row's index finds its item.
	shown := map[string][]completion{}
	files := newFileMentions(app)
	rows := func(trigger string) func(query string) []chat.Suggestion {
		return func(query string) []chat.Suggestion {
			src := completionSources{
				Subagents: app.Subagents.GetUntracked(),
				Sessions:  app.SessionRefCandidates,
				Commands:  app.Commands.GetUntracked(),
				Prompts:   app.Prompts.Candidates,
				Skills:    app.SkillsInUse(),
			}
			if trigger == triggerMention {
				cwd := ""
				if ws := app.SelectedWorkspace(); ws != nil {
					cwd = ws.Cwd
				}
				src.Files = files.list(cwd, query, app.WorkspaceFiles.GetUntracked())
				src.Projects, src.Messages = app.ProjectMentions(), app.MessageMentions
			}
			if (trigger == triggerForge || trigger == triggerSlash) && app.CurrentForge() != nil {
				src.Forge = app.ForgeComposer.Items.Get()
			}
			if trigger == triggerSlash && app.SelectedSessionID.Get() != "" {
				src.Cards = app.Boards.TodoCardsForComposer()
			}
			list := completions(trigger, query, src)
			shown[trigger] = list
			out := make([]chat.Suggestion, 0, len(list))
			for _, c := range list {
				out = append(out, c.suggestion(cx))
			}
			return out
		}
	}
	// accept attaches a forge item, a project or a message, or runs a board card once the composer has taken its query out of the draft that the card's prompt joins, and inserts any other row.
	accept := func(trigger string) func(row chat.Suggestion, i int) string {
		return func(row chat.Suggestion, i int) string {
			list := shown[trigger]
			if i >= len(list) {
				return row.Text()
			}
			switch c := list[i]; c.Kind {
			case completionForgeItem:
				app.AttachForgeItem(c.Forge)
				return ""
			case completionProject:
				app.MentionProject(c.Project)
				return ""
			case completionMessage:
				app.MentionMessage(c.Message)
				return ""
			case completionBoardCard:
				app.Scope.Post(func() { app.Boards.RunInChat(c.Card) })
				return ""
			}
			return row.Text()
		}
	}
	return []chat.Trigger{
		{Text: triggerMention, Label: locales.ComposerSuggestMentions(cx), Suggest: rows(triggerMention), OnAccept: accept(triggerMention)},
		{Text: triggerSlash, Label: locales.ComposerSuggestCommands(cx), Suggest: rows(triggerSlash), OnAccept: accept(triggerSlash)},
		{Text: triggerSkill, Label: locales.ComposerSuggestSkills(cx), Suggest: rows(triggerSkill)},
		{Text: triggerForge, Label: locales.ComposerSuggestForge(cx), Suggest: rows(triggerForge), OnAccept: accept(triggerForge)},
	}
}
