// Command ops starts Kaji Ops.
package main

import (
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
	"github.com/yldm-ai/kaji/apps/ops/internal/shell"
)

func main() { focus.Run(shell.Client, 1200, 800) }
