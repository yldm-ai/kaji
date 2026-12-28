const en = {
  lang: "en",
  madeBy: "Made by a Kaji user. Never enter a password here.",
  report: "Report",
  passcode: "Passcode",
  open: "Open",
  wrong: "That is not the passcode.",
  wait: "Too many tries. Try again later.",
  goneTitle: "This page is not available",
  gone: "It has expired or is no longer shared.",
  reportTitle: "Report this page",
  reasons: {
    fraud: "Fraud or stolen passwords",
    malware: "Harmful software",
    abuse: "Harassment, hate or violence",
    private: "Private information",
    copyright: "Copyright",
    other: "Something else",
  },
  details: "Details",
  send: "Send",
  thanks: "Thank you. The operator of this server will look at it.",
} as const;

type Widen<T> = { readonly [K in keyof T]: T[K] extends string ? string : Widen<T[K]> };

export type Texts = Widen<typeof en>;

const ja: Texts = {
  lang: "ja",
  madeBy: "Kaji のユーザーが作成したページです。パスワードは入力しないでください。",
  report: "報告",
  passcode: "パスコード",
  open: "開く",
  wrong: "パスコードが違います。",
  wait: "試行回数が多すぎます。しばらくしてからお試しください。",
  goneTitle: "このページは表示できません",
  gone: "期限が切れたか、共有が停止されています。",
  reportTitle: "このページを報告",
  reasons: {
    fraud: "詐欺、パスワードの盗難",
    malware: "有害なソフトウェア",
    abuse: "嫌がらせ、ヘイト、暴力",
    private: "個人情報",
    copyright: "著作権",
    other: "その他",
  },
  details: "詳細",
  send: "送信",
  thanks: "ありがとうございます。サーバーの運営者が確認します。",
};

const zhHans: Texts = {
  lang: "zh-Hans",
  madeBy: "由 Kaji 用户制作，请勿在此输入密码。",
  report: "举报",
  passcode: "访问码",
  open: "打开",
  wrong: "访问码不正确。",
  wait: "尝试次数过多，请稍后再试。",
  goneTitle: "此页面不可用",
  gone: "页面已过期或已停止分享。",
  reportTitle: "举报此页面",
  reasons: {
    fraud: "诈骗或盗取密码",
    malware: "有害软件",
    abuse: "骚扰、仇恨或暴力",
    private: "个人隐私信息",
    copyright: "侵犯版权",
    other: "其他",
  },
  details: "详细说明",
  send: "提交",
  thanks: "谢谢。服务器的运营者会查看。",
};

export const isReason = (reason: string): boolean => Object.hasOwn(en.reasons, reason);

/** textsFor picks the first language of the browser that the pages have. Browsers send them in the order the visitor prefers. */
export function textsFor(request: Request): Texts {
  for (const part of (request.headers.get("accept-language") ?? "").split(",")) {
    const lang = part.split(";")[0]!.trim().toLowerCase();
    if (lang === "ja" || lang.startsWith("ja-")) return ja;
    if (lang === "zh" || lang.startsWith("zh-")) return zhHans;
    if (lang === "en" || lang.startsWith("en-")) return en;
  }
  return en;
}
