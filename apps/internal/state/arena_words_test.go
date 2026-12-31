package state

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestArenaSaysWhyInTheUsersLanguage gives every refusal of the daemon a text of the app's own, and none to an older daemon, which sends no code and whose own words are shown.
func TestArenaSaysWhyInTheUsersLanguage(t *testing.T) {
	m := locales.In("zh-Hans")
	winner := protocol.Workspace{Title: "方案二", Branch: "arena/2", Kind: protocol.WorkspaceKindWorktree, OriginalWorkDir: "/src/shop"}
	for code, want := range map[protocol.CheckoutErrorCode]string{
		protocol.CheckoutErrNotGitRepo:      "不是 Git 仓库",
		protocol.CheckoutErrFolderGone:      "“方案二”的文件夹已经不在了",
		protocol.CheckoutErrUncommitted:     "“方案二”有未提交的改动",
		protocol.CheckoutErrNoBranch:        "“方案二”没有检出任何分支",
		protocol.CheckoutErrBranchBehind:    "缺少 arena/2 上的提交",
		protocol.CheckoutErrNothingToMerge:  "“方案二”没有可合并的内容",
		protocol.CheckoutErrNoTargetBranch:  "shop 没有检出任何分支",
		protocol.CheckoutErrNotAllowed:      "shop 现在不能合并",
		protocol.CheckoutErrNotSettled:      "已采用“方案二”，但后续步骤没有全部完成：daemon words",
		protocol.CheckoutErrWorkspaceGone:   "这个工作区在电脑上已经不存在了",
		protocol.CheckoutErrUnknownProvider: "电脑上没有其中一个选定的智能体",
		protocol.CheckoutErrInvalidRequest:  "电脑没有接受这个竞技场：daemon words",
	} {
		err := fmt.Errorf("adopt: %w", &protocol.CheckoutError{Code: code, Message: "daemon words"})
		if got := arenaRefusal(m, err, winner); !strings.Contains(got, want) {
			t.Errorf("%s is told as %q, want %q", code, got, want)
		}
	}
	conflict := &protocol.CheckoutError{Code: protocol.CheckoutErrMergeConflict, Message: "merge conflict", ConflictFiles: []string{"a.go", "b.go"}}
	if got := arenaRefusal(m, conflict, winner); got != "合并冲突：a.go, b.go" {
		t.Errorf("a conflict is told as %q", got)
	}
	if got := arenaRefusal(m, errors.New("an older daemon's words"), winner); got != "" {
		t.Errorf("an error without a code is told as %q", got)
	}
	if got := arenaAdopted(m, protocol.ArenaAdoptResponse{MergedBranch: "arena/2", TargetCwd: "/src/shop", Message: "Merged arena/2 into shop"}, winner); got != "已把 arena/2 合并到 shop" {
		t.Errorf("a merge is told as %q", got)
	}
	if got := arenaAdopted(m, protocol.ArenaAdoptResponse{TargetCwd: "/src/shop", Message: "Adopted"}, protocol.Workspace{Title: "方案二"}); got != "已采用“方案二”" {
		t.Errorf("a winner without a merge is told as %q", got)
	}
}
