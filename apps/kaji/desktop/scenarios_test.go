//go:build !js

package main

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/workbench"
)

func TestKajiDesktopWorkbench(t *testing.T)    { workbench.Workbench(t) }
func TestKajiDesktopHasNoWorld(t *testing.T)   { workbench.HasNoWorld(t) }
func TestKajiDesktopNarrowWindow(t *testing.T) { workbench.NarrowWindow(t) }
func TestKajiDesktopLight(t *testing.T)        { workbench.Light(t) }
