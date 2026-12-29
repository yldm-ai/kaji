//go:build !js

package main

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/internal/uitest/navigation"
)

func TestKajiMainWindowOpensAtSavedFrame(t *testing.T) {
	navigation.MainWindowOpensAtSavedFrame(t, true, appMain)
}
