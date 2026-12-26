//go:build !darwin || ios

package frame

import "github.com/nsgo-dev/nsgo/core"

func cliActivity(*core.Scope) core.Node { return core.Group{} }
