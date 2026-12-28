//go:build !js

package plugins

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

const (
	// directoryURL is the list as it is on the main branch now.
	directoryURL     = "https://raw.githubusercontent.com/yldm-ai/kaji/main/packages/daemon/plugins/directory.yaml"
	directoryTimeout = 10 * time.Second
	maxDirectorySize = 1 << 20
	// ownRemote is the repository of the list. Whoever can change what is in it can change the list as well, so its plugins need no commit.
	ownRemote = "https://github.com/yldm-ai/kaji.git"
)

//go:embed directory.yaml
var bundledDirectory []byte

var fullCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Directory is the list of plugins to install, read from Kaji's repository, or the one of this build when that cannot be reached.
func (m *Manager) Directory(ctx context.Context) protocol.PluginCatalog {
	list, err := fetchDirectory(ctx, nonEmpty(m.DirectoryURL, directoryURL))
	if err == nil {
		return protocol.PluginCatalog{Entries: list}
	}
	slog.Info("the plugin directory was not reached, so the one of this build is shown", "err", err)
	list, _ = parseDirectory(bundledDirectory)
	return protocol.PluginCatalog{Entries: list, Offline: true}
}

func fetchDirectory(ctx context.Context, url string) ([]protocol.PluginCatalogEntry, error) {
	ctx, cancel := context.WithTimeout(ctx, directoryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %d", req.URL.Host, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDirectorySize+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxDirectorySize {
		return nil, errors.New("the plugin directory is too long")
	}
	list, err := parseDirectory(body)
	if len(list) == 0 {
		return nil, errors.Join(errors.New("the plugin directory has no entry this daemon can use"), err)
	}
	return list, nil
}

// parseDirectory reads the entries that can be installed, by name. The error names the others, which a newer Kaji may understand.
func parseDirectory(b []byte) ([]protocol.PluginCatalogEntry, error) {
	var file struct {
		Plugins []protocol.PluginCatalogEntry `yaml:"plugins"`
	}
	if err := yaml.Unmarshal(b, &file); err != nil {
		return nil, err
	}
	var bad error
	seen := map[string]bool{}
	out := make([]protocol.PluginCatalogEntry, 0, len(file.Plugins))
	for _, e := range file.Plugins {
		err := checkEntry(&e)
		if err == nil && seen[e.ID] {
			err = errors.New("is listed twice")
		}
		if err != nil {
			bad = errors.Join(bad, fmt.Errorf("plugin %q: %w", e.ID, err))
			continue
		}
		seen[e.ID] = true
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(a, b protocol.PluginCatalogEntry) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, bad
}

func checkEntry(e *protocol.PluginCatalogEntry) error {
	for _, text := range []*string{&e.Name, &e.Description, &e.Author} {
		if *text = strings.Join(strings.Fields(*text), " "); *text == "" {
			return errors.New("needs a name, a description and an author")
		}
	}
	if !validPluginID(e.ID) || isBuiltinID(e.ID) {
		return errors.New("its ID cannot be used")
	}
	src, err := ParseSource(e.Source)
	if err != nil {
		return err
	}
	repo, onGitHub := strings.CutPrefix(src.Remote, "https://github.com/")
	if src.Kind != "git" || !onGitHub || strings.HasPrefix(e.Source, "https:") {
		return errors.New("its source must be git:owner/repo[:folder]")
	}
	if src.Remote != ownRemote && !fullCommit.MatchString(e.Ref) {
		return errors.New("its ref must be the full commit that was reviewed")
	}
	e.Website = "https://github.com/" + strings.TrimSuffix(repo, ".git")
	if e.Ref != "" || src.Subdir != "" {
		e.Website += "/tree/" + nonEmpty(e.Ref, "main")
	}
	if src.Subdir != "" {
		e.Website += "/" + src.Subdir
	}
	return nil
}

// listedRef is the commit the directory has now for a plugin that was installed from it, or the one that is installed.
func listedRef(list []protocol.PluginCatalogEntry, p protocol.PluginManifest) string {
	for _, e := range list {
		if e.ID == p.ID && e.Source == p.Installation.Spec && e.Ref != "" {
			return e.Ref
		}
	}
	return p.Installation.Ref
}
