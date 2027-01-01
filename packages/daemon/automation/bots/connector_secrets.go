//go:build !js

package bots

import (
	"github.com/yldm-ai/kaji/packages/daemon/system/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// connectorSecret is the name under which the secret of a connector is sealed.
func connectorSecret(id string) string { return "bot-connectors/" + id }

func (s *Service) maskConnectorSecret(id, secret string) {
	if s.vault != nil && secret != "" {
		s.vault.Mask("BOT_CONNECTOR_"+id, secret)
	}
}

// saveConnector saves a connector and, unless it is empty, its secret.
func (s *Service) saveConnector(conn protocol.BotConnector, secret string) (protocol.BotConnector, error) {
	raw := secret
	if secret != "" {
		var err error
		if secret, err = s.vault.Seal(connectorSecret(conn.ID), secret); err != nil {
			return conn, err
		}
	}
	saved, err := s.deps.Store.SaveBotConnector(conn, secret)
	if err == nil && raw != "" {
		s.maskConnectorSecret(saved.ID, raw)
	}
	return saved, err
}

// connector returns a connector with its secret. It returns the connector as well when only the secret cannot be read.
func (s *Service) connector(id string) (conn protocol.BotConnector, secret string, ok bool, err error) {
	conn, secret, ok, err = s.deps.Store.GetBotConnector(id)
	// One that sealConnectors could not seal still works.
	if err == nil && secrets.IsSealed(secret) {
		secret, err = s.vault.Open(connectorSecret(id), secret)
	}
	if err == nil && ok && secret != "" {
		s.maskConnectorSecret(id, secret)
	}
	return conn, secret, ok, err
}

// sealConnectors seals the secrets that earlier versions saved as they are, and registers all connector secrets with the redactor.
func (s *Service) sealConnectors() error {
	return s.deps.Store.ChangeBotConnectorSecrets(func(id, secret string) (string, error) {
		if secrets.IsSealed(secret) {
			if raw, err := s.vault.Open(connectorSecret(id), secret); err == nil && raw != "" {
				s.maskConnectorSecret(id, raw)
			}
			return secret, nil
		}
		if secret != "" {
			s.maskConnectorSecret(id, secret)
		}
		return s.vault.Seal(connectorSecret(id), secret)
	})
}
