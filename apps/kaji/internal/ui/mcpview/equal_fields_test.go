package mcpview

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fieldcheck"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, equalMcpDirectoryEntry)
	fieldcheck.EveryField(t, equalMcpDirectoryInput)
	fieldcheck.EveryField(t, equalMcpDirectoryOption)
	fieldcheck.EveryField(t, equalMcpServerConfig)
	fieldcheck.EveryField(t, equalSharedMcpServer)
}
