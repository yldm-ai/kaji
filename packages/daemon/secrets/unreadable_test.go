//go:build !js

package secrets

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	daemonValue  = "daemon-value-0123456789"
	projectValue = "project-value-0123456789"
)

// secretsInProject is a home whose workspace ws1 belongs to a project with a secret, with a connection beside the store's.
func secretsInProject(t *testing.T) (string, *sql.DB) {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws1", ProjectID: "p1", Cwd: "/w"}); err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, home)
	for _, req := range []protocol.SecretSetRequest{
		{Scope: protocol.SecretScopeDaemon, Name: "TOKEN", Value: daemonValue},
		{Scope: protocol.SecretScopeProject, ScopeID: "p1", Name: "TOKEN", Value: projectValue},
	} {
		if _, err := svc.Set(req); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "kaji.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return home, db
}

func reopen(t *testing.T, home string) *Service {
	t.Helper()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return NewService(st, home)
}

func run(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	if _, err := db.Exec(query); err != nil {
		t.Fatal(err)
	}
}

// The record of a workspace may not parse, as after a downgrade. Its project's secrets still count: the weaker value of the same name must not take their place, and their values stay hidden.
func TestSecretsOfAWorkspaceWhoseRecordCannotBeRead(t *testing.T) {
	home, db := secretsInProject(t)
	run(t, db, `UPDATE workspaces SET data = '{"id":"ws1","cwd":7,"projectId":"p1"}' WHERE id = 'ws1'`)
	svc := reopen(t, home)

	if got := svc.Redactor("ws1").Redact("a " + projectValue + " b " + daemonValue); strings.Contains(got, projectValue) || strings.Contains(got, daemonValue) {
		t.Errorf("the output still names a value: %q", got)
	}
	if env, err := svc.Env("ws1"); err != nil || env["TOKEN"] != projectValue {
		t.Errorf("the environment has the project's value: %v, error %v", env["TOKEN"] == projectValue, err)
	}
	if list, err := svc.Effective("ws1"); err != nil || len(list) != 1 || list[0].Scope != protocol.SecretScopeProject {
		t.Errorf("in effect: %+v, %v", list, err)
	}
}

// A project keeps its secrets hidden without a workspace that says which project it belongs to, and after a failed read.
func TestRedactorOfAProjectWithoutAWorkspace(t *testing.T) {
	home, db := secretsInProject(t)
	run(t, db, `DELETE FROM workspaces`)
	svc := reopen(t, home)
	const added = "added-value-0123456789"
	text := daemonValue + " " + projectValue
	if got := svc.ProjectRedactor("p1").Redact(text); strings.Contains(got, daemonValue) || strings.Contains(got, projectValue) {
		t.Errorf("the output still names a value: %q", got)
	}
	if got := svc.ProjectRedactor("p2").Redact(text); strings.Contains(got, daemonValue) || !strings.Contains(got, projectValue) {
		t.Errorf("another project: %q", got)
	}
	if _, err := svc.Set(protocol.SecretSetRequest{Scope: protocol.SecretScopeProject, ScopeID: "p1", Name: "ADDED", Value: added}); err != nil {
		t.Fatal(err)
	}
	if got := svc.ProjectRedactor("p1").Redact(added); strings.Contains(got, added) {
		t.Errorf("a new secret: %q", got)
	}
	if _, err := svc.Delete(protocol.SecretScopeDaemon, "", "TOKEN"); err != nil {
		t.Fatal(err)
	}
	run(t, db, `ALTER TABLE secrets RENAME TO secrets_away`)
	if got := svc.ProjectRedactor("p1").Redact(added + " " + projectValue); strings.Contains(got, added) || strings.Contains(got, projectValue) {
		t.Errorf("during a failure: %q", got)
	}
}

// The folder of a project can hold what was saved for one of its workspaces, also for an archived one or one whose record does not parse.
func TestRedactorOfAProjectKnowsItsWorkspaces(t *testing.T) {
	const own, damaged, foreign = "own-value-0123456789", "damaged-value-0123456789", "foreign-value-0123456789"
	home, db := secretsInProject(t)
	svc := reopen(t, home)
	for id, value := range map[string]string{"ws2": own, "ws3": damaged, "ws4": foreign} {
		project := "p1"
		if id == "ws4" {
			project = "p2"
		}
		if _, err := svc.st.SaveWorkspace(protocol.Workspace{ID: id, ProjectID: project, Cwd: "/" + id, Archived: id == "ws2"}); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Set(protocol.SecretSetRequest{Scope: protocol.SecretScopeWorkspace, ScopeID: id, Name: "KEY", Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	run(t, db, `UPDATE workspaces SET data = '{' WHERE id = 'ws3'`)
	svc = reopen(t, home)
	got := svc.ProjectRedactor("p1").Redact(strings.Join([]string{own, damaged, foreign, projectValue}, " "))
	if strings.Contains(got, own) || strings.Contains(got, damaged) || strings.Contains(got, projectValue) || !strings.Contains(got, foreign) {
		t.Errorf("the output is %q", got)
	}
}

// While the secrets cannot be read, what was hidden before stays hidden, and the gap does not outlast the failure.
func TestARedactorOfAFailedReadIsNotKept(t *testing.T) {
	home, db := secretsInProject(t)
	svc := reopen(t, home)
	if got := svc.Redactor("ws1").Redact(daemonValue); strings.Contains(got, daemonValue) {
		t.Fatalf("before the failure: %q", got)
	}
	// Another secret of the scope changes, so that it is read again, which fails.
	const added = "added-value-0123456789"
	if _, err := svc.Set(protocol.SecretSetRequest{Scope: protocol.SecretScopeDaemon, Name: "ADDED", Value: added}); err != nil {
		t.Fatal(err)
	}
	run(t, db, `ALTER TABLE secrets RENAME TO secrets_away`)
	if got := svc.Redactor("ws1").Redact(daemonValue + " " + projectValue); strings.Contains(got, daemonValue) || strings.Contains(got, projectValue) {
		t.Errorf("during the failure: %q", got)
	}
	if env, err := svc.Env("ws1"); err == nil {
		t.Errorf("an environment without the secrets that cannot be read came without an error (%d names)", len(env))
	}
	run(t, db, `ALTER TABLE secrets_away RENAME TO secrets`)
	if got := svc.Redactor("ws1").Redact(added + " " + daemonValue); strings.Contains(got, added) || strings.Contains(got, daemonValue) {
		t.Errorf("after the failure: %q", got)
	}
}
