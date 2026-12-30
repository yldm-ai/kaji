package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/system/localdaemon"
)

// DataFileStep is the page of the dialogs that write all data of the local daemon to one encrypted file and bring such a file in.
type DataFileStep string

const (
	DataFileClosed   DataFileStep = ""
	DataFileExport   DataFileStep = "export"
	DataFileExported DataFileStep = "exported"
	// DataFilePassword asks for the password of the chosen file, DataFileConfirm says what the file is before it replaces anything.
	DataFilePassword DataFileStep = "password"
	DataFileConfirm  DataFileStep = "confirm"
	DataFileImported DataFileStep = "imported"
	DataFileUndone   DataFileStep = "undone"
)

// DataFileInfo is what kaji daemon import --check says about a file.
type DataFileInfo struct {
	Manifest struct {
		Version string    `json:"version"`
		MadeAt  time.Time `json:"madeAt"`
	} `json:"manifest"`
	// SameComputer marks a file that this computer's daemon made.
	SameComputer bool `json:"sameComputer"`
}

// DataFileResult is what an import did.
type DataFileResult struct {
	Stopped *struct {
		Schedules, Bots, Boards, Goals, WorkflowRuns, Workflows, Messages int
	} `json:"stopped"`
	MissingProjects []string `json:"missingProjects"`
}

// DataFile is the state of the export and import dialogs.
type DataFile struct {
	Step *core.Signal[DataFileStep]
	// Path is the file that is written or brought in.
	Path   *core.Signal[string]
	Info   *core.Signal[DataFileInfo]
	Result *core.Signal[DataFileResult]
	Err    *core.Signal[string]
	Busy   *core.Signal[bool]

	// cancel ends the export that runs, and password opens the file that was checked.
	cancel   context.CancelFunc
	password string
}

func newDataFile(cx *core.Scope) *DataFile {
	return &DataFile{
		Step:   core.NewSignal(cx, DataFileClosed),
		Path:   core.NewSignal(cx, ""),
		Info:   core.NewSignalFunc(cx, DataFileInfo{}, nil),
		Result: core.NewSignalFunc(cx, DataFileResult{}, nil),
		Err:    core.NewSignal(cx, ""),
		Busy:   core.NewSignal(cx, false),
	}
}

func (f *DataFile) open(step DataFileStep, path string) {
	f.password = ""
	f.Err.Set("")
	f.Path.Set(path)
	f.Step.Set(step)
}

// OpenDataExport asks for the password of a new file with all data of the local daemon.
func (s *AppState) OpenDataExport() { s.Lifecycle.Data.open(DataFileExport, "") }

// OpenDataImport asks for the password of the file at path.
func (s *AppState) OpenDataImport(path string) { s.Lifecycle.Data.open(DataFilePassword, path) }

// CloseDataFile closes the dialog and ends an export. An import that replaces data goes on to its end and keeps the dialog.
func (s *AppState) CloseDataFile() {
	f := s.Lifecycle.Data
	if f.cancel != nil {
		f.cancel()
	} else if f.Busy.GetUntracked() {
		return
	}
	f.password = ""
	f.Step.Set(DataFileClosed)
}

// DataImportPossible reports whether the app can stop the local daemon for an import: only one it started itself, or one that is stopped (tracked).
func (s *AppState) DataImportPossible() bool {
	mode := s.Lifecycle.Mode.Get()
	return s.ActiveHostID.Get() == "local" && (mode == string(localdaemon.ModeManaged) || mode == "stopped")
}
