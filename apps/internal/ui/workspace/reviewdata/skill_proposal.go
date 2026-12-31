package reviewdata

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SkillForm is a proposed skill as the user reads and changes it before it is installed.
type SkillForm struct {
	App                             *state.AppState
	SessionID, ProposalID           string
	Name, Description, Instructions *core.Signal[string]
	// Err is why the host did not install it, such as a name another skill has.
	Err  *core.Signal[string]
	Busy *core.Signal[bool]
	// Close leaves the review; the proposal stays on its card.
	Close func()
}

// NewSkillForm starts from proposal p of session sessionID.
func NewSkillForm(cx *core.Scope, app *state.AppState, sessionID string, p protocol.SkillProposal, close func()) *SkillForm {
	return &SkillForm{
		App: app, SessionID: sessionID, ProposalID: p.ID,
		Name: core.NewSignal(cx, p.Name), Description: core.NewSignal(cx, p.Description), Instructions: core.NewSignal(cx, p.Instructions),
		Err: core.NewSignal(cx, ""), Busy: core.NewSignal(cx, false), Close: close,
	}
}

// Incomplete reports that the skill cannot be installed as it is, or that the host is at it.
func (f *SkillForm) Incomplete() bool {
	return f.Busy.Get() || strings.TrimSpace(f.Name.Get()) == "" || strings.TrimSpace(f.Description.Get()) == "" || strings.TrimSpace(f.Instructions.Get()) == ""
}

func (f *SkillForm) Install() {
	f.Busy.Set(true)
	f.Err.Set("")
	f.App.ResolveSkillProposal(protocol.SessionSkillProposalResolveRequest{
		SessionID: f.SessionID, ProposalID: f.ProposalID, Install: true,
		Name: strings.TrimSpace(f.Name.GetUntracked()), Description: strings.TrimSpace(f.Description.GetUntracked()), Instructions: strings.TrimSpace(f.Instructions.GetUntracked()),
	}, func(err error) {
		f.Busy.Set(false)
		if err != nil {
			f.Err.Set(f.App.UserError(err))
			return
		}
		f.Close()
	})
}
