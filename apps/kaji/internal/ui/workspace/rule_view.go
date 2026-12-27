package workspace

import (
	"github.com/nsgo-dev/nsgo/core"

	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
)

var RuleView = core.NewKey[func(cx *core.Scope, f *reviewdata.RuleForm, open func() bool) core.Node]("kaji.workspace.rule", nil)
