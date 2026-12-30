package browserauto

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPaymentOf(t *testing.T) {
	const shop, checkout, local = "https://shop.example/item/1", "https://shop.example/checkout/review", "http://localhost:3000/checkout"
	for _, c := range []struct {
		name, url string
		facts     PaymentFacts
		script    bool
		pays      bool
	}{
		{"pay with an amount", shop, PaymentFacts{Labels: []string{"Pay $20.00"}}, false, true},
		{"place order", shop, PaymentFacts{Labels: []string{"Place your order"}}, false, true},
		{"buy now", shop, PaymentFacts{Labels: []string{"Buy  now"}}, false, true},
		{"chinese", shop, PaymentFacts{Labels: []string{"提交订单"}}, false, true},
		{"japanese", shop, PaymentFacts{Labels: []string{"注文を確定する"}}, false, true},
		{"german", shop, PaymentFacts{Labels: []string{"Zahlungspflichtig bestellen"}}, false, true},
		{"wallet element", shop, PaymentFacts{Labels: []string{"apple-pay-button"}}, false, true},
		{"what lies under the element", shop, PaymentFacts{Labels: []string{"", "Pay now"}}, false, true},
		{"an amount and where to read more", shop, PaymentFacts{Labels: []string{"Pay $20.00, see details"}}, false, true},
		{"an amount with its currency", shop, PaymentFacts{Labels: []string{"Pay USD 20 (receipt by mail)"}}, false, true},
		{"an order and its policy", shop, PaymentFacts{Labels: []string{"Place your order. See our privacy policy"}}, false, true},
		{"a subscription and how to end it", shop, PaymentFacts{Labels: []string{"Subscribe and pay. Cancel anytime in settings"}}, false, true},
		{"the saved method", shop, PaymentFacts{Labels: []string{"Pay with saved payment method"}}, false, true},
		{"an order in chinese with its history", shop, PaymentFacts{Labels: []string{"立即支付 可在支付记录中查看"}}, false, true},
		{"service frame", shop, PaymentFacts{Service: true, Outside: true, Card: true}, false, true},
		{"confirm at the checkout", checkout, PaymentFacts{Labels: []string{"Confirm"}}, false, true},
		{"confirm on a service's own page", "https://checkout.stripe.com/c/1", PaymentFacts{Labels: []string{"Subscribe"}}, false, true},
		{"continue beside a card", shop, PaymentFacts{Labels: []string{"Continue"}, Card: true}, false, true},
		{"script at the checkout", checkout, PaymentFacts{}, true, true},
		{"script beside a buy button", shop, PaymentFacts{Buttons: []string{"Reviews", "Buy now"}}, true, true},
		{"live service on an own server", local, PaymentFacts{Labels: []string{"Pay"}, Card: true, Outside: true}, false, true},

		{"add to cart", shop, PaymentFacts{Labels: []string{"Add to cart"}}, false, false},
		{"to the checkout", shop, PaymentFacts{Labels: []string{"Proceed to checkout"}}, false, false},
		{"continue to shipping", checkout, PaymentFacts{Labels: []string{"Continue to shipping"}}, false, false},
		{"payment methods", shop, PaymentFacts{Labels: []string{"Pay options"}}, false, false},
		{"methods of paying", shop, PaymentFacts{Labels: []string{"Payment methods", "How to pay: help", "Pay settings"}}, false, false},
		{"payment record in chinese", shop, PaymentFacts{Labels: []string{"支付记录"}}, false, false},
		{"purchase history", shop, PaymentFacts{Labels: []string{"Purchase history"}}, false, false},
		{"payment method in chinese", shop, PaymentFacts{Labels: []string{"支付方式"}}, false, false},
		{"display is no pay", shop, PaymentFacts{Labels: []string{"Display settings", "Payload"}}, false, false},
		{"sign in", "https://example.com/login", PaymentFacts{Labels: []string{"Continue"}}, false, false},
		{"newsletter", shop, PaymentFacts{Labels: []string{"Subscribe"}}, false, false},
		{"a card field alone", shop, PaymentFacts{Labels: []string{"Card help"}, Card: true}, false, false},
		{"own server", local, PaymentFacts{Labels: []string{"Pay $20"}, Card: true}, false, false},
		{"own server by address", "http://127.0.0.1:5173/pay", PaymentFacts{Labels: []string{"Pay"}}, false, false},
		{"script on an ordinary page", shop, PaymentFacts{Buttons: []string{"Add to cart"}}, true, false},
	} {
		if p, pays := PaymentOf(c.url, c.facts, c.script); pays != c.pays {
			t.Errorf("%s: pays = %v (%+v), want %v", c.name, pays, p, c.pays)
		}
	}
	p, _ := PaymentOf(checkout, PaymentFacts{Labels: []string{"Place\n order"}, Amount: " $42.10 "}, false)
	if p != (Payment{Host: "shop.example", Label: "Place order", Amount: "$42.10"}) {
		t.Fatalf("payment = %+v", p)
	}
}

func TestPass21ScriptBuildersParity(t *testing.T) {
	if s := ActionabilityScript("el()", true, 5000); !strings.Contains(s, "performance.now() + 5000;") || !strings.Contains(s, "requiresEditable = true;") || !strings.Contains(s, "const el = el();") {
		t.Fatalf("ActionabilityScript unexpected output: %s", s)
	}
	if s := SyntheticClickScript("el()", 12.5, 34.25, "right", true, []string{"Alt", "Shift"}); !strings.Contains(s, "const x = 12.5, y = 34.25;") || !strings.Contains(s, "button: 2, altKey: true, ctrlKey: false, metaKey: false, shiftKey: true") || !strings.Contains(s, "buttons: 2") || !strings.Contains(s, "if (true)") {
		t.Fatalf("SyntheticClickScript unexpected output: %s", s)
	}
	if s := HoverScript("el()", 5, 6.5); !strings.Contains(s, "const x = 5, y = 6.5;") {
		t.Fatalf("HoverScript unexpected output: %s", s)
	}
	if s := DragScript("src()", "dst()", 1, 2, 3, 4); !strings.Contains(s, "const source = src(), target = dst();") || !strings.Contains(s, "const sx = 1, sy = 2, tx = 3, ty = 4;") {
		t.Fatalf("DragScript unexpected output: %s", s)
	}
	if s := ScrollScript("", 10, -20); s != "(() => { const s = document.scrollingElement || document.documentElement; s.scrollBy(10, -20); return { ok: true }; })()" {
		t.Fatalf("ScrollScript page unexpected: %s", s)
	}
	if s := ScrollScript("el()", 10, -20); !strings.Contains(s, "deltaX: 10, deltaY: -20") || !strings.Contains(s, "area.scrollBy(10, -20);") {
		t.Fatalf("ScrollScript elem unexpected: %s", s)
	}
	if s := UploadScript("el()", []protocol.BrowserUploadFile{{Name: "a.txt", MimeType: "text/plain", DataBase64: "YQ=="}}); !strings.Contains(s, `const files = [{"name":"a.txt","type":"text/plain","data":"YQ=="}];`) {
		t.Fatalf("UploadScript unexpected: %s", s)
	}
	if s := EvaluateScript("() => 1", ""); !strings.Contains(s, "__kajiHasRef = false;") || !strings.Contains(s, "__kajiElement = undefined;") {
		t.Fatalf("EvaluateScript unexpected: %s", s)
	}
	if s := LogsScript(50); !strings.Contains(s, "slice(-50)") {
		t.Fatalf("LogsScript unexpected: %s", s)
	}
	if s := ScrollToScript(0, 120.5); s != "(() => { window.scrollTo({ left: 0, top: 120.5, behavior: 'instant' }); return window.scrollY; })()" {
		t.Fatalf("ScrollToScript unexpected: %s", s)
	}
	if s := ReadScript("el()", true); !strings.Contains(s, "const wanted = el();") || !strings.Contains(s, "if (true &&") || !strings.Contains(s, "const whole = true;") {
		t.Fatalf("ReadScript unexpected: %s", s)
	}
}
