package browserauto

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// PaymentFacts is what PaymentScript found out about the element a command is about to act on and the page around it. The page wrote all of it, so it is shown as a quote and never decides anything in the page's favor beyond what Payment reads from it.
type PaymentFacts struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason"`
	// URL is where the page is now.
	URL string `json:"url"`
	// Labels are the texts of the controls the command would press.
	Labels []string `json:"labels"`
	// Buttons are the texts of all controls of the page, for a script that could press any of them.
	Buttons []string `json:"buttons"`
	// Card says that fields for a card, or the frame of a payment service, are in sight.
	Card bool `json:"card"`
	// Service says that the control is in the frame of a payment service, whose inside the app cannot read.
	Service bool `json:"service"`
	// Outside says that a payment service's frame is in sight.
	Outside bool   `json:"outside"`
	Amount  string `json:"amount"`
}

// Payment is a step that would pay, as the user is asked about it.
type Payment struct {
	// Host is the site, Label the control's own text, "" for a script or a payment service's frame, and Amount the total the page names, "" when it names none.
	Host, Label, Amount string
}

const paymentLabelMax = 120

var (
	// payWords are labels that pay or order by themselves.
	payWords = regexp.MustCompile(`(?i)\b(pay|paypal|apple-pay|google-pay)\b|\bbuy(ing)? (it )?now\b|^buy$|^buy (with|for)\b|\bplace (your |my |the |an )?(order|bid)\b|\b(complete|confirm|submit|finish|finali[sz]e) (your |my |the )?(order|purchase|payment|booking)\b|\b(confirm|agree|order|book|subscribe|review) (and|&) pay\b|\border now\b|^purchase\b|\b(make|send) (a |your |the )?payment\b` +
		`|支付|付款|付钱|付費|付费|立即购买|立即購買|马上买|提交订单|提交訂單|确认订单|確認訂單|下单|下單|結帳並付款` +
		`|支払|購入する|購入を確定|今すぐ買う|今すぐ購入|注文を確定|注文する|注文を確認` +
		`|결제|구매하기|바로구매|주문하기` +
		`|\b(pagar|comprar|paga ora|acquista|payer|acheter|bezahlen|zahlungspflichtig|jetzt kaufen|kaufen|kostenpflichtig|betalen|kopen|zapłać|kup teraz)\b|realizar (el )?pedido|finalizar (la )?compra|passer (la )?commande|valider (la )?commande|effettua (l')?ordine|оплатить|купить|оформить заказ`)
	// notPay are labels that hold one of these words and only lead somewhere or choose how to pay.
	notPay = regexp.MustCompile(`(?i)\b(history|methods?|options?|settings|help|details|faq|policy|receipts?)\b|支付方式|付款方式|支付设置|付款设置|支付宝账|记录|記錄|历史|歷史|支払い方法|支払方法|履歴|결제 ?수단|내역`)
	// surelyPay are labels that pay whatever else they say, as "Pay $20.00, see details" does.
	surelyPay = regexp.MustCompile(`(?i)\bpay now\b|^pay with\b|\bpay\W{0,3}([a-z]{2,3}\s?)?[$€£¥￥₩₹₽]?\s?\d|\bbuy (it )?now\b|\bplace (your |my |the |an )?(order|bid)\b|\b(confirm|agree|order|book|subscribe|review) (and|&) pay\b` +
		`|(立即|确认|確認)(支付|付款|购买|購買)|(支付|付款)\s?[¥￥$]\s?\d|提交订单|提交訂單|注文を確定|購入を確定|今すぐ購入`)
	// commitWords finish something, which on a page that takes payments is the payment.
	commitWords = regexp.MustCompile(`(?i)\b(confirm|complete|submit|finish|place|subscribe|donate|order|book|purchase|buy|start|agree|authori[sz]e|approve)\b|确认|確認|提交|完成|确定|確定|订阅|訂閱|申し込|登録|확인|완료|confirmar|confirmer|valider|bestätigen|abschicken|bestellen|conferma|подтвердить`)
	// nextWords go on, which beside card fields can be what sends them.
	nextWords = regexp.MustCompile(`(?i)\b(continue|next|proceed|save|ok|send|done|go)\b|继续|繼續|下一步|次へ|続ける|계속|다음|continuar|continuer|weiter|continua|далее|продолжить`)
	payPath   = regexp.MustCompile(`(?i)(^|[/._-])(checkout|payments?|pay|cashier|billing)([/._-]|$)`)
)

func labelPays(label string) bool {
	return surelyPay.MatchString(label) || payWords.MatchString(label) && !notPay.MatchString(label)
}

// PaymentOf judges whether acting on the control of f in the page at pageURL would pay. script is for a script of a session, which can press everything in the page.
//
// It errs towards asking: a question too many costs the user a press, and one too few their money. Only the user's own servers are left out, unless a payment service shows in the page: sessions test shops there all the time, and nothing is bought.
func PaymentOf(pageURL string, f PaymentFacts, script bool) (Payment, bool) {
	u, err := url.Parse(pageURL)
	if err != nil {
		u = &url.URL{}
	}
	if ownServer(u) && !f.Outside {
		return Payment{}, false
	}
	p := Payment{Host: u.Host, Amount: strings.TrimSpace(f.Amount)}
	if p.Host == "" {
		p.Host = pageURL
	}
	checkout := f.Card || payPath.MatchString(u.Hostname()) || payPath.MatchString(u.Path)
	if script {
		if checkout {
			return p, true
		}
		for _, b := range f.Buttons {
			if labelPays(b) {
				return p, true
			}
		}
		return Payment{}, false
	}
	for _, l := range f.Labels {
		l = strings.Join(strings.Fields(l), " ")
		if labelPays(l) || checkout && commitWords.MatchString(l) || f.Card && nextWords.MatchString(l) {
			if r := []rune(l); len(r) > paymentLabelMax {
				l = string(r[:paymentLabelMax]) + "…"
			}
			p.Label = l
			return p, true
		}
	}
	return p, f.Service
}

func ownServer(u *url.URL) bool {
	if u.Scheme == "file" {
		return true
	}
	h := strings.ToLower(u.Hostname())
	ip := net.ParseIP(h)
	return h == "localhost" || strings.HasSuffix(h, ".localhost") || ip != nil && ip.IsLoopback()
}

// PaymentScript finds out what PaymentOf judges. resolveExpr is the element the command names, "" for the one that has the keyboard. With point, x and y are where a click lands, since something else can lie there. With enter, the element gets the Enter key, which also sends its form. all lists the labels of every control instead.
func PaymentScript(resolveExpr string, point bool, x, y float64, enter, all bool) string {
	if resolveExpr == "" {
		resolveExpr = "focused()"
	}
	return fmt.Sprintf(`(() => {
  const point = %t, x = %g, y = %g, enter = %t, all = %t;
  const focused = () => {
    let el = document.activeElement;
    for (let next = el; next; ) {
      el = next;
      next = null;
      try { next = (el.shadowRoot && el.shadowRoot.activeElement) || (el.contentDocument && el.contentDocument.activeElement); } catch (e) {}
    }
    return el || document.body;
  };
  const element = all ? document.body : %s;
  if (!element || !element.isConnected) return { ok: false, reason: 'stale_ref' };
  const doc = element.ownerDocument;
  const CONTROL = 'button, a, summary, label, iframe, input, [role="button"], [role="link"], [role="menuitem"], [role="switch"], [role="slider"]';
  const PRESSED = ['submit', 'button', 'image', 'reset'];
  const SERVICE = /(^|\.)(stripe\.com|stripe\.network|paypal\.com|paypalobjects\.com|adyen\.com|braintreegateway\.com|braintree-api\.com|checkout\.com|squareup\.com|squarecdn\.com|klarna\.com|pay\.google\.com|apple-pay-gateway\.apple\.com|razorpay\.com|mollie\.com|worldpay\.com|authorize\.net|cybersource\.com|alipay\.com|pay\.weixin\.qq\.com|payments-amazon\.com|paddle\.com|lemonsqueezy\.com|recurly\.com|shopifycs\.com|shop\.app|pay\.jp|komoju\.com|tosspayments\.com|mercadopago\.com|yookassa\.ru)$/i;
  const CARD = 'input[autocomplete*="cc-" i], input[name*="cardnum" i], input[name*="card_num" i], input[name*="card-num" i], input[id*="cardnum" i], input[id*="card_num" i], input[id*="card-num" i], input[name*="cvc" i], input[name*="cvv" i], input[id*="cvc" i], input[id*="cvv" i]';
  const inSight = (el) => {
    const r = el.getBoundingClientRect(), s = getComputedStyle(el);
    return r.width > 20 && r.height > 12 && s.visibility !== 'hidden' && s.display !== 'none';
  };
  const service = (el) => {
    if (!el || el.tagName !== 'IFRAME') return false;
    try { return SERVICE.test(new URL(el.src, location.href).hostname); } catch (e) { return false; }
  };
  const up = (el) => {
    for (let n = el; n; ) {
      const c = n.closest && n.closest(CONTROL);
      if (c) return c;
      const root = n.getRootNode();
      n = root && root.host;
    }
    return null;
  };
  const named = (el) => {
    const parts = [];
    const add = (v) => { v = String(v || '').replace(/\s+/g, ' ').trim(); if (v && !parts.includes(v)) parts.push(v); };
    if (el.tagName.includes('-')) add(el.tagName.toLowerCase());
    if (el.tagName === 'INPUT') { if (PRESSED.includes(el.type)) add(el.value || el.alt || el.type); }
    else add(el.innerText || el.textContent);
    add(el.getAttribute('aria-label'));
    for (const id of (el.getAttribute('aria-labelledby') || '').split(/\s+/)) { const l = id && el.ownerDocument.getElementById(id); if (l) add(l.innerText || l.textContent); }
    add(el.getAttribute('title'));
    for (const img of el.querySelectorAll('img[alt], svg[aria-label], svg title')) add(img.alt || img.getAttribute('aria-label') || img.textContent);
    return parts.join(' ').slice(0, 300);
  };
  // What lies under el when it is no control itself is only told when it is short: a whole product card is not one button.
  const label = (el) => {
    const c = up(el);
    if (c) return named(c);
    const t = named(el);
    return t.length <= 80 ? t : '';
  };
  const targets = [];
  const target = (el) => { if (el && !targets.includes(el)) targets.push(el); };
  if (!all) target(element);
  if (point) target(document.elementFromPoint(x, y));
  for (const el of targets.slice()) { const c = up(el); if (c && c.tagName === 'LABEL') target(c.control); }
  if (enter) {
    const form = element.form || (element.closest && element.closest('form'));
    const presses = element.tagName === 'BUTTON' || element.tagName === 'A' || (element.tagName === 'INPUT' && PRESSED.includes(element.type));
    if (form && !presses) target(Array.from(form.elements).find((e) => (e.tagName === 'BUTTON' && e.type === 'submit') || (e.tagName === 'INPUT' && ['submit', 'image'].includes(e.type))));
  }
  const labels = targets.map(label).filter(Boolean);
  const docs = doc === document ? [document] : [document, doc];
  const frames = docs.flatMap((d) => Array.from(d.querySelectorAll('iframe'))).filter((f) => service(f) && inSight(f));
  const card = frames.length > 0 || docs.some((d) => Array.from(d.querySelectorAll(CARD)).some(inSight));
  // Enter in a field sends its form also where no button says so.
  if (enter && card && !labels.length) labels.push('submit');
  const buttons = all ? Array.from(document.querySelectorAll('button, a, input[type="submit"], input[type="button"], input[type="image"], [role="button"]')).slice(0, 2000).map(named).filter(Boolean).map((t) => t.slice(0, 120)) : [];
  const MONEY = /(?:(?:US|CA|AU|NZ|HK|NT|S|R)?[$€£¥￥₩₹₽₫฿₺₴₪]|\b(?:USD|EUR|GBP|JPY|CNY|RMB|KRW|INR|CHF|CAD|AUD|SEK|NOK|DKK|PLN|BRL|MXN|SGD|HKD|TWD)\b)\s?\d[\d.,'\u00a0 ]*\d|(?:[$€£¥￥₩₹₽]\s?\d)|\d[\d.,'\u00a0 ]*\s?(?:[€£₽₩円元원]|zł|kr\b|\b(?:USD|EUR|GBP|JPY|CNY|KRW|CHF|SEK|NOK|DKK|PLN)\b)/;
  const money = (t) => { const m = MONEY.exec(t); return m ? m[0].trim().slice(0, 40) : ''; };
  let amount = labels.map(money).find(Boolean) || '';
  if (!amount) {
    const lines = (document.body ? document.body.innerText || '' : '').slice(0, 200000).split('\n').map((l) => l.trim()).filter(Boolean);
    const TOTAL = /\b(grand total|order total|total|amount due|to pay|you pay|summe|gesamt|importe|totale|montant)\b|合计|合計|总计|總計|总额|應付|应付|实付|お支払い|총|итого/i;
    for (let i = 0; i < lines.length; i++) {
      if (lines[i].length > 200 || !TOTAL.test(lines[i]) || /\bsub-?total\b|小计|小計/i.test(lines[i])) continue;
      amount = money(lines[i]) || money(lines[i + 1] || '') || amount;
    }
  }
  return { ok: true, url: location.href, labels, buttons, card, service: targets.some((t) => service(t) || service(up(t))), outside: frames.length > 0, amount };
})()`, point, x, y, enter, all, resolveExpr)
}
