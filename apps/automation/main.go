// Command automation starts Kaji Automation.
package main

import (
	"github.com/yldm-ai/kaji/apps/automation/internal/shell"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
)

func main() { focus.Run(shell.Client, 1200, 800) }
