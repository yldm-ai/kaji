package store

import (
	"testing"
	"time"
)

// The daemon opens a second connection for the secrets of its settings, and so does the CLI, for a few writes each. This one must not write in a loop: SQLite keeps no queue for the lock, so a connection that writes without a pause can keep the other one waiting until it gives up.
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

	other, err := secrets.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Rollback()
	if _, err := other.Exec(`INSERT INTO secrets(id, scope, scope_id, name, nonce, ciphertext, created_at, updated_at) VALUES ('sec-1', 'test', '1', 'n', x'00', x'00', 0, 0)`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.SetCloudRate("node", "account", time.Now(), 1) }()
	select {
	case err := <-done:
		t.Fatalf("the change did not wait for the other connection: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := other.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("the change failed after the other connection was done: %v", err)
	}
}
