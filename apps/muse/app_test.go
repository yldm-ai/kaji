//go:build !js

package main

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
)

func TestMain(m *testing.M) { fixture.Main(m) }
