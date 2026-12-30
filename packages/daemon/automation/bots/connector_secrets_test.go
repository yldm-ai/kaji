//go:build !js

package bots

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/daemon/system/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestConnectorSecretsOfEarlierVersions starts the bots on a database whose connectors have their secrets as they are: they are sealed, nothing of them stays in a file, and deliveries and chats go on with them.
func TestConnectorSecretsOfEarlierVersions(t *testing.T) {
	const key, token = "webhook-key-0123456789abcdef", "123456:telegram-token-0123456789"
	home := t.TempDir()
	open := func(keyHome string) (*Service, *store.Store) {
		t.Helper()
		st, err := store.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		return NewService(Deps{HomeDir: keyHome, Store: st, Config: func() protocol.DaemonConfig { return protocol.DaemonConfig{} }}), st
	}
	s, st := open(home)
	if _, err := st.SaveBot(protocol.Bot{ID: "luna", Handle: "luna", Name: "Luna"}); err != nil {
		t.Fatal(err)
	}
	for secret, conn := range map[string]protocol.BotConnector{
		key:   {ID: "hook", BotID: "luna", Kind: protocol.BotConnectorWebhook, Enabled: true, SigningEnabled: true},
		token: {ID: "chat", BotID: "luna", Kind: protocol.BotConnectorTelegram},
	} {
		if _, err := st.SaveBotConnector(conn, secret); err != nil {
			t.Fatal(err)
		}
	}

	var sealed [2]string
	for round := range 2 {
		s.Start()
		for i, id := range []string{"hook", "chat"} {
			_, now, _, err := st.GetBotConnector(id)
			if err != nil || !secrets.IsSealed(now) || round == 1 && now != sealed[i] {
				t.Errorf("round %d: %s is saved as %q, %v", round, id, now, err)
			}
			sealed[i] = now
		}
		body := []byte("hello")
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write(body)
		if _, err := s.VerifyConnectorDelivery("luna", "hook", http.Header{"X-Kaji-Signature-256": {"sha256=" + hex.EncodeToString(mac.Sum(nil))}}, body); err != nil {
			t.Errorf("round %d: delivery: %v", round, err)
		}
		if _, got, ok, err := s.connector("chat"); err != nil || !ok || got != token {
			t.Errorf("round %d: token = %q, %v, %v", round, got, ok, err)
		}
		files, _ := filepath.Glob(filepath.Join(home, "kaji.db*"))
		if len(files) == 0 {
			t.Error("no database files")
		}
		for _, file := range files {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(raw, []byte(key)) || bytes.Contains(raw, []byte(token)) {
				t.Errorf("round %d: %s still has a secret", round, filepath.Base(file))
			}
		}
		s.Close()
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		s, st = open(home)
	}
	_ = st.Close()

	// With another key, an edit that brings no secret must not replace the one that cannot be read.
	s, st = open(t.TempDir())
	defer st.Close()
	edit := protocol.BotConnector{ID: "hook", BotID: "luna", Kind: protocol.BotConnectorWebhook, Enabled: true}
	if _, err := s.UpsertConnector(edit); !errors.Is(err, secrets.ErrUnreadable) {
		t.Errorf("edit = %v, want ErrUnreadable", err)
	}
	if _, now, _, _ := st.GetBotConnector("hook"); now != sealed[0] {
		t.Error("the edit replaced the secret")
	}
	edit.SigningSecret = "another-key"
	if _, err := s.UpsertConnector(edit); err != nil {
		t.Error(err)
	}
	if _, got, _, err := s.connector("hook"); err != nil || got != "another-key" {
		t.Errorf("new secret = %q, %v", got, err)
	}
}
