//go:build !js

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/release/phoneui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func publishPhoneUI(t *testing.T, d *Daemon, app string) protocol.PhoneUI {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"index.html": "<head></head>", "nsgo.json": `{"version":"1","wasm":"app.wasm"}`, "app.wasm.gzip": app} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ui, err := d.phoneUI.Publish(dir)
	if err != nil {
		t.Fatal(err)
	}
	return ui
}

// TestPhonesGetTheInterfaceOfTheControlComputer pairs a phone with a host that has none of its own.
func TestPhonesGetTheInterfaceOfTheControlComputer(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	control, host, _ := newControlledHosts(t, ctx)
	phone := host.phone(t, ctx, protocol.PresetOperator)
	if ui, err := phone.PhoneUI(ctx); err != nil || ui.Revision != "" {
		t.Fatalf("before anything is published: %+v, %v", ui, err)
	}

	want := publishPhoneUI(t, control.Daemon, "the app")
	if err := control.phoneUI.SetPhones(protocol.PhoneUIOn); err != nil {
		t.Fatal(err)
	}
	ui, err := phone.PhoneUI(ctx)
	if err != nil || ui.Revision != want.Revision || !ui.On {
		t.Fatalf("the phone of the host gets %+v, %v", ui, err)
	}
	for _, f := range ui.Files {
		var got bytes.Buffer
		if err := phone.ReadPhoneUIFile(ctx, f, &got); err != nil || int64(got.Len()) != f.Size {
			t.Errorf("%s has %d of %d bytes: %v", f.Path, got.Len(), f.Size, err)
		}
	}

	// What the host publishes itself comes first, and it can keep its phones out of all this.
	own := publishPhoneUI(t, host.Daemon, "its own")
	if ui, err := phone.PhoneUI(ctx); err != nil || ui.Revision != own.Revision {
		t.Errorf("with one of its own the phone gets %+v, %v", ui, err)
	}
	if err := host.phoneUI.SetPhones(protocol.PhoneUIOff); err != nil {
		t.Fatal(err)
	}
	if ui, err := phone.PhoneUI(ctx); err != nil || ui.Revision != "" {
		t.Errorf("while it is off at the host the phone gets %+v, %v", ui, err)
	}

	// Without the control computer nobody says what there is, and the phone keeps what it has.
	if err := phoneui.New(host.cfgMgr.HomeDir()).Withdraw(); err != nil {
		t.Fatal(err)
	}
	if err := host.phoneUI.SetPhones(""); err != nil {
		t.Fatal(err)
	}
	control.Close()
	waitFor(t, 30*time.Second, "the link to end", func() bool { _, _, err := host.controlLink(); return err != nil })
	if ui, err := phone.PhoneUI(ctx); err == nil {
		t.Errorf("without the control computer the phone is told %+v", ui)
	}
}

// TestPhonesOfAHostHearWhatTheyGetNow switches a host that passes on what the control computer hands out, while a phone is connected to it.
func TestPhonesOfAHostHearWhatTheyGetNow(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	control, host, _ := newControlledHosts(t, ctx)
	inv, err := host.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	heard := make(chan protocol.PhoneUI, 16)
	dialTestClient(t, ctx, client.Options{URL: host.WSURL(), ClientType: protocol.ClientMobile, AuthToken: inv.Offer.AuthToken}, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
		var ui protocol.PhoneUI
		if sm.Type == protocol.MsgPhoneUIChanged && json.Unmarshal(sm.Data, &ui) == nil {
			heard <- ui
		}
	}})
	hears := func(when, revision string, on bool) {
		t.Helper()
		select {
		case ui := <-heard:
			if ui.Revision != revision || ui.On != on {
				t.Fatalf("%s the phone hears of %q (on: %v), want %q (on: %v)", when, ui.Revision, ui.On, revision, on)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%s the phone hears nothing", when)
		}
	}
	set := func(h *placedHost, phones string) {
		t.Helper()
		if err := h.phoneUI.SetPhones(phones); err != nil {
			t.Fatal(err)
		}
	}

	set(control, protocol.PhoneUIOn)
	hears("turned on with nothing published,", "", false)
	shared := publishPhoneUI(t, control.Daemon, "the app").Revision
	hears("published at the control computer,", shared, true)

	set(host, protocol.PhoneUIOff)
	hears("turned off at the host,", "", false)
	set(host, "")
	hears("no longer turned off at the host,", shared, true)

	own := publishPhoneUI(t, host.Daemon, "its own").Revision
	hears("with one of its own,", own, false)
	if err := host.phoneUI.Withdraw(); err != nil {
		t.Fatal(err)
	}
	hears("after the host withdrew its own,", shared, true)
}
