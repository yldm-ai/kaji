package store

import (
	"fmt"
	"testing"
	"time"
)

// The daemon opens a second connection for the secrets of its settings, and so does the CLI.
func TestTransactionsWaitForAnotherConnection(t *testing.T) {
	home := t.TempDir()
	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	secrets, err := OpenSecrets(home)
	if err != nil {
		t.Fatal(err)
	}
	defer secrets.Close()

	stop, done := make(chan struct{}), make(chan error, 1)
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			if _, err := secrets.UpsertSecret(SecretRow{Scope: "test", ScopeID: "1", Name: fmt.Sprint("n", i%8), Nonce: []byte{0}, Ciphertext: []byte{byte(i)}}); err != nil {
				done <- err
				return
			}
		}
	}()
	start := time.Now()
	for i := range 300 {
		if err := s.SetCloudRate("node", "account", start.Add(time.Duration(i)*time.Second), float64(i+1)); err != nil {
			t.Errorf("change %d: %v", i, err)
			break
		}
	}
	close(stop)
	if err := <-done; err != nil {
		t.Error(err)
	}
}
