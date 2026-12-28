package client

import (
	"reflect"
	"strconv"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var (
	checkoutStatusFastDecode = reflect.TypeOf(protocol.CheckoutStatus{}).NumField() == 24 &&
		reflect.TypeOf(protocol.PullRequestInfo{}).NumField() == 22 &&
		reflect.TypeOf(protocol.CICheck{}).NumField() == 5 &&
		reflect.TypeOf(protocol.ForgeInfo{}).NumField() == 6
	checkoutStatusEventFastDecode = reflect.TypeOf(protocol.CheckoutStatusEvent{}).NumField() == 2 && checkoutStatusFastDecode
	workspaceFastDecode           = reflect.TypeOf(protocol.Workspace{}).NumField() == 45 && checkoutStatusFastDecode
	sessionSnapshotFastDecode     = reflect.TypeOf(protocol.SessionSnapshot{}).NumField() == 61 &&
		reflect.TypeOf(protocol.SessionUsage{}).NumField() == 7 &&
		reflect.TypeOf(protocol.SessionPersistenceHandle{}).NumField() == 4 &&
		reflect.TypeOf(protocol.SessionWaitingOn{}).NumField() == 3 &&
		reflect.TypeOf(protocol.SessionProgress{}).NumField() == 10 &&
		reflect.TypeOf(protocol.SessionNeed{}).NumField() == 4 &&
		reflect.TypeOf(protocol.SessionTestResults{}).NumField() == 5 &&
		reflect.TypeOf(protocol.SessionTodoProgress{}).NumField() == 4 &&
		reflect.TypeOf(protocol.SessionLimits{}).NumField() == 7 &&
		reflect.TypeOf(protocol.ChildBudget{}).NumField() == 6 &&
		reflect.TypeOf(protocol.TurnLimit{}).NumField() == 7 &&
		reflect.TypeOf(protocol.SessionRecap{}).NumField() == 5 &&
		reflect.TypeOf(protocol.AutoCompactSetting{}).NumField() == 2 &&
		reflect.TypeOf(protocol.SessionFinish{}).NumField() == 3 &&
		reflect.TypeOf(protocol.SessionKept{}).NumField() == 4
)

func isJSONNull(b []byte, i int) bool {
	return i+4 <= len(b) && b[i] == 'n' && b[i+1] == 'u' && b[i+2] == 'l' && b[i+3] == 'l'
}

func parseFastInt(b []byte, i int) (int, int, bool) {
	v, next, ok := parseFastInt64(b, i)
	if !ok || int64(int(v)) != v {
		return 0, i, false
	}
	return int(v), next, true
}

// parseFastFloat64 parses a strict JSON number into float64 without allocating.
func parseFastFloat64(b []byte, i int) (float64, int, bool) {
	n := len(b)
	if i >= n {
		return 0, i, false
	}
	start := i
	if b[i] == '-' {
		i++
		if i >= n {
			return 0, start, false
		}
	}
	if b[i] == '0' {
		i++
		if i < n && b[i] >= '0' && b[i] <= '9' {
			return 0, start, false
		}
	} else if b[i] >= '1' && b[i] <= '9' {
		i++
		for i < n && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	} else {
		return 0, start, false
	}
	if i < n && b[i] == '.' {
		i++
		if i >= n || b[i] < '0' || b[i] > '9' {
			return 0, start, false
		}
		for i < n && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	}
	if i < n && (b[i] == 'e' || b[i] == 'E') {
		i++
		if i < n && (b[i] == '+' || b[i] == '-') {
			i++
		}
		if i >= n || b[i] < '0' || b[i] > '9' {
			return 0, start, false
		}
		for i < n && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	}
	v, err := strconv.ParseFloat(unsafe.String(&b[start], i-start), 64)
	if err != nil {
		return 0, start, false
	}
	return v, i, true
}

func scanFastTime(b []byte, i int) (time.Time, int, bool) {
	raw, next, ok := scanPlainJSONString(b, i)
	if !ok {
		return time.Time{}, i, false
	}
	t, ok := parseFastRFC3339UTC(raw)
	if !ok {
		return time.Time{}, i, false
	}
	return t, next, true
}

func scanFastTimePtr(b []byte, i int) (*time.Time, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	t, next, ok := scanFastTime(b, i)
	if !ok {
		return nil, i, false
	}
	return &t, next, true
}

func scanFastBoolPtr(b []byte, i int) (*bool, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	v, next, ok := scanFastBool(b, i)
	if !ok {
		return nil, i, false
	}
	return &v, next, true
}

func scanFastIntPtr(b []byte, i int) (*int, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	v, next, ok := parseFastInt(b, i)
	if !ok {
		return nil, i, false
	}
	return &v, next, true
}

func scanFastFloat64Ptr(b []byte, i int) (*float64, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	v, next, ok := parseFastFloat64(b, i)
	if !ok {
		return nil, i, false
	}
	return &v, next, true
}

func scanFastStringSlice(b []byte, i int, arena *strArena) ([]string, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '[' {
		return nil, i, false
	}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == ']' {
		return []string{}, i + 1, true
	}
	out := make([]string, 0, 4)
	for {
		val, next, ok := scanFastJSONString(b, i)
		if !ok {
			return nil, i, false
		}
		out = append(out, arena.copyJSON(val))
		i = skipJSONSpaces(b, next)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == ']' {
			return out, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastStringMap(b []byte, i int, arena *strArena) (map[string]string, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return map[string]string{}, i + 1, true
	}
	out := make(map[string]string, 4)
	for {
		k, knext, kok := scanFastJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		v, vnext, vok := scanFastJSONString(b, i)
		if !vok {
			return nil, i, false
		}
		out[arena.copyJSON(k)] = arena.copyJSON(v)
		i = skipJSONSpaces(b, vnext)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return out, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastForgeInfo(b []byte, i int, arena *strArena) (*protocol.ForgeInfo, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	f := &protocol.ForgeInfo{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return f, i + 1, true
	}
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "id":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			f.ID, i = arena.copyJSON(val), n
		case "host":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			f.Host, i = arena.copyJSON(val), n
		case "repoPath":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			f.RepoPath, i = arena.copyJSON(val), n
		case "webUrl":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			f.WebURL, i = arena.copyJSON(val), n
		case "cliInstalled":
			v, n, ok := scanFastBool(b, i)
			if !ok {
				return nil, i, false
			}
			f.CLIInstalled, i = v, n
		case "signedIn":
			v, n, ok := scanFastBoolPtr(b, i)
			if !ok {
				return nil, i, false
			}
			f.SignedIn, i = v, n
		default:
			return nil, i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return f, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastCIChecks(b []byte, i int, arena *strArena) ([]protocol.CICheck, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '[' {
		return nil, i, false
	}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == ']' {
		return []protocol.CICheck{}, i + 1, true
	}
	out := make([]protocol.CICheck, 0, 4)
	for {
		if i >= len(b) || b[i] != '{' {
			return nil, i, false
		}
		var c protocol.CICheck
		i = skipJSONSpaces(b, i+1)
		if i < len(b) && b[i] == '}' {
			i++
		} else {
			for {
				key, knext, kok := scanPlainJSONString(b, i)
				if !kok {
					return nil, i, false
				}
				i = skipJSONSpaces(b, knext)
				if i >= len(b) || b[i] != ':' {
					return nil, i, false
				}
				i = skipJSONSpaces(b, i+1)
				switch string(key) {
				case "name":
					val, n, ok := scanFastJSONString(b, i)
					if !ok {
						return nil, i, false
					}
					c.Name, i = arena.copyJSON(val), n
				case "status":
					val, n, ok := scanFastJSONString(b, i)
					if !ok {
						return nil, i, false
					}
					c.Status, i = arena.copyJSON(val), n
				case "conclusion":
					val, n, ok := scanFastJSONString(b, i)
					if !ok {
						return nil, i, false
					}
					c.Conclusion, i = arena.copyJSON(val), n
				case "url":
					val, n, ok := scanFastJSONString(b, i)
					if !ok {
						return nil, i, false
					}
					c.URL, i = arena.copyJSON(val), n
				case "traits":
					ss, n, ok := scanFastStringSlice(b, i, arena)
					if !ok {
						return nil, i, false
					}
					c.Traits, i = ss, n
				default:
					return nil, i, false
				}
				i = skipJSONSpaces(b, i)
				if i >= len(b) {
					return nil, i, false
				}
				if b[i] == ',' {
					i = skipJSONSpaces(b, i+1)
					continue
				}
				if b[i] == '}' {
					i++
					break
				}
				return nil, i, false
			}
		}
		out = append(out, c)
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == ']' {
			return out, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastPullRequestInfo(b []byte, i int, arena *strArena) (*protocol.PullRequestInfo, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	pr := &protocol.PullRequestInfo{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return pr, i + 1, true
	}
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "number":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			pr.Number, i = v, n
		case "title":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			pr.Title, i = arena.copyJSON(val), n
		case "body":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			pr.Body, i = arena.copyJSON(val), n
		case "state":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			pr.State, i = arena.copyJSON(val), n
		case "url":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			pr.URL, i = arena.copyJSON(val), n
		case "author":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			pr.Author, i = arena.copyJSON(val), n
		case "headBranch":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			pr.HeadBranch, i = arena.copyJSON(val), n
		case "baseBranch":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			pr.BaseBranch, i = arena.copyJSON(val), n
		case "draft":
			v, n, ok := scanFastBool(b, i)
			if !ok {
				return nil, i, false
			}
			pr.Draft, i = v, n
		case "mergeable":
			v, n, ok := scanFastBoolPtr(b, i)
			if !ok {
				return nil, i, false
			}
			pr.Mergeable, i = v, n
		case "mergeStateStatus":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			pr.MergeStateStatus, i = arena.copyJSON(val), n
		case "autoMerge":
			v, n, ok := scanFastBool(b, i)
			if !ok {
				return nil, i, false
			}
			pr.AutoMerge, i = v, n
		case "checks":
			cs, n, ok := scanFastCIChecks(b, i, arena)
			if !ok {
				return nil, i, false
			}
			pr.Checks, i = cs, n
		case "updatedAt":
			t, n, ok := scanFastTime(b, i)
			if !ok {
				return nil, i, false
			}
			pr.UpdatedAt, i = t, n
		case "mergedAt":
			t, n, ok := scanFastTimePtr(b, i)
			if !ok {
				return nil, i, false
			}
			pr.MergedAt, i = t, n
		case "headSha":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			pr.HeadSHA, i = arena.copyJSON(val), n
		case "forge":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			pr.Forge, i = arena.copyJSON(val), n
		case "projectPath":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			pr.ProjectPath, i = arena.copyJSON(val), n
		case "reviewDecision":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			pr.ReviewDecision, i = arena.copyJSON(val), n
		case "additions":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			pr.Additions, i = v, n
		case "deletions":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			pr.Deletions, i = v, n
		case "changedFiles":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			pr.ChangedFiles, i = v, n
		default:
			return nil, i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return pr, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastCheckoutStatus(b []byte, i int, out *protocol.CheckoutStatus, arena *strArena) (int, bool) {
	if i >= len(b) || b[i] != '{' {
		return i, false
	}
	*out = protocol.CheckoutStatus{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return i + 1, true
	}
	var seenPR, seenForge bool
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "cwd":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return i, false
			}
			out.Cwd, i = arena.copyJSON(val), n
		case "isGitRepo":
			v, n, ok := scanFastBool(b, i)
			if !ok {
				return i, false
			}
			out.IsGitRepo, i = v, n
		case "gitMissing":
			v, n, ok := scanFastBool(b, i)
			if !ok {
				return i, false
			}
			out.GitMissing, i = v, n
		case "dir":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return i, false
			}
			out.Dir, i = arena.copyJSON(val), n
		case "branch":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return i, false
			}
			out.Branch, i = arena.copyJSON(val), n
		case "baseBranch":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return i, false
			}
			out.BaseBranch, i = arena.copyJSON(val), n
		case "upstream":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return i, false
			}
			out.Upstream, i = arena.copyJSON(val), n
		case "ahead":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return i, false
			}
			out.Ahead, i = v, n
		case "behind":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return i, false
			}
			out.Behind, i = v, n
		case "dirty":
			v, n, ok := scanFastBool(b, i)
			if !ok {
				return i, false
			}
			out.Dirty, i = v, n
		case "stagedCount":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return i, false
			}
			out.StagedCount, i = v, n
		case "modifiedCount":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return i, false
			}
			out.ModifiedCount, i = v, n
		case "untrackedCount":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return i, false
			}
			out.Untracked, i = v, n
		case "changedFiles":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return i, false
			}
			out.ChangedFiles, i = v, n
		case "additions":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return i, false
			}
			out.Additions, i = v, n
		case "deletions":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return i, false
			}
			out.Deletions, i = v, n
		case "pullRequest":
			if seenPR {
				return i, false
			}
			seenPR = true
			pr, n, ok := scanFastPullRequestInfo(b, i, arena)
			if !ok {
				return i, false
			}
			out.PullRequest, i = pr, n
		case "updatedAt":
			t, n, ok := scanFastTime(b, i)
			if !ok {
				return i, false
			}
			out.UpdatedAt, i = t, n
		case "headSha":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return i, false
			}
			out.HeadSHA, i = arena.copyJSON(val), n
		case "hasOrigin":
			v, n, ok := scanFastBool(b, i)
			if !ok {
				return i, false
			}
			out.HasOrigin, i = v, n
		case "unmerged":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return i, false
			}
			out.Unmerged, i = v, n
		case "forge":
			if seenForge {
				return i, false
			}
			seenForge = true
			f, n, ok := scanFastForgeInfo(b, i, arena)
			if !ok {
				return i, false
			}
			out.Forge, i = f, n
		case "conflictFiles":
			ss, n, ok := scanFastStringSlice(b, i, arena)
			if !ok {
				return i, false
			}
			out.ConflictFiles, i = ss, n
		case "operation":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return i, false
			}
			out.Operation, i = protocol.GitOperation(arena.copyJSON(val)), n
		default:
			return i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return i + 1, true
		}
		return i, false
	}
}

// parseFastCheckoutStatusEvent decodes MsgCheckoutStatusEvent payloads without reflection into a single string arena.
func parseFastCheckoutStatusEvent(data []byte, out *protocol.CheckoutStatusEvent) bool {
	if !checkoutStatusEventFastDecode {
		return false
	}
	*out = protocol.CheckoutStatusEvent{}
	if !utf8.Valid(data) {
		return false
	}
	i := skipJSONSpaces(data, 0)
	if i >= len(data) || data[i] != '{' {
		return false
	}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return skipJSONSpaces(data, i+1) == len(data)
	}
	arena := strArena{buf: make([]byte, len(data))}
	var ev protocol.CheckoutStatusEvent
	var seenStatus bool
	for {
		key, knext, kok := scanPlainJSONString(data, i)
		if !kok {
			return false
		}
		i = skipJSONSpaces(data, knext)
		if i >= len(data) || data[i] != ':' {
			return false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "cwd":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			ev.Cwd, i = arena.copyJSON(val), n
		case "status":
			if seenStatus {
				return false
			}
			seenStatus = true
			if isJSONNull(data, i) {
				i += 4
			} else {
				n, ok := scanFastCheckoutStatus(data, i, &ev.Status, &arena)
				if !ok {
					return false
				}
				i = n
			}
		default:
			return false
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			if skipJSONSpaces(data, i+1) != len(data) {
				return false
			}
			*out = ev
			return true
		}
		return false
	}
}

// parseFastWorkspace decodes MsgWorkspaceUpdateEvent payloads without reflection into a single string arena.
func parseFastWorkspace(data []byte, out *protocol.Workspace) bool {
	if !workspaceFastDecode {
		return false
	}
	*out = protocol.Workspace{}
	if !utf8.Valid(data) {
		return false
	}
	i := skipJSONSpaces(data, 0)
	if i >= len(data) || data[i] != '{' {
		return false
	}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return skipJSONSpaces(data, i+1) == len(data)
	}
	arena := strArena{buf: make([]byte, len(data))}
	var w protocol.Workspace
	var seenEnv, seenCheckout bool
	for {
		key, knext, kok := scanPlainJSONString(data, i)
		if !kok {
			return false
		}
		i = skipJSONSpaces(data, knext)
		if i >= len(data) || data[i] != ':' {
			return false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "id":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.ID, i = arena.copyJSON(val), n
		case "projectId":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.ProjectID, i = arena.copyJSON(val), n
		case "title":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.Title, i = arena.copyJSON(val), n
		case "titleSource":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.TitleSource, i = protocol.TitleSource(arena.copyJSON(val)), n
		case "cwd":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.Cwd, i = arena.copyJSON(val), n
		case "kind":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.Kind, i = protocol.WorkspaceKind(arena.copyJSON(val)), n
		case "branch":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.Branch, i = arena.copyJSON(val), n
		case "baseBranch":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.BaseBranch, i = arena.copyJSON(val), n
		case "pinned":
			v, n, ok := scanFastBool(data, i)
			if !ok {
				return false
			}
			w.Pinned, i = v, n
		case "archived":
			v, n, ok := scanFastBool(data, i)
			if !ok {
				return false
			}
			w.Archived, i = v, n
		case "labelIds":
			ss, n, ok := scanFastStringSlice(data, i, &arena)
			if !ok {
				return false
			}
			w.LabelIDs, i = ss, n
		case "boardStatus":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.BoardStatus, i = protocol.WorkspaceBoardStatus(arena.copyJSON(val)), n
		case "env":
			if seenEnv {
				return false
			}
			seenEnv = true
			m, n, ok := scanFastStringMap(data, i, &arena)
			if !ok {
				return false
			}
			w.Env, i = m, n
		case "arenaGroupId":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.ArenaGroupID, i = arena.copyJSON(val), n
		case "arenaPrompt":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.ArenaPrompt, i = arena.copyJSON(val), n
		case "checkoutStatus":
			if seenCheckout {
				return false
			}
			seenCheckout = true
			if isJSONNull(data, i) {
				w.CheckoutStatus = nil
				i += 4
			} else {
				st := &protocol.CheckoutStatus{}
				n, ok := scanFastCheckoutStatus(data, i, st, &arena)
				if !ok {
					return false
				}
				w.CheckoutStatus, i = st, n
			}
		case "activeSessionIds":
			ss, n, ok := scanFastStringSlice(data, i, &arena)
			if !ok {
				return false
			}
			w.ActiveSessionIDs, i = ss, n
		case "sequence":
			v, n, ok := parseFastInt64(data, i)
			if !ok {
				return false
			}
			w.Sequence, i = v, n
		case "createdAt":
			t, n, ok := scanFastTime(data, i)
			if !ok {
				return false
			}
			w.CreatedAt, i = t, n
		case "updatedAt":
			t, n, ok := scanFastTime(data, i)
			if !ok {
				return false
			}
			w.UpdatedAt, i = t, n
		case "archivedAt":
			t, n, ok := scanFastTimePtr(data, i)
			if !ok {
				return false
			}
			w.ArchivedAt, i = t, n
		case "originalWorkDir":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.OriginalWorkDir, i = arena.copyJSON(val), n
		case "repositoryWorktrees":
			ss, n, ok := scanFastStringSlice(data, i, &arena)
			if !ok {
				return false
			}
			w.RepositoryWorktrees, i = ss, n
		case "extraDirs":
			ss, n, ok := scanFastStringSlice(data, i, &arena)
			if !ok {
				return false
			}
			w.ExtraDirs, i = ss, n
		case "arenaStart":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.ArenaStart, i = arena.copyJSON(val), n
		case "archivedSessionIds":
			ss, n, ok := scanFastStringSlice(data, i, &arena)
			if !ok {
				return false
			}
			w.ArchivedSessionIDs, i = ss, n
		case "worktreePort":
			v, n, ok := parseFastInt(data, i)
			if !ok {
				return false
			}
			w.WorktreePort, i = v, n
		case "setupBlocked":
			v, n, ok := scanFastBool(data, i)
			if !ok {
				return false
			}
			w.SetupBlocked, i = v, n
		case "autoArchivedPrUrl":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.AutoArchivedPRURL, i = arena.copyJSON(val), n
		case "snoozedUntil":
			t, n, ok := scanFastTimePtr(data, i)
			if !ok {
				return false
			}
			w.SnoozedUntil, i = t, n
		case "doneMark":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.DoneMark, i = arena.copyJSON(val), n
		case "comment":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.Comment, i = arena.copyJSON(val), n
		case "commentUpdatedAt":
			t, n, ok := scanFastTimePtr(data, i)
			if !ok {
				return false
			}
			w.CommentUpdatedAt, i = t, n
		case "parentWorkspaceId":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.ParentWorkspaceID, i = arena.copyJSON(val), n
		case "createdBy":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.CreatedBy, i = protocol.WorkspaceProvenance(arena.copyJSON(val)), n
		case "creatorSessionId":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.CreatorSessionID, i = arena.copyJSON(val), n
		case "boardCardId":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.BoardCardID, i = arena.copyJSON(val), n
		case "muted":
			v, n, ok := scanFastBool(data, i)
			if !ok {
				return false
			}
			w.Muted, i = v, n
		case "mutedUntil":
			t, n, ok := scanFastTimePtr(data, i)
			if !ok {
				return false
			}
			w.MutedUntil, i = t, n
		case "color":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.Color, i = arena.copyJSON(val), n
		case "topic":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.Topic, i = arena.copyJSON(val), n
		case "topicSource":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			w.TopicSource, i = protocol.TitleSource(arena.copyJSON(val)), n
		default:
			return false
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			if skipJSONSpaces(data, i+1) != len(data) {
				return false
			}
			*out = w
			return true
		}
		return false
	}
}

func scanFastSessionUsage(b []byte, i int) (*protocol.SessionUsage, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	u := &protocol.SessionUsage{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return u, i + 1, true
	}
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "inputTokens":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			u.InputTokens, i = v, n
		case "cachedInputTokens":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			u.CachedInputTokens, i = v, n
		case "outputTokens":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			u.OutputTokens, i = v, n
		case "totalCostUsd":
			v, n, ok := parseFastFloat64(b, i)
			if !ok {
				return nil, i, false
			}
			u.TotalCostUSD, i = v, n
		case "costUnknown":
			v, n, ok := scanFastBool(b, i)
			if !ok {
				return nil, i, false
			}
			u.CostUnknown, i = v, n
		case "contextWindowMaxTokens":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			u.ContextWindowMaxTokens, i = v, n
		case "contextWindowUsedTokens":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			u.ContextWindowUsed, i = v, n
		default:
			return nil, i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return u, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastPersistence(b []byte, i int, arena *strArena) (*protocol.SessionPersistenceHandle, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	p := &protocol.SessionPersistenceHandle{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return p, i + 1, true
	}
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "provider":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			p.Provider, i = arena.copyJSON(val), n
		case "providerSessionId":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			p.ProviderSessionID, i = arena.copyJSON(val), n
		case "nativeHandle":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			p.NativeHandle, i = arena.copyJSON(val), n
		default:
			return nil, i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return p, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastWaitingOn(b []byte, i int, arena *strArena) (*protocol.SessionWaitingOn, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	w := &protocol.SessionWaitingOn{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return w, i + 1, true
	}
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "sessionIds":
			ss, n, ok := scanFastStringSlice(b, i, arena)
			if !ok {
				return nil, i, false
			}
			w.SessionIDs, i = ss, n
		case "subagents":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			w.Subagents, i = v, n
		case "lock":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			w.Lock, i = arena.copyJSON(val), n
		default:
			return nil, i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return w, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastSessionNeeds(b []byte, i int, arena *strArena) ([]protocol.SessionNeed, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '[' {
		return nil, i, false
	}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == ']' {
		return []protocol.SessionNeed{}, i + 1, true
	}
	out := make([]protocol.SessionNeed, 0, 2)
	for {
		if i >= len(b) || b[i] != '{' {
			return nil, i, false
		}
		var item protocol.SessionNeed
		i = skipJSONSpaces(b, i+1)
		if i < len(b) && b[i] == '}' {
			i++
		} else {
			for {
				key, knext, kok := scanPlainJSONString(b, i)
				if !kok {
					return nil, i, false
				}
				i = skipJSONSpaces(b, knext)
				if i >= len(b) || b[i] != ':' {
					return nil, i, false
				}
				i = skipJSONSpaces(b, i+1)
				switch string(key) {
				case "kind":
					val, n, ok := scanFastJSONString(b, i)
					if !ok {
						return nil, i, false
					}
					item.Kind, i = arena.copyJSON(val), n
				case "text":
					val, n, ok := scanFastJSONString(b, i)
					if !ok {
						return nil, i, false
					}
					item.Text, i = arena.copyJSON(val), n
				case "since":
					t, n, ok := scanFastTime(b, i)
					if !ok {
						return nil, i, false
					}
					item.Since, i = t, n
				case "routine":
					v, n, ok := scanFastBool(b, i)
					if !ok {
						return nil, i, false
					}
					item.Routine, i = v, n
				default:
					return nil, i, false
				}
				i = skipJSONSpaces(b, i)
				if i >= len(b) {
					return nil, i, false
				}
				if b[i] == ',' {
					i = skipJSONSpaces(b, i+1)
					continue
				}
				if b[i] == '}' {
					i++
					break
				}
				return nil, i, false
			}
		}
		out = append(out, item)
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == ']' {
			return out, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastSessionTestResults(b []byte, i int, arena *strArena) (*protocol.SessionTestResults, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	tr := &protocol.SessionTestResults{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return tr, i + 1, true
	}
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "passed":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			tr.Passed, i = v, n
		case "failed":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			tr.Failed, i = v, n
		case "skipped":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			tr.Skipped, i = v, n
		case "summary":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			tr.Summary, i = arena.copyJSON(val), n
		case "at":
			t, n, ok := scanFastTime(b, i)
			if !ok {
				return nil, i, false
			}
			tr.At, i = t, n
		default:
			return nil, i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return tr, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastSessionTodoProgress(b []byte, i int, arena *strArena) (*protocol.SessionTodoProgress, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	td := &protocol.SessionTodoProgress{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return td, i + 1, true
	}
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "done":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			td.Done, i = v, n
		case "total":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			td.Total, i = v, n
		case "current":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			td.Current, i = arena.copyJSON(val), n
		case "at":
			t, n, ok := scanFastTime(b, i)
			if !ok {
				return nil, i, false
			}
			td.At, i = t, n
		default:
			return nil, i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return td, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastSessionProgress(b []byte, i int, arena *strArena) (*protocol.SessionProgress, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	p := &protocol.SessionProgress{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return p, i + 1, true
	}
	var seenTests, seenTodo bool
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "phase":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			p.Phase, i = arena.copyJSON(val), n
		case "activity":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			p.Activity, i = arena.copyJSON(val), n
		case "percent":
			v, n, ok := scanFastIntPtr(b, i)
			if !ok {
				return nil, i, false
			}
			p.Percent, i = v, n
		case "step":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			p.Step, i = v, n
		case "steps":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			p.Steps, i = v, n
		case "needs":
			ns, n, ok := scanFastSessionNeeds(b, i, arena)
			if !ok {
				return nil, i, false
			}
			p.Needs, i = ns, n
		case "pullRequest":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			p.PullRequest, i = arena.copyJSON(val), n
		case "tests":
			if seenTests {
				return nil, i, false
			}
			seenTests = true
			tr, n, ok := scanFastSessionTestResults(b, i, arena)
			if !ok {
				return nil, i, false
			}
			p.Tests, i = tr, n
		case "reportedAt":
			t, n, ok := scanFastTimePtr(b, i)
			if !ok {
				return nil, i, false
			}
			p.ReportedAt, i = t, n
		case "todo":
			if seenTodo {
				return nil, i, false
			}
			seenTodo = true
			td, n, ok := scanFastSessionTodoProgress(b, i, arena)
			if !ok {
				return nil, i, false
			}
			p.Todo, i = td, n
		default:
			return nil, i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return p, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastChildBudget(b []byte, i int) (*protocol.ChildBudget, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	cb := &protocol.ChildBudget{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return cb, i + 1, true
	}
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "turns":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			cb.Turns, i = v, n
		case "tokens":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			cb.Tokens, i = v, n
		case "costUsd":
			v, n, ok := parseFastFloat64(b, i)
			if !ok {
				return nil, i, false
			}
			cb.CostUSD, i = v, n
		case "turnsUsed":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			cb.TurnsUsed, i = v, n
		case "tokensUsed":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			cb.TokensUsed, i = v, n
		case "costUsedUsd":
			v, n, ok := parseFastFloat64(b, i)
			if !ok {
				return nil, i, false
			}
			cb.CostUsedUSD, i = v, n
		default:
			return nil, i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return cb, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastTurnLimit(b []byte, i int, arena *strArena) (*protocol.TurnLimit, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	tl := &protocol.TurnLimit{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return tl, i + 1, true
	}
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "stopId":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			tl.StopID, i = arena.copyJSON(val), n
		case "kind":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			tl.Kind, i = arena.copyJSON(val), n
		case "measure":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			tl.Measure, i = arena.copyJSON(val), n
		case "limit":
			v, n, ok := parseFastFloat64(b, i)
			if !ok {
				return nil, i, false
			}
			tl.Limit, i = v, n
		case "used":
			v, n, ok := parseFastFloat64(b, i)
			if !ok {
				return nil, i, false
			}
			tl.Used, i = v, n
		case "turnId":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			tl.TurnID, i = arena.copyJSON(val), n
		case "until":
			v, n, ok := scanFastTime(b, i)
			if !ok {
				return nil, i, false
			}
			tl.Until, i = v, n
		default:
			return nil, i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return tl, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastSessionLimits(b []byte, i int, arena *strArena) (*protocol.SessionLimits, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	l := &protocol.SessionLimits{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return l, i + 1, true
	}
	var seenBudget, seenStop bool
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "turnMaxMinutes":
			v, n, ok := scanFastIntPtr(b, i)
			if !ok {
				return nil, i, false
			}
			l.TurnMaxMinutes, i = v, n
		case "turnMaxCostUsd":
			v, n, ok := scanFastFloat64Ptr(b, i)
			if !ok {
				return nil, i, false
			}
			l.TurnMaxCostUSD, i = v, n
		case "maxCostUsd":
			v, n, ok := scanFastFloat64Ptr(b, i)
			if !ok {
				return nil, i, false
			}
			l.MaxCostUSD, i = v, n
		case "budget":
			if seenBudget {
				return nil, i, false
			}
			seenBudget = true
			cb, n, ok := scanFastChildBudget(b, i)
			if !ok {
				return nil, i, false
			}
			l.Budget, i = cb, n
		case "costUsedUsd":
			v, n, ok := parseFastFloat64(b, i)
			if !ok {
				return nil, i, false
			}
			l.CostUsedUSD, i = v, n
		case "costUnknown":
			v, n, ok := scanFastBool(b, i)
			if !ok {
				return nil, i, false
			}
			l.CostUnknown, i = v, n
		case "stop":
			if seenStop {
				return nil, i, false
			}
			seenStop = true
			tl, n, ok := scanFastTurnLimit(b, i, arena)
			if !ok {
				return nil, i, false
			}
			l.Stop, i = tl, n
		default:
			return nil, i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return l, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastSessionRecap(b []byte, i int, arena *strArena) (*protocol.SessionRecap, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	r := &protocol.SessionRecap{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return r, i + 1, true
	}
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "text":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			r.Text, i = arena.copyJSON(val), n
		case "ask":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			r.Ask, i = arena.copyJSON(val), n
		case "epoch":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			r.Epoch, i = v, n
		case "sequence":
			v, n, ok := parseFastInt64(b, i)
			if !ok {
				return nil, i, false
			}
			r.Sequence, i = v, n
		case "createdAt":
			t, n, ok := scanFastTime(b, i)
			if !ok {
				return nil, i, false
			}
			r.CreatedAt, i = t, n
		default:
			return nil, i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return r, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastAutoCompact(b []byte, i int) (*protocol.AutoCompactSetting, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	ac := &protocol.AutoCompactSetting{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return ac, i + 1, true
	}
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "enabled":
			v, n, ok := scanFastBool(b, i)
			if !ok {
				return nil, i, false
			}
			ac.Enabled, i = v, n
		case "thresholdPercent":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			ac.ThresholdPercent, i = v, n
		default:
			return nil, i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return ac, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastSessionKept(b []byte, i int, arena *strArena) (*protocol.SessionKept, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	k := &protocol.SessionKept{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return k, i + 1, true
	}
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "cause":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			k.Cause, i = protocol.WorkspaceCleanupKeepCause(arena.copyJSON(val)), n
		case "commits":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			k.Commits, i = v, n
		case "pullRequest":
			v, n, ok := parseFastInt(b, i)
			if !ok {
				return nil, i, false
			}
			k.PullRequest, i = v, n
		case "branch":
			val, n, ok := scanFastJSONString(b, i)
			if !ok {
				return nil, i, false
			}
			k.Branch, i = arena.copyJSON(val), n
		default:
			return nil, i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return k, i + 1, true
		}
		return nil, i, false
	}
}

func scanFastSessionFinish(b []byte, i int, arena *strArena) (*protocol.SessionFinish, int, bool) {
	if isJSONNull(b, i) {
		return nil, i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return nil, i, false
	}
	f := &protocol.SessionFinish{}
	i = skipJSONSpaces(b, i+1)
	if i < len(b) && b[i] == '}' {
		return f, i + 1, true
	}
	var seenKept bool
	for {
		key, knext, kok := scanPlainJSONString(b, i)
		if !kok {
			return nil, i, false
		}
		i = skipJSONSpaces(b, knext)
		if i >= len(b) || b[i] != ':' {
			return nil, i, false
		}
		i = skipJSONSpaces(b, i+1)
		switch string(key) {
		case "at":
			t, n, ok := scanFastTime(b, i)
			if !ok {
				return nil, i, false
			}
			f.At, i = t, n
		case "kept":
			if seenKept {
				return nil, i, false
			}
			seenKept = true
			k, n, ok := scanFastSessionKept(b, i, arena)
			if !ok {
				return nil, i, false
			}
			f.Kept, i = k, n
		case "autoArchived":
			v, n, ok := scanFastBool(b, i)
			if !ok {
				return nil, i, false
			}
			f.AutoArchived, i = v, n
		default:
			return nil, i, false
		}
		i = skipJSONSpaces(b, i)
		if i >= len(b) {
			return nil, i, false
		}
		if b[i] == ',' {
			i = skipJSONSpaces(b, i+1)
			continue
		}
		if b[i] == '}' {
			return f, i + 1, true
		}
		return nil, i, false
	}
}

// parseFastSessionSnapshot decodes common MsgSessionUpdateEvent payloads without reflection into a single string arena.
// Falls back cleanly to encoding/json on rare complex fields (pending permissions/questions, queued messages, rules, etc.).
func parseFastSessionSnapshot(data []byte, out *protocol.SessionSnapshot) bool {
	if !sessionSnapshotFastDecode {
		return false
	}
	*out = protocol.SessionSnapshot{}
	if !utf8.Valid(data) {
		return false
	}
	i := skipJSONSpaces(data, 0)
	if i >= len(data) || data[i] != '{' {
		return false
	}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return skipJSONSpaces(data, i+1) == len(data)
	}
	arena := strArena{buf: make([]byte, len(data))}
	var s protocol.SessionSnapshot
	var seenPersistence, seenUsage, seenLabels, seenWaitingOn, seenProgress, seenLimits, seenRecap, seenAutoCompact, seenFinish bool
	for {
		key, knext, kok := scanPlainJSONString(data, i)
		if !kok {
			return false
		}
		i = skipJSONSpaces(data, knext)
		if i >= len(data) || data[i] != ':' {
			return false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "id":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.ID, i = arena.copyJSON(val), n
		case "workspaceId":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.WorkspaceID, i = arena.copyJSON(val), n
		case "projectId":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.ProjectID, i = arena.copyJSON(val), n
		case "cwd":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.Cwd, i = arena.copyJSON(val), n
		case "title":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.Title, i = arena.copyJSON(val), n
		case "titleSource":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.TitleSource, i = protocol.TitleSource(arena.copyJSON(val)), n
		case "provider":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.Provider, i = arena.copyJSON(val), n
		case "model":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.Model, i = arena.copyJSON(val), n
		case "mode":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.Mode, i = arena.copyJSON(val), n
		case "thinkingOption":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.ThinkingOption, i = arena.copyJSON(val), n
		case "status":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.Status, i = protocol.SessionStatus(arena.copyJSON(val)), n
		case "activeTurnId":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.ActiveTurnID, i = arena.copyJSON(val), n
		case "parentSessionId":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.ParentSessionID, i = arena.copyJSON(val), n
		case "archived":
			v, n, ok := scanFastBool(data, i)
			if !ok {
				return false
			}
			s.Archived, i = v, n
		case "attentionRequired":
			v, n, ok := scanFastBool(data, i)
			if !ok {
				return false
			}
			s.AttentionRequired, i = v, n
		case "attentionReason":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.AttentionReason, i = arena.copyJSON(val), n
		case "attentionTimestamp":
			t, n, ok := scanFastTimePtr(data, i)
			if !ok {
				return false
			}
			s.AttentionTimestamp, i = t, n
		case "lastError":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.LastError, i = arena.copyJSON(val), n
		case "persistence":
			if seenPersistence {
				return false
			}
			seenPersistence = true
			p, n, ok := scanFastPersistence(data, i, &arena)
			if !ok {
				return false
			}
			s.Persistence, i = p, n
		case "usage":
			if seenUsage {
				return false
			}
			seenUsage = true
			u, n, ok := scanFastSessionUsage(data, i)
			if !ok {
				return false
			}
			s.Usage, i = u, n
		case "labels":
			if seenLabels {
				return false
			}
			seenLabels = true
			m, n, ok := scanFastStringMap(data, i, &arena)
			if !ok {
				return false
			}
			s.Labels, i = m, n
		case "epoch":
			v, n, ok := parseFastInt(data, i)
			if !ok {
				return false
			}
			s.Epoch, i = v, n
		case "lastSequence":
			v, n, ok := parseFastInt64(data, i)
			if !ok {
				return false
			}
			s.LastSequence, i = v, n
		case "sequence":
			v, n, ok := parseFastInt64(data, i)
			if !ok {
				return false
			}
			s.Sequence, i = v, n
		case "createdAt":
			t, n, ok := scanFastTime(data, i)
			if !ok {
				return false
			}
			s.CreatedAt, i = t, n
		case "updatedAt":
			t, n, ok := scanFastTime(data, i)
			if !ok {
				return false
			}
			s.UpdatedAt, i = t, n
		case "turnStartedAt":
			t, n, ok := scanFastTimePtr(data, i)
			if !ok {
				return false
			}
			s.TurnStartedAt, i = t, n
		case "activity":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.Activity, i = protocol.ActivityKind(arena.copyJSON(val)), n
		case "waitingOn":
			if seenWaitingOn {
				return false
			}
			seenWaitingOn = true
			w, n, ok := scanFastWaitingOn(data, i, &arena)
			if !ok {
				return false
			}
			s.WaitingOn, i = w, n
		case "progress":
			if seenProgress {
				return false
			}
			seenProgress = true
			p, n, ok := scanFastSessionProgress(data, i, &arena)
			if !ok {
				return false
			}
			s.Progress, i = p, n
		case "limits":
			if seenLimits {
				return false
			}
			seenLimits = true
			l, n, ok := scanFastSessionLimits(data, i, &arena)
			if !ok {
				return false
			}
			s.Limits, i = l, n
		case "lastUserText":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.LastUserText, i = arena.copyJSON(val), n
		case "lastAssistantText":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.LastAssistantText, i = arena.copyJSON(val), n
		case "recap":
			if seenRecap {
				return false
			}
			seenRecap = true
			r, n, ok := scanFastSessionRecap(data, i, &arena)
			if !ok {
				return false
			}
			s.Recap, i = r, n
		case "sideChatOf":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.SideChatOf, i = arena.copyJSON(val), n
		case "readOnly":
			v, n, ok := scanFastBool(data, i)
			if !ok {
				return false
			}
			s.ReadOnly, i = v, n
		case "autoCompact":
			if seenAutoCompact {
				return false
			}
			seenAutoCompact = true
			ac, n, ok := scanFastAutoCompact(data, i)
			if !ok {
				return false
			}
			s.AutoCompact, i = ac, n
		case "compactionCount":
			v, n, ok := parseFastInt(data, i)
			if !ok {
				return false
			}
			s.CompactionCount, i = v, n
		case "muted":
			v, n, ok := scanFastBool(data, i)
			if !ok {
				return false
			}
			s.Muted, i = v, n
		case "mutedUntil":
			t, n, ok := scanFastTimePtr(data, i)
			if !ok {
				return false
			}
			s.MutedUntil, i = t, n
		case "profileId":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.ProfileID, i = arena.copyJSON(val), n
		case "profileName":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.ProfileName, i = arena.copyJSON(val), n
		case "filesBeforeRewind":
			ss, n, ok := scanFastStringSlice(data, i, &arena)
			if !ok {
				return false
			}
			s.FilesBeforeRewind, i = ss, n
		case "workFolder":
			val, n, ok := scanFastJSONString(data, i)
			if !ok {
				return false
			}
			s.WorkFolder, i = arena.copyJSON(val), n
		case "finish":
			if seenFinish {
				return false
			}
			seenFinish = true
			f, n, ok := scanFastSessionFinish(data, i, &arena)
			if !ok {
				return false
			}
			s.Finish, i = f, n
		case "turnStallMinutes":
			v, n, ok := scanFastIntPtr(data, i)
			if !ok {
				return false
			}
			s.TurnStallMinutes, i = v, n
		default:
			return false
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			if skipJSONSpaces(data, i+1) != len(data) {
				return false
			}
			*out = s
			return true
		}
		return false
	}
}
