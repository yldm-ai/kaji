package browserauto

import "testing"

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
