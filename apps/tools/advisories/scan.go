package main

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
)

// match is a package that OSV-Scanner found, and the record that affects it. Without a record it is only a package in use.
type match struct {
	pkg     pkg
	version string
	id      string
}

// scanner runs OSV-Scanner over the repository against the local database in db.
type scanner func(ctx context.Context, db string, args ...string) ([]match, error)

// osvScanner never goes online, so the names of the private modules stay here.
func osvScanner(program, root string) scanner {
	return func(ctx context.Context, db string, args ...string) ([]match, error) {
		cmd := exec.CommandContext(ctx, program, append([]string{"scan", "source", "--recursive", "--no-call-analysis=all", "--offline", "--format", "json", "--config", ignoreFile}, append(args, ".")...)...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "OSV_SCANNER_LOCAL_DB_CACHE_DIRECTORY="+db)
		var out, log bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &log
		err := cmd.Run()
		// It exits with 1 when it reports an advisory.
		var exit *exec.ExitError
		if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
			return nil, fmt.Errorf("osv-scanner: %w\n%s", err, log.Bytes())
		}
		found, parseErr := parseReport(out.Bytes())
		if parseErr != nil {
			return nil, fmt.Errorf("osv-scanner: %w\n%s", parseErr, log.Bytes())
		}
		if reported := slices.ContainsFunc(found, func(m match) bool { return m.id != "" }); reported != (err != nil) {
			return nil, fmt.Errorf("osv-scanner: its exit status does not fit its report\n%s", log.Bytes())
		}
		return found, nil
	}
}

func parseReport(data []byte) ([]match, error) {
	var report struct {
		Results []struct {
			Packages []struct {
				Package struct{ Name, Version, Ecosystem string }
				Vulns   []struct{ ID string } `json:"vulnerabilities"`
			}
		}
	}
	if err := json.Unmarshal(data, &report); err != nil {
		return nil, err
	}
	var found []match
	for _, result := range report.Results {
		for _, p := range result.Packages {
			m := match{pkg: pkg{p.Package.Ecosystem, p.Package.Name}, version: p.Package.Version}
			if len(p.Vulns) == 0 {
				found = append(found, m)
			}
			for _, v := range p.Vulns {
				m.id = v.ID
				found = append(found, m)
			}
		}
	}
	// Several go.mod files and lockfiles have the same package.
	slices.SortFunc(found, func(a, b match) int {
		return cmp.Or(comparePkg(a.pkg, b.pkg), cmp.Compare(a.version, b.version), cmp.Compare(a.id, b.id))
	})
	return slices.Compact(found), nil
}

// writeDatabase writes the records where OSV-Scanner looks for its offline database.
func writeDatabase(dir string, records []record) error {
	for _, ecosystem := range []string{"Go", "npm"} {
		var buf bytes.Buffer
		archive := zip.NewWriter(&buf)
		for _, r := range records {
			r.Affected = slices.DeleteFunc(slices.Clone(r.Affected), func(a affected) bool { return a.Package.Ecosystem != ecosystem })
			if len(r.Affected) == 0 {
				continue
			}
			file, err := archive.Create(r.ID + ".json")
			if err != nil {
				return err
			}
			if err := json.NewEncoder(file).Encode(r); err != nil {
				return err
			}
		}
		if err := archive.Close(); err != nil {
			return err
		}
		path := filepath.Join(dir, "osv-scalibr", ecosystem, "all.zip")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			return err
		}
	}
	return nil
}
