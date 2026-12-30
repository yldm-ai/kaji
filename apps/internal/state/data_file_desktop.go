//go:build !js && !ios && !android

package state

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/system/localdaemon"
)

// dataFileCLI runs kaji daemon export or import of the CLI that runs the local daemon, with the password on its standard input, where no other program sees it.
func (s *AppState) dataFileCLI(ctx context.Context, password string, args ...string) ([]byte, error) {
	home := s.opts.LocalHomeDir
	if ld := s.localHandle(); ld != nil {
		home = ld.Home()
	}
	args = append([]string{"daemon"}, args...)
	if home != "" {
		args = append(args, "--home", home)
	}
	if password != "" {
		args = append(args, "--password-file", "-")
	}
	return runLocalCLI(ctx, localdaemon.ActiveCLI(home), password+"\n", append(args, "--json")...)
}

// ExportData writes all data of the local daemon to path, encrypted with password. The daemon goes on meanwhile.
func (s *AppState) ExportData(path, password string) {
	f := s.Lifecycle.Data
	if f.Busy.GetUntracked() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	f.Err.Set("")
	f.Path.Set(path)
	f.Busy.Set(true)
	go func() {
		// The user agreed to replace a file of this name, which the command refuses, and it stays when the export fails.
		part := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".new")
		_ = os.Remove(part)
		_, err := s.dataFileCLI(ctx, password, "export", part)
		if err == nil {
			err = os.Rename(part, path)
		}
		canceled := ctx.Err() != nil
		cancel()
		s.Scope.Post(func() {
			f.cancel = nil
			f.Busy.Set(false)
			switch {
			case canceled:
			case err != nil:
				f.Err.Set(err.Error())
			default:
				f.Step.Set(DataFileExported)
			}
		})
	}()
}

// CheckDataFile opens the chosen file with password and shows what it is.
func (s *AppState) CheckDataFile(password string) {
	f := s.Lifecycle.Data
	if f.Busy.GetUntracked() {
		return
	}
	path := f.Path.GetUntracked()
	f.Err.Set("")
	f.Busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var info DataFileInfo
		out, err := s.dataFileCLI(ctx, password, "import", path, "--check")
		if err == nil {
			err = json.Unmarshal(out, &info)
		}
		s.Scope.Post(func() {
			f.Busy.Set(false)
			if err != nil {
				f.Err.Set(err.Error())
				return
			}
			f.password = password
			f.Info.Set(info)
			f.Step.Set(DataFileConfirm)
		})
	}()
}

// ImportData replaces the data of the local daemon with the checked file. With goOn the schedules, bots and waiting messages of the other computer go on here.
func (s *AppState) ImportData(goOn bool) {
	f := s.Lifecycle.Data
	args := []string{"import", f.Path.GetUntracked(), "--yes"}
	if goOn {
		args = append(args, "--moved")
	}
	s.withoutDaemon(DataFileImported, f.password, args...)
}

// UndoDataImport brings the data back that the last import replaced.
func (s *AppState) UndoDataImport() {
	s.withoutDaemon(DataFileUndone, "", "import", "--undo", "--yes")
}

// withoutDaemon stops the local daemon, runs a command that needs its data for itself, and starts the daemon again however that ended.
func (s *AppState) withoutDaemon(then DataFileStep, password string, args ...string) {
	lc := s.Lifecycle
	f := lc.Data
	if f.Busy.GetUntracked() || lc.Busy.GetUntracked() != "" || !s.DataImportPossible() || s.LocalDaemonBusy() {
		return
	}
	f.Err.Set("")
	f.Busy.Set(true)
	lc.Busy.Set("import")
	ld := s.localHandle()
	go func() {
		// The connection must not start the daemon again while its data is replaced.
		s.mu.Lock()
		s.reconnectSeq++
		s.mu.Unlock()
		err := ld.Stop()
		var res DataFileResult
		if err == nil {
			var out []byte
			if out, err = s.dataFileCLI(context.Background(), password, args...); err == nil {
				err = json.Unmarshal(out, &res)
			}
		}
		s.mu.Lock()
		if s.localDaemon == ld {
			s.localDaemon = nil
		}
		s.mu.Unlock()
		s.Scope.Post(func() {
			f.Busy.Set(false)
			lc.Busy.Set("")
			if err != nil {
				f.Err.Set(err.Error())
			} else {
				f.password = ""
				f.Result.Set(res)
				f.Step.Set(then)
			}
			s.StartLocalDaemon()
		})
	}()
}
