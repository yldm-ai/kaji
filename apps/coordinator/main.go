// Command coordinator starts the main chat and its parallel task conversations.
package main

import (
	"github.com/yldm-ai/kaji/apps/coordinator/internal/shell"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
)

func main() { focus.Run(shell.Client, 1160, 780) }
