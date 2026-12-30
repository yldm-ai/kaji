package protocol

import (
	"slices"
	"strings"
)

const (
	MsgSkillListReq  = "skill.list.request"
	MsgSkillListResp = "skill.list.response"
)

type AgentSkill struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source"` // "workspace" | "user" | "builtin"
	Path        string `json:"path,omitempty"`
	Content     string `json:"content,omitempty"`
	// Agents are the provider IDs of the agents known to read the folders the skill is in, whether they are installed or not.
	Agents []string `json:"agents,omitempty"`
}

// SkillSwitchAgents are the provider IDs of the agents that DaemonConfig.DisabledSkills holds for. The others have no way to be told for one session.
var SkillSwitchAgents = []string{"claude", "codex", KajiAgentProviderID}

// Folder is the name of the folder the skill is in, by which agents tell skills apart.
func (s AgentSkill) Folder() string {
	_, folder, _ := strings.Cut(s.ID, ":")
	return folder
}

// SetSkillEnabled switches the skill in a folder of this name on or off.
func (c *DaemonConfig) SetSkillEnabled(folder string, on bool) {
	c.DisabledSkills = slices.DeleteFunc(slices.Clone(c.DisabledSkills), func(name string) bool { return name == folder })
	if !on {
		c.DisabledSkills = append(c.DisabledSkills, folder)
	}
}

// SkillEnabled reports whether sessions have the skill sk.
func (c DaemonConfig) SkillEnabled(sk AgentSkill) bool {
	return sk.Path == "" || !slices.Contains(c.DisabledSkills, sk.Folder())
}
