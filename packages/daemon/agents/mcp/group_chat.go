//go:build !js

package mcp

import (
	"errors"
	"reflect"
	"strings"
	"sync"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/yldm-ai/kaji/packages/daemon/automation/bots"
)

var mcpJSONCompatOpts = jsonv1.DefaultOptionsV1()

type groupScopeFields struct {
	BotID       string `json:"botId"`
	GroupID     string `json:"groupId"`
	WorkspaceID string `json:"workspaceId"`
	Cwd         string `json:"cwd"`
}

type groupStringField struct {
	found     bool
	index     []int
	singleIdx int
	isPtr     bool
}

type groupScopeSpec struct {
	useJSON     bool
	botID       groupStringField
	groupID     groupStringField
	workspaceID groupStringField
	cwd         groupStringField
}

var groupScopeCache sync.Map // map[reflect.Type]*groupScopeSpec

func lookupGroupScopeSpec(t reflect.Type) *groupScopeSpec {
	if v, ok := groupScopeCache.Load(t); ok {
		return v.(*groupScopeSpec)
	}
	spec := computeGroupScopeSpec(t)
	groupScopeCache.Store(t, spec)
	return spec
}

func computeGroupScopeSpec(t reflect.Type) *groupScopeSpec {
	if t == nil {
		return &groupScopeSpec{}
	}
	if t.Implements(jsonMarshalerType) || (t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(jsonMarshalerType)) {
		return &groupScopeSpec{useJSON: true}
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
		if t.Implements(jsonMarshalerType) {
			return &groupScopeSpec{useJSON: true}
		}
	}
	if t.Kind() != reflect.Struct {
		return &groupScopeSpec{useJSON: true}
	}
	spec := &groupScopeSpec{}
	var walk func(st reflect.Type, prefix []int) bool
	walk = func(st reflect.Type, prefix []int) bool {
		for i := 0; i < st.NumField(); i++ {
			f := st.Field(i)
			if !f.IsExported() && !f.Anonymous {
				continue
			}
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name, _, _ := strings.Cut(tag, ",")
			if f.Anonymous && name == "" {
				ft := f.Type
				if ft.Kind() == reflect.Pointer {
					spec.useJSON = true
					return false
				}
				if ft.Kind() == reflect.Struct {
					idx := append(append([]int(nil), prefix...), i)
					if !walk(ft, idx) {
						return false
					}
					continue
				}
			}
			jsonName := name
			if jsonName == "" {
				jsonName = f.Name
			}
			var dst *groupStringField
			switch {
			case strings.EqualFold(jsonName, "botId"):
				dst = &spec.botID
			case strings.EqualFold(jsonName, "groupId"):
				dst = &spec.groupID
			case strings.EqualFold(jsonName, "workspaceId"):
				dst = &spec.workspaceID
			case strings.EqualFold(jsonName, "cwd"):
				dst = &spec.cwd
			default:
				continue
			}
			if dst.found {
				// Duplicate/ambiguous field name: fall back to JSON to match encoding/json precedence.
				spec.useJSON = true
				return false
			}
			idx := append(append([]int(nil), prefix...), i)
			singleIdx := -1
			if len(idx) == 1 {
				singleIdx = idx[0]
			}
			switch {
			case f.Type.Kind() == reflect.String:
				*dst = groupStringField{found: true, index: idx, singleIdx: singleIdx}
			case f.Type.Kind() == reflect.Pointer && f.Type.Elem().Kind() == reflect.String:
				*dst = groupStringField{found: true, index: idx, singleIdx: singleIdx, isPtr: true}
			default:
				spec.useJSON = true
				return false
			}
		}
		return true
	}
	walk(t, nil)
	return spec
}

func readGroupStringField(v reflect.Value, f groupStringField) string {
	if !f.found {
		return ""
	}
	var fv reflect.Value
	if f.singleIdx >= 0 {
		fv = v.Field(f.singleIdx)
	} else {
		fv = v.FieldByIndex(f.index)
	}
	if f.isPtr {
		if fv.IsNil() {
			return ""
		}
		return fv.Elem().String()
	}
	return fv.String()
}

func extractGroupScopeFields(args any) (groupScopeFields, error) {
	if args == nil {
		return groupScopeFields{}, nil
	}
	if m, ok := args.(map[string]any); ok {
		var in groupScopeFields
		var seen uint8
		fallback := false
		for k, val := range m {
			var dst *string
			var bit uint8
			switch {
			case k == "botId" || strings.EqualFold(k, "botId"):
				dst, bit = &in.BotID, 1<<0
			case k == "groupId" || strings.EqualFold(k, "groupId"):
				dst, bit = &in.GroupID, 1<<1
			case k == "workspaceId" || strings.EqualFold(k, "workspaceId"):
				dst, bit = &in.WorkspaceID, 1<<2
			case k == "cwd" || strings.EqualFold(k, "cwd"):
				dst, bit = &in.Cwd, 1<<3
			default:
				continue
			}
			if seen&bit != 0 {
				fallback = true
				break
			}
			seen |= bit
			if val == nil {
				continue
			}
			s, ok := val.(string)
			if !ok {
				fallback = true
				break
			}
			*dst = s
		}
		if !fallback {
			return in, nil
		}
	} else {
		spec := lookupGroupScopeSpec(reflect.TypeOf(args))
		if !spec.useJSON {
			if !spec.botID.found && !spec.groupID.found && !spec.workspaceID.found && !spec.cwd.found {
				return groupScopeFields{}, nil
			}
			v := reflect.ValueOf(args)
			if v.Kind() == reflect.Pointer {
				if v.IsNil() {
					return groupScopeFields{}, nil
				}
				v = v.Elem()
			}
			return groupScopeFields{
				BotID:       readGroupStringField(v, spec.botID),
				GroupID:     readGroupStringField(v, spec.groupID),
				WorkspaceID: readGroupStringField(v, spec.workspaceID),
				Cwd:         readGroupStringField(v, spec.cwd),
			}, nil
		}
	}
	raw, err := jsonv2.Marshal(args, mcpJSONCompatOpts)
	if err != nil {
		return groupScopeFields{}, err
	}
	var in groupScopeFields
	if err := jsonv2.Unmarshal(raw, &in, mcpJSONCompatOpts); err != nil {
		return groupScopeFields{}, err
	}
	return in, nil
}

// groupChatTools are the tools of a session that works for a group of a chat service, or for a person whom the owner keeps to the chat, besides those of the browser. They act on its own conversation, its own bot or its own folder. Every other tool is refused, also one that is added later, because these people may not reach the other projects, sessions and automations of the owner.
//
// Note: why each kind is in or out, see .agents/notes/implemented/feature/2026-12-28-a-group-stays-in-its-project.md.
var groupChatTools = map[string]bool{
	"report_progress": true, "render_visual": true, "make_picture": true, "canvas_look": true, "canvas_draw": true,
	"list_models": true, "list_providers": true, "inspect_provider": true, "get_current_workspace": true,
	// The parent of a worker is a session of the same group, and a session answers only its own workers.
	"ask_parent": true, "reply": true,

	"bot_spawn_worker": true, "bot_read_memory": true, "bot_write_memory": true, "bot_list_items": true,
	"bot_create_item": true, "bot_update_item": true, "bot_ask_owner": true, "bot_suggest": true,

	"git_status": true, "ci_logs": true, "comment_on_issue": true, "set_issue_state": true,
	"pull_request_read": true, "pull_request_create": true, "pull_request_update": true, "pull_request_respond": true,
	"pull_request_review": true, "pull_request_merge": true,
}

var (
	errGroupTool   = errors.New("this work was asked for in a group, through a connector or by somebody whom the owner keeps to the chat, which may not use this tool: it reaches beyond the project set there")
	errGroupTarget = errors.New("this work was asked for in a group, through a connector or by somebody whom the owner keeps to the chat, so this tool works only with the bot itself, its own workspace and its own folder")
)

// keepInGroup refuses a call with which a session that works for a group would reach beyond what the owner set for the chat.
func (c *catalog) keepInGroup(tool string, args any) error {
	if c.owner == nil {
		return nil
	}
	snap, ok := c.owner.sessions.Get(c.caller)
	if !ok || bots.GroupChat(snap) == "" {
		return nil
	}
	if !groupChatTools[tool] && !strings.HasPrefix(tool, "browser_") {
		return errGroupTool
	}
	in, err := extractGroupScopeFields(args)
	if err != nil {
		return err
	}
	if id := strings.TrimSpace(in.BotID); id != "" && id != snap.Labels["kaji.bot_id"] {
		b, err := c.owner.deps.Bots.GetBot(id)
		if err != nil || b.ID != snap.Labels["kaji.bot_id"] {
			return errGroupTarget
		}
	}
	if strings.TrimSpace(in.GroupID) != "" || in.WorkspaceID != "" && in.WorkspaceID != snap.WorkspaceID {
		return errGroupTarget
	}
	// The folder of a worker is compared with the project of the chat where it starts.
	if cwd := strings.TrimSpace(in.Cwd); cwd != "" && tool != "bot_spawn_worker" && !bots.InFolder(cwd, snap.Cwd) {
		return errGroupTarget
	}
	return nil
}
