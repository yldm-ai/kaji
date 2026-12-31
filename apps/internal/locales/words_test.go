package locales

import (
	"os"
	"strings"
	"testing"
)

// TestChineseUsesOneWordForEachThing keeps words out of the Chinese texts that were replaced by the one the rest of the app uses.
func TestChineseUsesOneWordForEachThing(t *testing.T) {
	data, err := os.ReadFile("zh-Hans.yaml")
	if err != nil {
		t.Fatal(err)
	}
	key := ""
	for line := range strings.Lines(string(data)) {
		text, isText := strings.CutPrefix(line, "  message:")
		if !isText {
			if !strings.HasPrefix(line, " ") {
				key = strings.TrimRight(line, ":\n")
			}
			continue
		}
		for retired, word := range map[string]string{"提供方": "提供商", "服务商": "提供商", "子代理": "子智能体", "集群": "蜂群", "工作树": "worktree", "拉取请求": "Pull Request"} {
			if strings.Contains(text, retired) {
				t.Errorf("%s says %s, the rest of the app %s", key, retired, word)
			}
		}
	}
}

// TestTextsNameKajiItself keeps the names of the programs that Kaji took ideas from out of what users read.
func TestTextsNameKajiItself(t *testing.T) {
	for _, file := range []string{"en.yaml", "ja.yaml", "zh-Hans.yaml"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(data)) {
			if !strings.HasPrefix(line, "  message:") {
				continue
			}
			for _, name := range []string{"Paseo", "Orca", "Cindy"} {
				if strings.Contains(line, name) {
					t.Errorf("%s names %s:%s", file, name, line)
				}
			}
		}
	}
}

// TestJapaneseSignsInAndOutWithTheSameWord looks at the two buttons of the Tailscale card.
func TestJapaneseSignsInAndOutWithTheSameWord(t *testing.T) {
	m := In("ja")
	if in, out := m.TailnetSignIn(), m.TailnetSignOut(); !strings.Contains(in, "サインイン") || out != "サインアウト" {
		t.Errorf("the card signs in with %q and out with %q", in, out)
	}
}
