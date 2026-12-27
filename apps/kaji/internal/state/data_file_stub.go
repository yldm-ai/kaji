//go:build js || ios || android

package state

// ExportData has no local daemon to export from on this platform.
func (s *AppState) ExportData(string, string) {}

// CheckDataFile has no local daemon to import into on this platform.
func (s *AppState) CheckDataFile(string) {}

// ImportData has no local daemon to import into on this platform.
func (s *AppState) ImportData(bool) {}

// UndoDataImport has no local daemon on this platform.
func (s *AppState) UndoDataImport() {}
