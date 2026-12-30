//go:build !js

package server

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/yldm-ai/kaji/packages/daemon/media/picturemaker"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pictureSecret is the sealed key of the service for pictures, as a pictureKey.
const pictureSecret = "pictures.key"

// pictureKeyName stands in outputs in the place of the key.
const pictureKeyName = "PICTURE_SERVICE_KEY"

// pictureKey is a key with the server it may go to.
type pictureKey struct {
	Server string `json:"server"`
	Key    string `json:"key"`
}

// takePictureKey leaves cfg as it may be written to config.yaml and shown, and returns the key a client sent with it.
func takePictureKey(cfg *protocol.PictureService) (string, error) {
	clean, err := cfg.Clean()
	if err != nil {
		return "", err
	}
	key := clean.Key
	if key != "" && clean.URL == "" {
		return "", errors.New("name the service for pictures along with its key")
	}
	clean.Key, clean.KeySet = "", false
	*cfg = clean
	return key, nil
}

// keepPictureKey keeps given for the server of cfg, "" to go on with the key there is. A key for another server is dropped.
func (d *Daemon) keepPictureKey(cfg protocol.PictureService, given string) error {
	if given != "" {
		sealed, err := json.Marshal(pictureKey{Server: cfg.Server(), Key: given})
		if err == nil {
			err = d.secrets.SetInternal(pictureSecret, string(sealed))
		}
		if err != nil {
			return fmt.Errorf("keep the key of the service for pictures: %w", err)
		}
	}
	key, err := d.pictureKey(cfg)
	if err != nil {
		return err
	}
	d.secrets.Mask(pictureKeyName, key)
	if key == "" {
		return d.secrets.DeleteInternal(pictureSecret)
	}
	return nil
}

// pictureKey is the key kept for the server of cfg, empty when there is none.
func (d *Daemon) pictureKey(cfg protocol.PictureService) (string, error) {
	raw, ok, err := d.secrets.GetInternal(pictureSecret)
	if err != nil {
		return "", fmt.Errorf("read the key of the service for pictures: %w", err)
	}
	var kept pictureKey
	if !ok || json.Unmarshal([]byte(raw), &kept) != nil || kept.Server == "" || kept.Server != cfg.Server() {
		return "", nil
	}
	return kept.Key, nil
}

// pictureService is what make_picture asks, with its key.
func (d *Daemon) pictureService() (picturemaker.Service, error) {
	cfg := d.cfgMgr.Config().Pictures
	if !cfg.Ready() {
		return picturemaker.Service{}, errors.New("the user has set up no service for pictures")
	}
	key, err := d.pictureKey(cfg)
	return picturemaker.Service{URL: cfg.URL, Model: cfg.Model, Key: key}, err
}
