// Command flow starts Kaji Flow.
package main

import (
	"github.com/yldm-ai/kaji/apps/flow/internal/shell"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
)

func main() { focus.Run(shell.Client, 1380, 840) }
