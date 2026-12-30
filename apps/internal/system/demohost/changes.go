package demohost

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	loginOld = `	if time.Now().After(s.ExpiresAt) {
		return nil, ErrSignedOut
	}
	return s, nil`
	loginNew = `	if time.Now().After(s.ExpiresAt) {
		return nil, ErrSignedOut
	}
	s.ExpiresAt = time.Now().Add(idle)
	return s, nil`

	// loginHead is session.go above the lines of loginPatch.
	loginHead = `package calendar

import (
	"errors"
	"time"
)

var ErrSignedOut = errors.New("signed out")

type Sessions struct{ byID map[string]*Session }

type Session struct {
	ID, User  string
`
	loginPatch = `@@ -14,10 +14,14 @@ type Session struct {
 	ExpiresAt time.Time
 }
 
+// idle is how long a session lasts without a request.
+const idle = time.Hour
+
 func (m *Sessions) Use(id string) (*Session, error) {
 	s := m.byID[id]
 	if time.Now().After(s.ExpiresAt) {
 		return nil, ErrSignedOut
 	}
+	s.ExpiresAt = time.Now().Add(idle)
 	return s, nil
 }
`
	testPatch = `@@ -0,0 +1,15 @@
+package calendar
+
+import "testing"
+
+func TestUseRenewsTheSession(t *testing.T) {
+	m := newSessions()
+	s := m.Open("ada")
+	before := s.ExpiresAt
+	if _, err := m.Use(s.ID); err != nil {
+		t.Fatal(err)
+	}
+	if !s.ExpiresAt.After(before) {
+		t.Fatal("the session was not renewed")
+	}
+}
`
)

var demoChanges = sync.OnceValue(func() []protocol.CheckoutDiffFile {
	files := []protocol.CheckoutDiffFile{
		{Path: "session.go", Status: "modified", Patch: loginPatch, OldContent: loginHead, NewContent: loginHead},
		{Path: "session_test.go", Status: "added", Patch: testPatch},
	}
	for i := range files {
		f := &files[i]
		var oldB, newB strings.Builder
		oldB.Grow(len(f.OldContent) + len(f.Patch))
		newB.Grow(len(f.NewContent) + len(f.Patch))
		oldB.WriteString(f.OldContent)
		newB.WriteString(f.NewContent)
		for line := range strings.Lines(f.Patch) {
			switch line[0] {
			case '+':
				f.Additions++
				newB.WriteString(line[1:])
			case '-':
				f.Deletions++
				oldB.WriteString(line[1:])
			case ' ':
				oldB.WriteString(line[1:])
				newB.WriteString(line[1:])
			}
		}
		f.OldContent = oldB.String()
		f.NewContent = newB.String()
	}
	return files
})

// changes are what the session that fixes the login has changed so far.
func changes() []protocol.CheckoutDiffFile {
	return slices.Clone(demoChanges())
}

func checkout(cwd, branch string) protocol.CheckoutStatus {
	st := protocol.CheckoutStatus{Cwd: cwd, IsGitRepo: true, Branch: branch, BaseBranch: "main", UpdatedAt: time.Now()}
	if branch == "main" {
		return st
	}
	for _, f := range demoChanges() {
		st.Dirty = true
		st.ChangedFiles++
		st.Additions += f.Additions
		st.Deletions += f.Deletions
	}
	st.ModifiedCount, st.Untracked = 1, 1
	return st
}

func diff(cwd string, mode protocol.CheckoutDiffMode) protocol.CheckoutDiffResponse {
	out := protocol.CheckoutDiffResponse{Cwd: cwd, Mode: mode, Files: []protocol.CheckoutDiffFile{}}
	if strings.HasSuffix(cwd, "-fix-login") && mode != protocol.DiffModeStaged {
		out.Files = changes()
	}
	return out
}
