package main

import (
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/ops/internal/shell"
)

func main() { desktop.Run(shell.Client, 1220, 800) }
