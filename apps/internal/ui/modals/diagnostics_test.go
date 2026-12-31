//go:build !js

package modals

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
)

// TestDiagnosticsAreInTheLanguageOfTheApp opens the diagnostics in Japanese and in Chinese.
func TestDiagnosticsAreInTheLanguageOfTheApp(t *testing.T) {
	for language, want := range map[string][]string{
		"ja":      {"接続", "接続済み", "サーバー ID", "プラットフォーム", "プロバイダー", "ワークスペース / セッション", "1 / 1"},
		"zh-Hans": {"连接", "已连接", "服务器 ID", "平台", "提供商", "工作区 / 会话", "1 / 1"},
	} {
		t.Run(language, func(t *testing.T) {
			r := fakehost.Start(t, nil, diagnosticsDialog, nsgotest.Environment(core.Environment{Locale: language}))
			r.Post(func() { r.State.DiagnosticsOpen.Set(true) })
			r.WaitFor("id:diagnostics-dialog", 5*time.Second)
			r.Settle()
			for _, text := range want {
				if !r.Exists("id:diagnostics-dialog >> text:\"" + text + "\"") {
					t.Errorf("the dialog does not say %q", text)
				}
			}
		})
	}
}
