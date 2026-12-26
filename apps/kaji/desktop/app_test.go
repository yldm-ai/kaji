//go:build !js

package main

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

func TestMain(m *testing.M) { fixture.Main(m) }
