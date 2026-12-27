package orders

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
)

// PhoneStudio is the active host's company for the phone's pages: its roster, its missions and what is being written to them. The shell makes one for each host and keeps it while pages come and go.
type PhoneStudio struct {
	Control *ControlPhone
	Orders  OrdersPage
}

// Views connects the shared company actions to the pages of this host.
func (s *PhoneStudio) Views() *companydata.OrderViews {
	return &companydata.OrderViews{
		Look:              PhoneLook,
		Decision:          PhoneDecision,
		Revision:          PhoneRevision,
		QueueIcon:         PhoneQueueIcon,
		Stopped:           PhoneStopped,
		Asked:             PhoneAsked,
		MissionTeam:       MissionTeam,
		Mission:           PhoneMission,
		CompanyOperations: CompanyOperationsPhone,
		Task: func(cx *core.Scope, id string, title func() string, toggle func(), line core.Node) core.Node {
			return phone.OrderBleed(phone.OrderPress(cx, id, title, core.Style{Padding: core.Symmetric(10, phone.Inset)}, toggle, line))
		},
		Link: func(id string, icon func() *core.SVG, text, value func() string, press func()) core.Node {
			return phone.OrderAction{TestID: id, Icon: icon, Text: text, Value: value, Push: true, OnPress: press}
		},
		Bind: func(cx *core.Scope, data companydata.Orders, deps companydata.ControlRoomDeps, project *core.Signal[string]) {
			s.Orders = OrdersPage(data)
			s.Orders.BindRoutes(cx)
			s.Control = NewControlPhone(cx, deps, project)
		},
	}
}
