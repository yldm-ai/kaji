package forms

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type botTemplateText struct {
	name   string
	line   string
	detail string
}

var botTemplateZH = map[string]botTemplateText{
	"pr-review":               {"PR 代码审查", "审查待你审阅的 Pull Request，列出高风险改动与缺失测试。", "监控：待你审阅的 PR · 汇报：你要求时，以及开启连接器后收到 GitHub 事件时"},
	"bug-investigation":       {"Bug 复现排查", "在独立 worktree 中复现报告的问题并定位根因，先汇报再改代码。", "监控：你交办的 Bug 与 Issue · 汇报：你要求时，以及开启连接器后收到 Linear 或 GitHub 事件时"},
	"dependency-updates":      {"依赖安全升级", "检查过时和存在漏洞的依赖包，按紧急程度排序并提议升级。", "监控：选定仓库的依赖清单 · 汇报：每周一 9:00"},
	"security-check":          {"安全审计", "扫描已合并改动中的密钥泄漏、注入风险、权限缺失与不安全默认值。", "监控：已合并的 PR · 汇报：每周一 9:00，以及开启连接器后收到 GitHub 事件时"},
	"docs-upkeep":             {"文档同步巡检", "对照近期已合并的 PR 检查文档漂移，标出过时段落。", "监控：已合并 PR 与文档目录 · 汇报：每周三 10:00"},
	"unreviewed-session-work": {"待审智能体成果", "汇总已完成但尚未审查或提交 PR 的智能体工作区。", "监控：所有已完成的智能体工作区 · 汇报：每个工作日 9:00"},
	"workspace-cleanup":       {"工作区清理", "盘点已完成或闲置的 Git worktree，仅删除你确认勾选的项目。", "监控：已有工作区与 worktree · 汇报：每周五 16:00"},
	"ci-failures":             {"CI 失败归因", "区分偶发抖动与真实回归，持续追踪最不稳定的测试项。", "监控：失败的 CI 检查 · 汇报：每周一 9:00，以及开启连接器后收到 GitHub 事件时"},
	"release-notes":           {"发布说明起草", "根据上个标签以来合并的 PR 自动归类起草面向用户的更新日志。", "监控：自上次发布标签以来合并的 PR · 汇报：请求起草发布说明时"},
	"release-readiness":       {"发布就绪检查", "追踪失败的 CI、待审阻断 PR 与未解决的高优缺陷。", "监控：发布分支 CI、阻断 PR 与里程碑 Issue · 汇报：每个工作日 9:00"},
	"deploy-watch":            {"部署变更监控", "在每次部署 Webhook 触发时汇总随本次发布的 PR 并标注异常。", "监控：部署 Webhook 事件 · 汇报：开启连接器后每次收到部署 Webhook 时"},
	"support":                 {"支持问答分诊", "跟踪 Slack 中尚未回复的用户问题并关联已有 Issue。", "监控：选定支持频道的提问 · 汇报：每个工作日 9:00 至 17:00，每两小时"},
	"feedback":                {"用户反馈聚类", "将 Slack 中的用户反馈按主题聚类，附上人数统计与原话引用。", "监控：产品反馈频道 · 汇报：每周一 9:00"},
	"bug-intake":              {"Bug 报告建单", "把 Slack 中的缺陷反馈整理成包含复现步骤的规范 Issue 草稿。", "监控：Slack 报障消息 · 汇报：你要求时，以及开启连接器后获准提问的人在 Slack 发消息时"},
	"github-issue-triage":     {"GitHub Issue 分诊", "为新开的 Issue 提议标签、查重并列出缺失的复现信息。", "监控：新开启的 GitHub Issue · 汇报：你要求时，以及开启连接器后收到 GitHub 事件时"},
	"daily-standup":           {"每日站会纪要", "汇总你和智能体昨天交付的工作、进行中任务与下一步计划。", "监控：近期合并记录与活跃工作区 · 汇报：每个工作日 9:00"},
	"backlog-cleanup":         {"待办积压清理", "每月梳理长期停滞、疑似重复或无人认领的工单。", "监控：开放中的 Issue 与积压列表 · 汇报：每月 1 日 9:00"},
	"project-briefing":        {"项目周报简报", "每周五撰写项目进展、阻塞项与待决策清单。", "监控：项目内所有 PR、工作区与事项 · 汇报：每周五 15:00"},
	"spec-drafting":           {"一页技术方案起草", "把讨论串、Issue 或零散笔记整理成清晰的一页式设计规格。", "监控：你转发的讨论与笔记 · 汇报：草稿完成时"},
	"meeting-prep":            {"会前资料汇总", "在会议开始前提前整理相关 Issue、PR 与参考文档。", "监控：你告诉它的会议 · 汇报：你要求时"},
	"replies-you-owe":         {"待回消息提醒", "找出 Slack 或 Linear 中 @ 你但尚未回复的提问。", "监控：Slack 与 Linear 中对你的提问 · 汇报：每天 16:00"},
	"incident-notes":          {"故障时间线与复盘", "根据故障频道的消息维护 UTC 时间线，并在恢复后起草复盘报告。", "监控：故障应急频道更新 · 汇报：你要求时，以及开启连接器后获准提问的人在 Slack 发消息时"},
	"on-call-handoff":         {"值班交接汇总", "每周五总结本周告警、故障处理与待跟进事项，便于交接。", "监控：本周告警与故障记录 · 汇报：每周五 16:00"},
	"email-digest":            {"重要邮件摘要", "筛选需要你回复的邮件并列出要点，绝不擅自代发邮件。", "监控：收件箱未回复邮件（需为其智能体配置邮件工具） · 汇报：每个工作日 9:00 和 14:00"},
}

var botTemplateJA = map[string]botTemplateText{
	"pr-review":               {"PR コードレビュー", "レビュー依頼された PR を確認し、リスクの高い変更と不足テストを一覧化します。", "監視：レビュー待ちの PR · 報告：依頼時と、コネクターを有効にした後の GitHub イベント受信時"},
	"bug-investigation":       {"バグ再現・原因調査", "独立したワークツリーでバグを再現して原因を特定し、修正前に確認を求めます。", "監視：依頼されたバグ報告と Issue · 報告：依頼時と、コネクターを有効にした後の Linear・GitHub イベント受信時"},
	"dependency-updates":      {"依存パッケージ更新", "古いパッケージや脆弱性を検査し、優先度順にアップグレード案を提示します。", "監視：指定リポジトリの依存マニフェスト · 報告：毎週月曜 9:00"},
	"security-check":          {"セキュリティ監査", "マージ済み変更からシークレット漏洩・インジェクション・認証漏れを検査します。", "監視：マージ済み PR · 報告：毎週月曜 9:00 と、コネクターを有効にした後の GitHub イベント受信時"},
	"docs-upkeep":             {"ドキュメント同期確認", "最近マージされた PR とドキュメントを比較し、古い記述を検出します。", "監視：マージ済み PR とドキュメント · 報告：毎週水曜 10:00"},
	"unreviewed-session-work": {"未レビュー成果チェック", "完了済みでレビューや PR がまだないエージェント作業を一覧化します。", "監視：完了したエージェントワークスペース · 報告：平日 9:00"},
	"workspace-cleanup":       {"ワークスペース整理", "完了・放置されたワークツリーを一覧化し、選択したものだけ整理します。", "監視：既存ワークスペースとワークツリー · 報告：毎週金曜 16:00"},
	"ci-failures":             {"CI 失敗トリアージ", "不安定なテストと実際の回帰を切り分け、不安定テストを記録します。", "監視：失敗した CI チェック · 報告：毎週月曜 9:00 と、コネクターを有効にした後の GitHub イベント受信時"},
	"release-notes":           {"リリースノート作成", "前回タグ以降にマージされた PR からユーザー向けリリースノートを下書きします。", "監視：前回タグ以降のマージ済み PR · 報告：依頼時"},
	"release-readiness":       {"リリース準備チェック", "失敗中の CI、レビュー待ち PR、ブロッカー Issue を追跡します。", "監視：リリースブランチの CI とブロッカー · 報告：平日 9:00"},
	"deploy-watch":            {"デプロイ監視", "デプロイ Webhook ごとに含まれる PR を要約し、失敗を通知します。", "監視：デプロイ Webhook · 報告：コネクターを有効にした後、デプロイ Webhook を受信するたび"},
	"support":                 {"サポート質問トリアージ", "Slack の未回答質問を整理し、既存 Issue と紐付けます。", "監視：サポートチャンネル · 報告：平日 9:00～17:00 の 2 時間ごと"},
	"feedback":                {"フィードバック集計", "Slack の顧客フィードバックをテーマ別に集計し、件数と引用をまとめます。", "監視：フィードバックチャンネル · 報告：毎週月曜 9:00"},
	"bug-intake":              {"バグ報告起票", "Slack のバグ報告から再現手順付きの Issue 下書きを作成します。", "監視：Slack のバグ投稿 · 報告：依頼時と、コネクターを有効にした後に質問を許可されたユーザーが Slack に投稿した時"},
	"github-issue-triage":     {"GitHub Issue トリアージ", "新規 Issue にラベル・重複候補・不足情報を提案します。", "監視：新規 GitHub Issue · 報告：依頼時と、コネクターを有効にした後の GitHub イベント受信時"},
	"daily-standup":           {"デイリースタンドアップ", "昨日あなたとエージェントが出荷した内容と次の予定を要約します。", "監視：直近のマージと作業中ワークスペース · 報告：平日 9:00"},
	"backlog-cleanup":         {"バックログ整理", "放置された Issue・重複候補・担当者未設定チケットを月次で整理します。", "監視：オープン中の Issue · 報告：毎月 1 日 9:00"},
	"project-briefing":        {"プロジェクト週報", "変更点・ブロッカー・判断が必要な事項を毎週金曜にまとめます。", "監視：プロジェクト内の PR と作業項目 · 報告：毎週金曜 15:00"},
	"spec-drafting":           {"1 ページ仕様書作成", "スレッドやメモから簡潔な 1 ページの設計仕様書を下書きします。", "監視：共有されたスレッドやメモ · 報告：下書き完了時"},
	"meeting-prep":            {"会議事前ブリーフ", "会議前に関連 Issue・PR・ドキュメントをまとめて共有します。", "監視：伝えられた会議 · 報告：依頼時"},
	"replies-you-owe":         {"未返信メンション確認", "Slack や Linear であなた宛ての未返信の質問を一覧化します。", "監視：Slack / Linear の質問 · 報告：毎日 16:00"},
	"incident-notes":          {"インシデント記録・振り返り", "障害チャンネルで UTC タイムラインを管理し、収束後にポストモーテムを下書きします。", "監視：インシデントチャンネル · 報告：依頼時と、コネクターを有効にした後に質問を許可されたユーザーが Slack に投稿した時"},
	"on-call-handoff":         {"オンコール引き継ぎ", "1 週間のアラート・障害・残タスクを毎週金曜にまとめます。", "監視：週内のアラートと障害履歴 · 報告：毎週金曜 16:00"},
	"email-digest":            {"重要メール要約", "返信が必要なメールを整理します。自動で送信することはありません。", "監視：受信トレイの要返信メール（エージェントにメールツールの設定が必要） · 報告：平日 9:00 と 14:00"},
}

func LocalizedTemplateText(cx *core.Scope, tpl protocol.BotTemplate) (name, line, detail string) {
	lang := strings.ToLower(i18n.Language(cx))
	if strings.HasPrefix(lang, "zh") {
		if t, ok := botTemplateZH[tpl.ID]; ok {
			return t.name, t.line, t.detail
		}
	} else if strings.HasPrefix(lang, "ja") {
		if t, ok := botTemplateJA[tpl.ID]; ok {
			return t.name, t.line, t.detail
		}
	}
	return tpl.Name, tpl.Line, fmt.Sprintf("%s · %s", tpl.Watches, tpl.Reports)
}

// starterTeam are the templates of the bots that a new team begins with.
var starterTeam = []string{"bug-investigation", "pr-review", "daily-standup"}

// AddStarterTeam adds the starter bots, named in the language of the app, in a group of their own.
func AddStarterTeam(cx *core.Scope, app *state.AppState) {
	var members []protocol.BotCreateRequest
	for _, id := range starterTeam {
		req := protocol.BotCreateRequest{TemplateID: id}
		// Without the list of templates the host names the bot itself.
		for _, t := range app.Bots.Templates.GetUntracked() {
			if t.ID == id {
				req.Name, req.Purpose, _ = LocalizedTemplateText(cx, t)
			}
		}
		members = append(members, req)
	}
	app.Bots.AddStarterTeam(members, protocol.BotGroup{Name: locales.BotsStarterTeamName(cx)})
}
