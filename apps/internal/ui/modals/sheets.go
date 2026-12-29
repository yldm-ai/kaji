package modals

import (
	"github.com/nsgo-dev/nsgo/core"
	formdata "github.com/yldm-ai/kaji/apps/internal/ui/modals/forms"
)

var sheetViews = core.NewKey[*formdata.Sheets]("kaji.modals.sheets", nil)
