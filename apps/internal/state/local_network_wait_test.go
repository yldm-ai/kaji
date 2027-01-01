//go:build !js && !ios && !android

package state

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// A phone away from home gets no answer about the local network, which its computer also has an address in. It connects over the other address, after the start of the app too.
func TestAnUnansweredLocalNetworkHoldsUpNoOtherWay(t *testing.T) {
	d, _ := startPairingDaemon(t)
	phone, app := startPairingPhone(t)
	answers := make(chan func(core.PermissionStatus), 4)
	phone.localNetwork.ask = func(answer func(core.PermissionStatus)) { answers <- answer }
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	offer, err := relay.DecodePairingURL(inv.Link)
	if err != nil {
		t.Fatal(err)
	}
	offer.DirectURL, offer.Addresses = "ws://10.255.255.1:6767/ws", "10.255.255.1:6767 "+d.Addr()
	link, err := relay.EncodePairingURL(offer)
	if err != nil {
		t.Fatal(err)
	}
	app.Post(func() {
		if err := phone.AddHostFromPairing(link, "Mac Studio"); err != nil {
			t.Error(err)
		}
	})
	app.WaitUntil(5*time.Second, func() bool { return phone.ConnStatus.GetUntracked() == "connected" })
	gen := phone.ConnGen.GetUntracked()
	phone.noteAddresses(phone.Hosts.GetUntracked()[0], offer.Addresses)
	app.Post(phone.Reconnect)
	app.WaitUntil(5*time.Second, func() bool {
		return phone.ConnGen.GetUntracked() > gen && phone.ConnStatus.GetUntracked() == "connected"
	})
}

func TestConnectionsShareOneQuestionAboutTheLocalNetwork(t *testing.T) {
	phone, _ := startPairingPhone(t)
	answers := make(chan func(core.PermissionStatus), 4)
	phone.localNetwork.ask = func(answer func(core.PermissionStatus)) { answers <- answer }
	allowed := func(wait time.Duration) bool { return phone.localNetworkAllowed(context.Background(), wait) }
	for range 2 {
		if !allowed(time.Millisecond) {
			t.Fatal("no answer counts as a refusal")
		}
	}
	deny := <-answers
	if len(answers) != 0 {
		t.Fatal("asked again while the first question is open")
	}
	got := make(chan bool, 1)
	go func() { got <- allowed(10 * time.Second) }()
	deny(core.PermissionDenied)
	// The waiter may also have come after the answer, and asks anew then.
	select {
	case ok := <-got:
		if ok {
			t.Error("a refusal counts as access")
		}
	case again := <-answers:
		again(core.PermissionDenied)
		if <-got {
			t.Error("a refusal counts as access")
		}
	}
	go func() { got <- allowed(10 * time.Second) }()
	(<-answers)(core.PermissionGranted)
	if !<-got || !allowed(0) || len(answers) != 0 {
		t.Error("access that was given is asked for again")
	}
}
