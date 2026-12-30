//go:build !js

package server

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	"github.com/yldm-ai/kaji/packages/daemon/media/speech"
)

// speechKeySecret is the sealed key of the speech service, a speech.Key.
const speechKeySecret = "speech.key"

// setSpeechKey keeps key for the servers of the speech service as they are set now; an empty one removes it.
func (d *Daemon) setSpeechKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		if err := d.secrets.DeleteInternal(speechKeySecret); err != nil {
			return err
		}
		return d.useSpeechKey()
	}
	if strings.ContainsFunc(key, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return errors.New("a key has no spaces")
	}
	raw, err := json.Marshal(speech.Key{Value: key, Servers: d.speech.Servers()})
	if err != nil {
		return err
	}
	if err := d.secrets.SetInternal(speechKeySecret, string(raw)); err != nil {
		return err
	}
	return d.useSpeechKey()
}

// useSpeechKey puts the kept key to use, and hides it in every output.
func (d *Daemon) useSpeechKey() error {
	raw, ok, err := d.secrets.GetInternal(speechKeySecret)
	if err != nil {
		return err
	}
	if !ok {
		d.speech.UseKey(nil)
		d.secrets.Mask("SPEECH_KEY", "")
		return nil
	}
	var key speech.Key
	if err := json.Unmarshal([]byte(raw), &key); err != nil {
		return err
	}
	d.speech.UseKey(&key)
	d.secrets.Mask("SPEECH_KEY", key.Value)
	return nil
}
