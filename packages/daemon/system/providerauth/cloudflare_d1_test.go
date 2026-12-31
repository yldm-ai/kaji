//go:build !js

package providerauth

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCloudflareQueryD1TellsWhatEveryStatementDid(t *testing.T) {
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/query"):
			_, _ = io.WriteString(w, answer)
		case r.URL.Path == "/accounts":
			_, _ = io.WriteString(w, `{"success":true,"result":[{"id":"acct-1","name":"First"}]}`)
		case r.URL.Path == "/user":
			_, _ = io.WriteString(w, `{"success":true,"result":{"email":"owner@example.com"}}`)
		default:
			_, _ = io.WriteString(w, `{"success":true,"result":[]}`)
		}
	}))
	defer srv.Close()
	svc := New(Options{Store: newMemStore(), HTTPClient: srv.Client(), Endpoints: map[string]ProviderEndpoints{
		protocol.ProviderAuthCloudflare: {AuthURL: srv.URL + "/auth", TokenURL: srv.URL + "/token", APIURL: srv.URL},
	}})
	if _, err := svc.SaveToken(t.Context(), protocol.ProviderAuthSaveTokenRequest{Provider: protocol.ProviderAuthCloudflare, Token: "cf-live-tok"}); err != nil {
		t.Fatal(err)
	}

	// Cloudflare runs statements joined with semicolons as a batch, and answers with a result for each.
	answer = `{"success":true,"result":[{"success":true,"results":[],"meta":{"changes":3}},{"success":true,"results":[{"left":7}]}]}`
	res, err := svc.CloudflareQueryD1(t.Context(), "", "db-1", "DELETE FROM t WHERE old; SELECT count(*) AS left FROM t")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Success || len(res.More) != 1 || len(res.More[0].Rows) != 1 || res.More[0].Rows[0]["left"] != 7.0 {
		t.Errorf("two statements: %+v, want the rows of the second too", res)
	}

	answer = `{"success":false,"result":[],"errors":[{"code":7500,"message":"no such table: t"}]}`
	if res, err := svc.CloudflareQueryD1(t.Context(), "", "db-1", "SELECT * FROM t"); err == nil || !strings.Contains(err.Error(), "no such table: t") {
		t.Errorf("a query that failed: %+v, %v; want what Cloudflare said", res, err)
	}

	answer = `{"success":true,"result":[{"success":true,"results":[]},{"success":false,"results":[]}]}`
	if res, err := svc.CloudflareQueryD1(t.Context(), "", "db-1", "SELECT 1; SELECT * FROM t"); err != nil || res.Success {
		t.Errorf("a second statement that failed: %+v, %v; want no success", res, err)
	}
}
