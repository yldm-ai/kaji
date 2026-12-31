package state

import "github.com/yldm-ai/kaji/packages/client"

// AskedClient is Client for a button or a form of a view: without a connection it says so, as nothing else would answer the press (UI goroutine). What runs by itself uses Client.
func (s *AppState) AskedClient() *client.Client { return s.askedClient() }
