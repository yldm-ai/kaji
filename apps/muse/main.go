package main

import (
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/muse/internal/shell"
)

func main() { desktop.Run(shell.Client, 1220, 800) }
