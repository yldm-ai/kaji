//go:build !js

package git

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestFailedCloneNamesTheAddressWithoutItsLogin(t *testing.T) {
	err := NewService().CloneMoveRemote(context.Background(), "http://someone:word@127.0.0.1:1/a/b.git", filepath.Join(t.TempDir(), "b"))
	if err == nil {
		t.Fatal("the clone went through")
	}
	if strings.Contains(err.Error(), "word") || !strings.Contains(err.Error(), "127.0.0.1:1/a/b.git") {
		t.Fatalf("error = %v", err)
	}
}
