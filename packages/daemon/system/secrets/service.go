//go:build !js

package secrets

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/crypto/chacha20poly1305"
)

// Service stores, lists, layers and redacts the daemon's secrets. Values only leave it as environment for processes the daemon starts and inside a Redactor; there is no call that returns one to a client.
type Service struct {
	st      *store.Store
	keyPath string

	mu     sync.RWMutex
	sealer *sealer
	// redactors caches each workspace's redactor until a secret changes; gen counts the changes, so a redactor built from rows read before one is not cached after it.
	redactors map[string]*Redactor
	gen       uint64
	// known are the values that the last complete redactor of a workspace masked, for the time when some cannot be read.
	known map[string][]namedValue
	// masked are values hidden from output that are no secret of a scope.
	masked map[string]string
}

// NewService keeps secrets in st under the host key in homeDir; an empty homeDir keeps the key in memory, for in-memory stores.
func NewService(st *store.Store, homeDir string) *Service {
	s := &Service{st: st, redactors: make(map[string]*Redactor), known: make(map[string][]namedValue)}
	if homeDir != "" && homeDir != ":memory:" {
		s.keyPath = filepath.Join(homeDir, KeyFileName)
	}
	return s
}

func (s *Service) getSealer() (sealer, error) {
	s.mu.RLock()
	if s.sealer != nil {
		sl := *s.sealer
		s.mu.RUnlock()
		return sl, nil
	}
	s.mu.RUnlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sealer != nil {
		return *s.sealer, nil
	}
	var key []byte
	var err error
	if s.keyPath == "" {
		key, err = memoryKey()
	} else {
		key, err = loadOrCreateKey(s.keyPath)
	}
	if err != nil {
		return sealer{}, err
	}
	sl, err := newSealer(key)
	if err != nil {
		return sealer{}, err
	}
	s.sealer = &sl
	return sl, nil
}

func memoryKey() ([]byte, error) {
	key := make([]byte, chacha20poly1305.KeySize)
	_, err := rand.Read(key)
	return key, err
}

// ValidateSet checks a set request's scope, name and value; the scope's target is the caller's to check.
func ValidateSet(req protocol.SecretSetRequest) error {
	if err := validateScope(req.Scope, req.ScopeID); err != nil {
		return err
	}
	if !protocol.ValidSecretName(req.Name) {
		// The name is left out: this goes to the log, and a mistyped name can hold the value.
		return errors.New("a secret's name must be upper-case letters, digits and underscores, not starting with a digit")
	}
	if len(req.Value) < protocol.MinSecretValueLen {
		return fmt.Errorf("secret value must be at least %d characters", protocol.MinSecretValueLen)
	}
	if len(req.Value) > protocol.MaxSecretValueBytes {
		return fmt.Errorf("secret value must be at most %d KiB", protocol.MaxSecretValueBytes>>10)
	}
	return nil
}

func validateScope(scope protocol.SecretScope, scopeID string) error {
	if !scope.Valid() {
		return fmt.Errorf("unknown secret scope %q", scope)
	}
	if (scope == protocol.SecretScopeDaemon) != (scopeID == "") {
		if scope == protocol.SecretScopeDaemon {
			return errors.New("daemon secrets take no scope ID")
		}
		return fmt.Errorf("%s secrets need a %s ID", scope, scope)
	}
	return nil
}

// Set seals and stores a secret, replacing the value of one with the same scope and name.
func (s *Service) Set(req protocol.SecretSetRequest) (protocol.SecretInfo, error) {
	if err := ValidateSet(req); err != nil {
		return protocol.SecretInfo{}, err
	}
	sl, err := s.getSealer()
	if err != nil {
		return protocol.SecretInfo{}, err
	}
	var adBuf [128]byte
	nonce, ct, err := sl.seal(req.Value, appendAdditionalData(adBuf[:0], string(req.Scope), req.ScopeID, req.Name))
	if err != nil {
		return protocol.SecretInfo{}, err
	}
	row, err := s.st.UpsertSecret(store.SecretRow{Scope: string(req.Scope), ScopeID: req.ScopeID, Name: req.Name, Nonce: nonce, Ciphertext: ct})
	if err != nil {
		return protocol.SecretInfo{}, err
	}
	s.invalidate()
	info := infoOf(row)
	info.Short = len(req.Value) < protocol.ShortSecretValueLen
	return info, nil
}

// Delete removes a secret and reports whether it existed.
func (s *Service) Delete(scope protocol.SecretScope, scopeID, name string) (bool, error) {
	if err := validateScope(scope, scopeID); err != nil {
		return false, err
	}
	ok, err := s.st.DeleteSecret(string(scope), scopeID, name)
	if ok {
		s.invalidate()
	}
	return ok, err
}

// List names the secrets of one scope. Short is read from the value, which stays inside the daemon.
func (s *Service) List(scope protocol.SecretScope, scopeID string) ([]protocol.SecretInfo, error) {
	if err := validateScope(scope, scopeID); err != nil {
		return nil, err
	}
	rows, err := s.st.ListSecrets(string(scope), scopeID)
	if err != nil {
		return nil, err
	}
	sl, err := s.getSealer()
	if err != nil {
		return nil, err
	}
	out := make([]protocol.SecretInfo, 0, len(rows))
	var adBuf [128]byte
	var plainBuf [64]byte
	shortCipherLimit := protocol.ShortSecretValueLen + sl.aead.Overhead()
	for _, r := range rows {
		info := infoOf(r)
		// XChaCha20-Poly1305 plaintext length is always len(ciphertext)-Overhead; values at or above
		// ShortSecretValueLen can never have Short=true regardless of authentication outcome.
		if len(r.Ciphertext) < shortCipherLimit {
			ad := appendAdditionalData(adBuf[:0], r.Scope, r.ScopeID, r.Name)
			if v, err := sl.openBuf(plainBuf[:0], r.Nonce, r.Ciphertext, ad); err == nil {
				info.Short = len(v) < protocol.ShortSecretValueLen
			}
		}
		out = append(out, info)
	}
	return out, nil
}

func infoOf(r store.SecretRow) protocol.SecretInfo {
	return protocol.SecretInfo{Name: r.Name, Scope: protocol.SecretScope(r.Scope), ScopeID: r.ScopeID, UpdatedAt: r.UpdatedAt}
}

// layer is one scope of a workspace's secrets, from the weakest (daemon) to the strongest (workspace).
type layer struct {
	scope protocol.SecretScope
	id    string
}

func (s *Service) layers(workspaceID string) ([]layer, error) {
	projectID, err := s.projectOf(workspaceID)
	if err != nil {
		return nil, err
	}
	return layersForProject(workspaceID, projectID), nil
}

// projectOf is the project whose secrets a workspace gets. A record that cannot be read does not leave them out.
func (s *Service) projectOf(workspaceID string) (string, error) {
	if workspaceID == "" {
		return "", nil
	}
	ws, _, err := s.st.GetWorkspace(workspaceID)
	if err == nil {
		return ws.ProjectID, nil
	}
	projectID, err := s.st.WorkspaceProject(workspaceID)
	if err != nil {
		return "", fmt.Errorf("read the project of workspace %s: %w", workspaceID, err)
	}
	return projectID, nil
}

func layersForProject(workspaceID, projectID string) []layer {
	out := make([]layer, 0, 3)
	out = append(out, layer{scope: protocol.SecretScopeDaemon})
	if workspaceID == "" {
		return out
	}
	if projectID != "" {
		out = append(out, layer{scope: protocol.SecretScopeProject, id: projectID})
	}
	return append(out, layer{scope: protocol.SecretScopeWorkspace, id: workspaceID})
}

// Effective names the secrets in effect for a workspace (daemon < project < workspace, a stronger scope hiding a weaker secret of the same name), ordered by name; an empty workspaceID has the daemon's alone.
func (s *Service) Effective(workspaceID string) ([]protocol.SecretInfo, error) {
	layers, err := s.layers(workspaceID)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]protocol.SecretInfo)
	var names []string
	for _, l := range layers {
		infos, err := s.List(l.scope, l.id)
		if err != nil {
			return nil, err
		}
		for _, info := range infos {
			if _, seen := byName[info.Name]; !seen {
				names = append(names, info.Name)
			}
			byName[info.Name] = info
		}
	}
	sort.Strings(names)
	out := make([]protocol.SecretInfo, 0, len(names))
	for _, n := range names {
		out = append(out, byName[n])
	}
	return out, nil
}

// Env is the layered secret values for a workspace's processes by name. A secret that does not open under this host's key is left out and reported in the error alongside what did open.
func (s *Service) Env(workspaceID string) (map[string]string, error) {
	layers, err := s.layers(workspaceID)
	if err != nil {
		return nil, err
	}
	return s.layerEnv(layers)
}

// ScopeEnv is the values every workspace of the daemon, or of the project scopeID, gets, with a redactor for them (including masked internal secrets and shadowed daemon values). Values that do not open are left out.
func (s *Service) ScopeEnv(scope protocol.SecretScope, scopeID string) (map[string]string, *Redactor) {
	return s.ScopeEnvWith(scope, scopeID, true)
}

// ScopeEnvWith is ScopeEnv, optionally omitting daemon-scope secrets for callers that may not read or manage daemon secrets.
func (s *Service) ScopeEnvWith(scope protocol.SecretScope, scopeID string, includeDaemon bool) (map[string]string, *Redactor) {
	var layers []layer
	if includeDaemon || scope == protocol.SecretScopeDaemon {
		layers = append(layers, layer{scope: protocol.SecretScopeDaemon})
	}
	if scope == protocol.SecretScopeProject {
		layers = append(layers, layer{scope: scope, id: scopeID})
	}
	env, _ := s.layerEnv(layers)
	key := "scope\x00" + string(scope) + "\x00" + scopeID
	if !includeDaemon && scope != protocol.SecretScopeDaemon {
		key += "\x00nodaemon"
	}
	red := s.redactor(key, key, true, func() ([]layer, error) { return layers, nil }, nil)
	return env, red
}

func (s *Service) layerEnv(layers []layer) (map[string]string, error) {
	sl, err := s.getSealer()
	if err != nil {
		return nil, err
	}
	env := make(map[string]string)
	var errs []error
	var adBuf [128]byte
	for _, l := range layers {
		rows, err := s.st.ListSecrets(string(l.scope), l.id)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			ad := appendAdditionalData(adBuf[:0], r.Scope, r.ScopeID, r.Name)
			v, err := sl.open(r.Nonce, r.Ciphertext, ad)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s secret %s: %w", r.Scope, r.Name, err))
				continue
			}
			env[r.Name] = v
		}
	}
	return env, errors.Join(errs...)
}

// Redactor is the redactor for a workspace's secrets, nil while it has none. It masks every value in scope, a weaker scope's value hidden by a stronger one of the same name included, since that value may still be printed from elsewhere. It leaves the values of the names in except as they are. While some of the secrets cannot be read, it also masks what the last complete one did, and is built again each time.
func (s *Service) Redactor(workspaceID string, except ...string) *Redactor {
	projectID, err := s.projectOf(workspaceID)
	complete := err == nil
	known := workspaceID
	if len(except) > 0 {
		known += "\x00" + strings.Join(except, "\x00")
	}
	return s.redactor(projectID+"/"+known, known, complete, func() ([]layer, error) { return layersForProject(workspaceID, projectID), nil }, except)
}

// ProjectRedactor is the redactor for the secrets of a project and of every workspace in it, for a session in the folder of the project that belongs to none of them.
func (s *Service) ProjectRedactor(projectID string) *Redactor {
	key := "project\x00" + projectID
	return s.redactor(key, key, true, func() ([]layer, error) {
		out := []layer{{scope: protocol.SecretScopeDaemon}, {scope: protocol.SecretScopeProject, id: projectID}}
		list, unreadable, err := s.st.ScanWorkspaces(true)
		for _, ws := range list {
			if ws.ProjectID == projectID {
				out = append(out, layer{scope: protocol.SecretScopeWorkspace, id: ws.ID})
			}
		}
		for _, row := range unreadable {
			if row.ParentID == projectID {
				out = append(out, layer{scope: protocol.SecretScopeWorkspace, id: row.ID})
			}
		}
		return out, err
	}, nil)
}

// redactor is the redactor for the secrets of what layersOf returns, kept under key. known names its last complete values, and complete is false when the caller knows that some may be missing.
func (s *Service) redactor(key, known string, complete bool, layersOf func() ([]layer, error), except []string) *Redactor {
	s.mu.RLock()
	r, ok := s.redactors[key]
	gen := s.gen
	s.mu.RUnlock()
	if ok && complete {
		return r
	}
	layers, err := layersOf()
	complete = complete && err == nil
	var values []namedValue
	sl, err := s.getSealer()
	if err != nil {
		complete = false
	} else {
		var adBuf [128]byte
		for _, l := range layers {
			rows, err := s.st.ListSecrets(string(l.scope), l.id)
			if err != nil {
				complete = false
				continue
			}
			for _, row := range rows {
				if slices.Contains(except, row.Name) {
					continue
				}
				ad := appendAdditionalData(adBuf[:0], row.Scope, row.ScopeID, row.Name)
				if v, err := sl.open(row.Nonce, row.Ciphertext, ad); err == nil {
					values = append(values, namedValue{name: row.Name, value: v})
				}
			}
		}
	}
	s.mu.Lock()
	if complete {
		s.known[known] = slices.Clone(values)
	} else {
		values = append(values, s.known[known]...)
	}
	for name, v := range s.masked {
		values = append(values, namedValue{name: name, value: v})
	}
	s.mu.Unlock()
	r = newRedactor(values)
	if complete {
		s.mu.Lock()
		if s.gen == gen {
			s.redactors[key] = r
		}
		s.mu.Unlock()
	}
	return r
}

// Mask hides value, under name, in every output that secrets are hidden in; an empty value hides nothing any more.
func (s *Service) Mask(name, value string) {
	s.mu.Lock()
	// Most callers mask what they read each time they read it.
	if last, ok := s.masked[name]; ok && last == value {
		s.mu.Unlock()
		return
	}
	if s.masked == nil {
		s.masked = make(map[string]string)
	}
	s.masked[name] = value
	s.mu.Unlock()
	s.invalidate()
}

// Invalidate clears cached redactors and last-known secret snapshots, e.g. when a project or workspace is deleted or reparented.
func (s *Service) Invalidate() {
	s.mu.Lock()
	s.redactors = make(map[string]*Redactor)
	s.known = make(map[string][]namedValue)
	s.gen++
	s.mu.Unlock()
}

func (s *Service) invalidate() {
	s.mu.Lock()
	s.redactors = make(map[string]*Redactor)
	s.gen++
	s.mu.Unlock()
}

const internalSecretScope = "internal"

// GetInternal opens a daemon-internal sealed value stored under the host key in $KAJI_HOME/secrets.key.
// Internal entries live outside daemon/project/workspace scopes and are never listed by secret.list or injected into process environments.
func (s *Service) GetInternal(key string) (string, bool, error) {
	if key == "" {
		return "", false, errors.New("internal secret key is required")
	}
	row, ok, err := s.st.GetSecret(internalSecretScope, "", key)
	if err != nil || !ok {
		return "", ok, err
	}
	sl, err := s.getSealer()
	if err != nil {
		return "", false, err
	}
	var adBuf [128]byte
	val, err := sl.open(row.Nonce, row.Ciphertext, appendAdditionalData(adBuf[:0], row.Scope, row.ScopeID, row.Name))
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

// SetInternal seals and stores a daemon-internal value under the host key in $KAJI_HOME/secrets.key.
func (s *Service) SetInternal(key, value string) error {
	if key == "" {
		return errors.New("internal secret key is required")
	}
	sl, err := s.getSealer()
	if err != nil {
		return err
	}
	var adBuf [128]byte
	nonce, ct, err := sl.seal(value, appendAdditionalData(adBuf[:0], internalSecretScope, "", key))
	if err != nil {
		return err
	}
	_, err = s.st.UpsertSecret(store.SecretRow{
		Scope:      internalSecretScope,
		ScopeID:    "",
		Name:       key,
		Nonce:      nonce,
		Ciphertext: ct,
	})
	return err
}

// sealedPrefix marks a value that Seal made.
const sealedPrefix = "sealed:"

// IsSealed reports whether value comes from Seal.
func IsSealed(value string) bool { return strings.HasPrefix(value, sealedPrefix) }

// Seal encrypts value with the host key for a column of another table, so that it is saved in the same step as the rest of its row. name binds it to that row: under another name it does not open.
func (s *Service) Seal(name, value string) (string, error) {
	sl, err := s.getSealer()
	if err != nil {
		return "", err
	}
	nonce, ct, err := sl.seal(value, appendAdditionalData(nil, internalSecretScope, "", name))
	if err != nil {
		return "", err
	}
	return sealedPrefix + base64.RawStdEncoding.EncodeToString(slices.Concat(nonce, ct)), nil
}

// Open returns the value that Seal got for name.
func (s *Service) Open(name, sealed string) (string, error) {
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(sealed, sealedPrefix))
	if err != nil || !IsSealed(sealed) || len(raw) < chacha20poly1305.NonceSizeX {
		return "", ErrUnreadable
	}
	sl, err := s.getSealer()
	if err != nil {
		return "", err
	}
	return sl.open(raw[:chacha20poly1305.NonceSizeX], raw[chacha20poly1305.NonceSizeX:], appendAdditionalData(nil, internalSecretScope, "", name))
}

// DeleteInternal removes a daemon-internal sealed value.
func (s *Service) DeleteInternal(key string) error {
	if key == "" {
		return errors.New("internal secret key is required")
	}
	_, err := s.st.DeleteSecret(internalSecretScope, "", key)
	return err
}
