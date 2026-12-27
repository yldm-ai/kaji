//go:build !js

package skills

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

// CheckProposal returns p as a reader can see it, with characters nobody would see written out, or why no skill of that name can be installed.
func (m *Manager) CheckProposal(p protocol.SkillProposal) (protocol.SkillProposal, error) {
	p.Description, p.Instructions, p.Reason = visibleLine(oneLine(p.Description)), visible(p.Instructions), visibleLine(oneLine(p.Reason))
	m.mu.Lock()
	defer m.mu.Unlock()
	roots, err := m.readyRoots()
	if err != nil {
		return p, err
	}
	return p, m.nameFree(roots, p.Name)
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// nameFree refuses a name that cannot be a folder's or that another skill has. The caller holds m.mu.
func (m *Manager) nameFree(roots []string, name string) error {
	same := func(other string) bool { return strings.EqualFold(other, name) }
	switch {
	case !validSkillName(name) || !filepath.IsLocal(name):
		return fmt.Errorf("%q cannot be the name of a skill: use letters, digits and hyphens", visibleLine(name))
	case slices.ContainsFunc(listBundled(m.bundle), same):
		return errors.New(problemText(protocol.SkillProblemBundled))
	case skillPresent(roots, name):
		return errors.New(problemText(protocol.SkillProblemTaken))
	}
	return nil
}

// AddProposed installs a skill of one file that a session proposed and the user agreed to. It is listed with those of repositories and removed like them.
func (m *Manager) AddProposed(name, description, instructions string) error {
	name, description, instructions = strings.TrimSpace(name), oneLine(description), strings.TrimSpace(instructions)
	if description == "" || instructions == "" {
		return errors.New("a skill needs a description and instructions")
	}
	head, err := yaml.Marshal(struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}{name, description})
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	roots, err := m.readyRoots()
	if err != nil {
		return err
	}
	if err := m.nameFree(roots, name); err != nil {
		return err
	}
	installed, err := m.loadRepositorySkills()
	if err != nil {
		return err
	}
	source, err := os.MkdirTemp("", "kaji-skill-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(source)
	if err := os.Mkdir(filepath.Join(source, name), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(source, name, skillFileName), []byte("---\n"+string(head)+"---\n\n"+instructions+"\n"), 0o644); err != nil {
		return err
	}
	txn, err := beginTransaction(m.stateDir, roots, []string{name})
	if err != nil {
		return err
	}
	for _, root := range roots {
		if err := syncSkill(os.DirFS(source), name, filepath.Join(root, name), true); err != nil {
			return errors.Join(fmt.Errorf("install %s into %s: %w", name, root, err), txn.rollback())
		}
	}
	installed = slices.DeleteFunc(installed, func(r protocol.RepositorySkill) bool { return strings.EqualFold(r.Name, name) })
	installed = append(installed, protocol.RepositorySkill{Name: name, Description: description, InstalledAt: time.Now().UTC()})
	if err := m.storeRepositorySkills(installed); err != nil {
		return errors.Join(err, txn.rollback())
	}
	// The folders and the list are as they should be; a backup that stays is dealt with by the next operation.
	_ = txn.commit()
	return nil
}
