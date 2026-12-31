//go:build !js

package mcp

import "github.com/yldm-ai/kaji/packages/protocol"

// record prepares the entry of the access log for what the caller of a tool is about to do.
func (c *catalog) record(e protocol.AccessLogEntry) func(error) {
	if c.owner.deps.Record == nil {
		return func(error) {}
	}
	by := protocol.AccessActor{SessionID: c.caller}
	switch {
	case c.caller != "":
	case c.principal != nil:
		by = protocol.AccessActor{PrincipalID: c.principal.ID, PrincipalName: c.principal.Name, ClientType: protocol.ClientMCP}
	default:
		by = protocol.AccessActor{PrincipalID: protocol.OwnerPrincipalID, ClientType: protocol.ClientMCP}
	}
	return c.owner.deps.Record(by, e)
}
