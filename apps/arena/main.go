// Command arena starts Kaji Arena.
package main

import (
	"github.com/yldm-ai/kaji/apps/arena/internal/shell"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
)

func main() { focus.Run(shell.Client, 1200, 800) }
