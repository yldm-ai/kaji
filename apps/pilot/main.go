// Command pilot starts Kaji Pilot.
package main

import (
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
	"github.com/yldm-ai/kaji/apps/pilot/internal/shell"
)

func main() { focus.Run(shell.Client, 1200, 800) }
