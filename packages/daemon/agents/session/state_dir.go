//go:build !js

package session

import (
	"cmp"
	"log"
	"os"
	"path/filepath"
)

// EnvStateDir names the folder for what the programs of a session have to keep: sign-ins, tokens and their configuration.
const EnvStateDir = "KAJI_STATE_DIR"

// stateDirPrompt tells an agent about the folder. An agent that signs in with a configuration in a temporary folder loses the sign-in with the folder, and somebody has to approve it again.
const stateDirPrompt = "The environment variable " + EnvStateDir + " names a folder that belongs to this workspace and stays between turns, sessions and restarts. When a program needs a configuration or credential folder of its own (such as GH_CONFIG_DIR, CLOUDSDK_CONFIG or DOCKER_CONFIG), put it there, and the output of a sign-in that waits in the background too, never in a temporary folder such as /tmp. Look there for an earlier sign-in before you start a new one. It is private: do not copy from it into the repository, and do not print secrets from it. " +
	"When a sign-in shows a code that a person has to confirm, leave its command running in the background and report the need with the address and the code. Do not start it again while it waits: that makes the code worthless."

// SetStateDir names the folder that keeps the state folders of the workspaces (EnvStateDir).
func (m *Manager) SetStateDir(dir string) { m.stateDir = dir }

// stateDirPath is the state folder of a workspace, or of a session that has none; empty when there is no place for it.
func (m *Manager) stateDirPath(workspaceID, sessionID string) string {
	name := cmp.Or(workspaceID, sessionID)
	if m.stateDir == "" || name == "" || name == "." || name == ".." || filepath.Base(name) != name {
		return ""
	}
	return filepath.Join(m.stateDir, name)
}

// openStateDir returns the state folder for a turn and makes it, for this user only. It is empty when that fails, so that no agent is sent to a folder that is not there.
func (m *Manager) openStateDir(workspaceID, sessionID string) string {
	dir := m.stateDirPath(workspaceID, sessionID)
	if dir == "" {
		return ""
	}
	err := os.MkdirAll(dir, 0o700)
	if err == nil {
		// One that was there before may be open to others.
		err = os.Chmod(dir, 0o700)
	}
	if err != nil {
		log.Printf("session %s: make its state folder: %v", sessionID, err)
		return ""
	}
	return dir
}

// deleteStateDir removes the state folder with the last session of its workspace, archived ones included, as those come back.
func (m *Manager) deleteStateDir(workspaceID, sessionID string) {
	dir := m.stateDirPath(workspaceID, sessionID)
	if dir == "" {
		return
	}
	if workspaceID != "" {
		for _, s := range m.List(workspaceID, true) {
			if s.ID != sessionID {
				return
			}
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		log.Printf("session %s: delete its state folder: %v", sessionID, err)
	}
}
