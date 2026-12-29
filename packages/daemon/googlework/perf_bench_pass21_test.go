//go:build !js

package googlework

import (
	"testing"
	"time"

	"golang.org/x/oauth2"
)

type memAccountStore struct {
	vals map[string]string
}

func (m *memAccountStore) Get(k string) (string, bool, error) {
	v, ok := m.vals[k]
	return v, ok, nil
}

func (m *memAccountStore) Set(k, v string) error {
	m.vals[k] = v
	return nil
}

func (m *memAccountStore) Delete(k string) error {
	delete(m.vals, k)
	return nil
}

func BenchmarkGoogleWork_AccountSaveLoad(b *testing.B) {
	st := &memAccountStore{vals: map[string]string{}}
	acct := Account{
		Client: Client{
			ID:     "1234567890-abcdef.apps.googleusercontent.com",
			Secret: "GOCSPX-example-secret-value",
		},
		Access: Access{Mail: true, Files: true},
		Email:  "author@example.org",
		Token: oauth2.Token{
			AccessToken:  "ya29.bench-access-token-value",
			TokenType:    "Bearer",
			RefreshToken: "1//0g-bench-refresh-token-value",
			Expiry:       time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC),
		},
	}
	if err := acct.Save(st); err != nil {
		b.Fatal(err)
	}

	b.Run("Save", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := acct.Save(st); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Load", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			got, err := Load(st)
			if err != nil || got.Email != acct.Email {
				b.Fatalf("Load = %+v, %v", got, err)
			}
		}
	})
}
