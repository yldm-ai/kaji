package demohost

import (
	"strings"

	"github.com/nsgo-dev/nsgo/i18n"
)

// words are what the demo says in one language of the app. Code, commands and file names are the same in each.
type words struct {
	host, calendar, shop string

	loginTitle, loginAsk, loginFound, loginFixed, loginTest, loginDone, loginDenied string

	storageTitle, storageAsk, storageRead, storageHeader, storageQuestion   string
	storageFile, storageFileWhy, storageDatabase, storageDatabaseWhy, chose string

	metricsTitle, metricsAsk, metricsSays string

	checkoutTitle, checkoutAsk, checkoutSays string

	note, heard, reading, reply, stopped, cannot string
}

var languages = map[string]words{
	"en": {
		host: "Demo computer", calendar: "Demo calendar", shop: "Demo shop",
		loginTitle: "Fix the login error", loginAsk: "People are signed out after an hour. Find out why and fix it.",
		loginFound:   "The session ends after one hour, but nothing renews it. I'll renew it on every request.",
		loginFixed:   "The session is renewed now. I'd like to run the tests before I finish.",
		loginTest:    "Run the tests",
		loginDone:    "All 24 tests pass. People stay signed in for as long as they use the calendar, and are signed out after an hour without it.",
		loginDenied:  "I left the tests alone. The fix is in `session.go`, and you can read it under Changes.",
		storageTitle: "Choose the storage", storageAsk: "Where should the calendar keep its events?",
		storageRead:   "I read how the calendar loads and saves its events. Both ways would work, so it is your choice.",
		storageHeader: "Storage", storageQuestion: "Where should the events be kept?",
		storageFile: "One file", storageFileWhy: "Simple, and easy to back up", storageDatabase: "A database", storageDatabaseWhy: "Faster with many events",
		chose:        "Good. I'll go with this: %s.",
		metricsTitle: "Watch the metrics", metricsAsk: "Follow the checkout for the next hour and tell me if anything looks wrong.",
		metricsSays:   "The checkout answers in 120 milliseconds, and no payment has failed. I'll keep watching.",
		checkoutTitle: "Checkout page", checkoutAsk: "Summarize the checkout page.",
		checkoutSays: "The checkout has three steps:\n\n1. **Address**, filled in for customers who are signed in\n2. **Payment**, with card or on delivery\n3. **Review**, where the order can still be changed\n\nA customer who goes back keeps what they typed.",
		note:         "This is the demo. No agent runs and nothing leaves this device.",
		heard:        "You wrote: %s",
		reading:      "Read the project",
		reply:        "This is the demo, so I can't work on it. On your own computer, an agent would start now, show you every step here and ask before it does something you have to allow.",
		stopped:      "Stopped.",
		cannot:       "This is the demo. That needs a computer with Kaji.",
	},
	"ja": {
		host: "デモ用コンピューター", calendar: "デモ カレンダー", shop: "デモ ショップ",
		loginTitle: "ログインエラーを直す", loginAsk: "1 時間たつとログアウトされます。原因を調べて直してください。",
		loginFound:   "セッションは 1 時間で切れますが、延長する処理がありません。リクエストのたびに延長します。",
		loginFixed:   "セッションが延長されるようになりました。仕上げの前にテストを実行させてください。",
		loginTest:    "テストを実行",
		loginDone:    "24 件のテストがすべて通りました。カレンダーを使っている間はログインしたままで、1 時間使わないとログアウトします。",
		loginDenied:  "テストは実行していません。修正は `session.go` にあり、「変更」で確認できます。",
		storageTitle: "保存先を決める", storageAsk: "カレンダーの予定はどこに保存するのがよいですか。",
		storageRead:   "予定の読み込みと保存の処理を確認しました。どちらの方法でも動くので、選んでください。",
		storageHeader: "保存先", storageQuestion: "予定をどこに保存しますか。",
		storageFile: "1 つのファイル", storageFileWhy: "単純で、バックアップも簡単", storageDatabase: "データベース", storageDatabaseWhy: "予定が多くても速い",
		chose:        "わかりました。次の方法で進めます: %s",
		metricsTitle: "指標を見守る", metricsAsk: "これから 1 時間、購入手続きを見守り、おかしな点があれば知らせてください。",
		metricsSays:   "購入手続きは 120 ミリ秒で応答し、失敗した支払いはありません。引き続き見守ります。",
		checkoutTitle: "購入ページ", checkoutAsk: "購入ページの内容をまとめてください。",
		checkoutSays: "購入手続きは 3 段階です。\n\n1. **住所**: ログインしていれば入力済みです\n2. **支払い**: カードまたは代金引換\n3. **確認**: ここでも注文を変更できます\n\n前の画面に戻っても、入力した内容は残ります。",
		note:         "これはデモです。エージェントは動かず、この端末から何も送信されません。",
		heard:        "メッセージ: %s",
		reading:      "プロジェクトを読む",
		reply:        "これはデモなので、作業はできません。自分のコンピューターにつなぐと、ここでエージェントが動き始め、一つひとつの作業を表示し、許可が必要なことは先に確認します。",
		stopped:      "停止しました。",
		cannot:       "これはデモです。この操作には Kaji の入ったコンピューターが必要です。",
	},
	"zh-Hans": {
		host: "演示电脑", calendar: "演示日历", shop: "演示商店",
		loginTitle: "修复登录错误", loginAsk: "用户一小时后就会退出登录。请找出原因并修复。",
		loginFound:   "会话一小时后过期，但没有任何地方为它续期。我会在每次请求时续期。",
		loginFixed:   "会话现在会自动续期。完成之前，我想先运行测试。",
		loginTest:    "运行测试",
		loginDone:    "24 项测试全部通过。使用日历期间会一直保持登录，闲置一小时后才会退出。",
		loginDenied:  "我没有运行测试。修复在 `session.go` 中，可以在“改动”里查看。",
		storageTitle: "选择存储方式", storageAsk: "日历的日程应该存在哪里？",
		storageRead:   "我看过了日历读取和保存日程的方式。两种办法都可行，由你决定。",
		storageHeader: "存储", storageQuestion: "日程应该存在哪里？",
		storageFile: "单个文件", storageFileWhy: "简单，也容易备份", storageDatabase: "数据库", storageDatabaseWhy: "日程很多时更快",
		chose:        "好的，就这样做：%s。",
		metricsTitle: "关注指标", metricsAsk: "接下来一小时请留意结账流程，发现异常就告诉我。",
		metricsSays:   "结账的响应时间是 120 毫秒，没有付款失败。我会继续关注。",
		checkoutTitle: "结账页面", checkoutAsk: "总结一下结账页面。",
		checkoutSays: "结账分为三步：\n\n1. **地址**，已登录的顾客会自动填好\n2. **付款**，可以刷卡或货到付款\n3. **确认**，这时仍可修改订单\n\n返回上一步时，已填写的内容会保留。",
		note:         "这是演示。没有智能体在运行，也没有任何内容离开这台设备。",
		heard:        "你写的是：%s",
		reading:      "阅读项目",
		reply:        "这是演示，所以我无法真的处理。连接你自己的电脑后，智能体会立即开始工作，在这里显示每一步，需要你允许的操作会先询问你。",
		stopped:      "已停止。",
		cannot:       "这是演示。此操作需要一台装有 Kaji 的电脑。",
	},
}

// catalog picks the language of the demo as the app picks its own, so that both show the same one.
var catalog = i18n.NewCatalog("en", "ja", "zh-Hans")

// wordsFor are the words for the BCP 47 tag locale, English when the demo has none that suit it.
func wordsFor(locale string) words {
	if w, ok := languages[catalog.Match(strings.ReplaceAll(locale, "_", "-"))]; ok {
		return w
	}
	return languages["en"]
}

// Name is what the demo computer is called in the app's language.
func Name(locale string) string { return wordsFor(locale).host }
