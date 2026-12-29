//go:build !js

package welcome

import (
	"bytes"
	"testing"
)

func BenchmarkWelcomeRenderRich(b *testing.B) {
	cpu1, cpu2, cpu3 := 24.0, 62.0, 88.0
	st := Status{
		Version: "v0.2.3.125",
		Daemon:  daemonRunning,
		Address: "127.0.0.1:6767",
		Hosts: &Hosts{
			Online:  3,
			Total:   3,
			Running: 7,
			Next:    "mac-studio",
			List: []Host{
				{Name: "mac-studio", Online: true, CPU: &cpu1, Running: 2, Next: true, Own: true},
				{Name: "blackmac", Online: true, CPU: &cpu2, Running: 3},
				{Name: "linux-runner", Online: true, CPU: &cpu3, Running: 2},
			},
		},
		Providers: &Providers{
			Use:   "claude",
			Ready: []string{"claude", "codex", "gemini", "opencode"},
		},
	}
	term := terminal{rich: true, width: 100, height: 32, colors: trueColor}
	var buf bytes.Buffer
	buf.Grow(8192)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		render(&buf, st, term)
	}
}
