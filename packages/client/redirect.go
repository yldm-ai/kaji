package client

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SameServerOnly is a CheckRedirect for requests with a password or a token. It follows a server on its own address, also from http to https, and to no other one.
func SameServerOnly(req *http.Request, via []*http.Request) error {
	if !protocol.SameServer(via[0].URL, req.URL) {
		return fmt.Errorf("the server redirects to another address, %s; save that one if it is right", req.URL.Host)
	}
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	return nil
}
