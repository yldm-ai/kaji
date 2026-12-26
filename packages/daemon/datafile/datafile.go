//go:build !js

// Package datafile writes a daemon's data to one encrypted file and brings it in on another computer: the database with the projects, sessions and conversations, the settings, the saved keys and the bots. What belongs to a computer, as its identity, its password and the devices paired with it, stays on that computer.
package datafile

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/yldm-ai/kaji/packages/daemon/agentworker"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"go.yaml.in/yaml/v3"
)

const (
	format       = 1
	manifestName = "manifest.json"
	databaseName = "kaji.db"
	configName   = "config.yaml"
	keptPrefix   = "before-import-"
	keptTime     = "20060102-150405"

	// MinPassword is the shortest password a file is encrypted with.
	MinPassword = 8
)

// folders are copied as they are.
var folders = []string{"bots", "agent-sessions"}

// moved are the names in the home directory that an import replaces.
var moved = append([]string{databaseName + "-wal", databaseName + "-shm", databaseName, configName, secrets.KeyFileName}, folders...)

// hostSettings are the keys of config.yaml about one computer: how it is reached, what it may be used for, its folders and network, and where it reports to.
var hostSettings = []string{
	"listen_addr", "require_protected_security", "password_hash", "serve_web_ui", "hostnames", "cors_allowed_origins",
	"remote_desktop", "session_computer_use", "placement", "private_hosts", "proxy", "worktrees", "projects",
	"event_webhook", "control_center", "pull_request_events", "rollout", "cloud", "cloud_pool",
}

// hostSecrets begin the names of the daemon's own sealed values that go with hostSettings and the rented computers.
var hostSecrets = []string{"cloud.", "proxy."}

// ErrPassword reports that the password does not open the file.
var ErrPassword = errors.New("the password does not open this file")

// Manifest says what a file is, and is its first entry.
type Manifest struct {
	Format int `json:"format"`
	// Version is the Kaji that made the file.
	Version  string    `json:"version"`
	ServerID string    `json:"serverId"`
	MadeAt   time.Time `json:"madeAt"`
}

const (
	exportDir = ".export-*"
	importDir = ".import-*"
	// exportAge is far longer than an export takes, so a folder of that age belongs to one that was killed.
	exportAge = 24 * time.Hour
)

// removeLeftovers removes the folders in home of an export or import that ended before it could do so itself.
func removeLeftovers(home, pattern string, age time.Duration) error {
	found, err := filepath.Glob(filepath.Join(home, pattern))
	for _, dir := range found {
		info, statErr := os.Lstat(dir)
		if statErr != nil || !info.IsDir() || time.Since(info.ModTime()) < age {
			continue
		}
		err = errors.Join(err, os.RemoveAll(dir))
	}
	return err
}

type stoppable struct {
	ctx context.Context
	r   io.Reader
	w   io.Writer
}

func (s stoppable) Read(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.r.Read(p)
}

func (s stoppable) Write(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.w.Write(p)
}

// Export writes the data of the daemon in mgr's home directory to w. The daemon may be running.
func Export(ctx context.Context, w io.Writer, mgr *config.Manager, version, password string) (Manifest, error) {
	w = stoppable{ctx: ctx, w: w}
	m := Manifest{Format: format, Version: version, ServerID: mgr.ServerID(), MadeAt: time.Now().UTC().Truncate(time.Second)}
	if len(password) < MinPassword {
		return m, fmt.Errorf("the password needs at least %d characters", MinPassword)
	}
	home := mgr.HomeDir()
	if err := removeLeftovers(home, exportDir, exportAge); err != nil {
		return m, err
	}
	dir, err := os.MkdirTemp(home, exportDir)
	if err != nil {
		return m, err
	}
	defer os.RemoveAll(dir)
	settings, err := copyWithSettings(home, dir)
	if err != nil {
		return m, err
	}
	if settings, err = editSettings(settings, func(tree map[string]any) {
		for _, key := range hostSettings {
			delete(tree, key)
		}
	}); err != nil {
		return m, err
	}
	manifest, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return m, err
	}

	recipient, err := age.NewScryptRecipient(password)
	if err != nil {
		return m, err
	}
	sealed, err := age.Encrypt(w, recipient)
	if err != nil {
		return m, err
	}
	zw := gzip.NewWriter(sealed)
	tw := tar.NewWriter(zw)
	if err := addBytes(tw, manifestName, manifest); err != nil {
		return m, err
	}
	if err := addBytes(tw, configName, settings); err != nil {
		return m, err
	}
	if err := addFile(tw, databaseName, filepath.Join(dir, databaseName)); err != nil {
		return m, err
	}
	if err := addFile(tw, secrets.KeyFileName, filepath.Join(home, secrets.KeyFileName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return m, err
	}
	for _, folder := range folders {
		if err := addFolder(tw, home, folder); err != nil {
			return m, err
		}
	}
	return m, errors.Join(tw.Close(), zw.Close(), sealed.Close())
}

// copyWithSettings copies the database to dir and returns the config.yaml that goes with it: the settings name sealed values in the database, which a save replaces.
func copyWithSettings(home, dir string) ([]byte, error) {
	file := filepath.Join(home, configName)
	settings, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	for range 5 {
		if err := store.CopyForMove(home, dir); err != nil {
			return nil, fmt.Errorf("copy the database: %w", err)
		}
		now, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(now, settings) {
			return settings, nil
		}
		settings = now
	}
	return nil, errors.New("the settings keep changing: try again")
}

func editSettings(raw []byte, edit func(tree map[string]any)) ([]byte, error) {
	tree := map[string]any{}
	if err := yaml.Unmarshal(raw, &tree); err != nil {
		return nil, fmt.Errorf("read the settings: %w", err)
	}
	edit(tree)
	return yaml.Marshal(tree)
}

func addBytes(tw *tar.Writer, name string, data []byte) error {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data))}); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

func addFile(tw *tar.Writer, name, from string) error {
	f, err := os.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	// Of the permissions only the one to run a script means anything on another computer.
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600 | int64(info.Mode()&0o100), Size: info.Size(), ModTime: info.ModTime()}); err != nil {
		return err
	}
	// A conversation may grow meanwhile. What is added after this moment is not part of the file.
	_, err = io.CopyN(tw, f, info.Size())
	return err
}

func addFolder(tw *tar.Writer, home, folder string) error {
	return filepath.WalkDir(filepath.Join(home, folder), func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(home, p)
		if err != nil {
			return err
		}
		if err := addFile(tw, filepath.ToSlash(rel), p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
}

// File is an opened file whose content is unpacked beside the home directory's own, and not in use yet.
type File struct {
	Manifest Manifest
	home     string
	dir      string
}

// Open decrypts and checks a file for the daemon in home. Nothing that daemon uses is touched. The caller holds the home directory's instance lock, and closes the file afterwards.
func Open(ctx context.Context, r io.Reader, home, version, password string) (*File, error) {
	r = stoppable{ctx: ctx, r: r}
	identity, err := age.NewScryptIdentity(password)
	if err != nil {
		return nil, err
	}
	plain, err := age.Decrypt(r, identity)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		var wrong *age.NoIdentityMatchError
		if errors.As(err, &wrong) {
			return nil, ErrPassword
		}
		return nil, fmt.Errorf("this is not a data file of Kaji: %w", err)
	}
	zr, err := gzip.NewReader(plain)
	if errors.Is(err, gzip.ErrHeader) {
		return nil, errors.New("this is not a data file of Kaji")
	}
	if err != nil {
		return nil, fmt.Errorf("the file is damaged: %w", err)
	}
	if err := removeLeftovers(home, importDir, 0); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(home, importDir)
	if err != nil {
		return nil, err
	}
	f := &File{home: home, dir: dir}
	if err := f.unpack(zr, version); err != nil {
		return nil, errors.Join(cmp.Or(ctx.Err(), err), f.Close())
	}
	return f, nil
}

// Close removes what was unpacked and not brought in.
func (f *File) Close() error { return os.RemoveAll(f.dir) }

func (f *File) unpack(from io.Reader, version string) error {
	tr := tar.NewReader(from)
	root, err := os.OpenRoot(f.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var found []string
	for first := true; ; first = false {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("the file is damaged: %w", err)
		}
		if first {
			if h.Name != manifestName {
				return errors.New("this is not a data file of Kaji")
			}
			if err := json.NewDecoder(io.LimitReader(tr, 1<<20)).Decode(&f.Manifest); err != nil {
				return fmt.Errorf("the file is damaged: %w", err)
			}
			if f.Manifest.Format > format || backendrelease.Downgrade(f.Manifest.Version, version) {
				return fmt.Errorf("the file comes from Kaji %s, which is newer than this one (%s): update Kaji on this computer first", f.Manifest.Version, version)
			}
			continue
		}
		top, _, _ := strings.Cut(h.Name, "/")
		if h.Typeflag != tar.TypeReg || !slices.Contains(moved, top) {
			return fmt.Errorf("the file has an entry that does not belong in it: %q", h.Name)
		}
		if err := unpackFile(root, h, tr); err != nil {
			return fmt.Errorf("the file is damaged: %s: %w", h.Name, err)
		}
		found = append(found, h.Name)
	}
	// The seal of the last part is checked when it is read.
	if _, err := io.Copy(io.Discard, from); err != nil {
		return fmt.Errorf("the file is damaged: %w", err)
	}
	if !slices.Contains(found, databaseName) || !slices.Contains(found, configName) {
		return errors.New("the file is not complete")
	}
	st, err := store.OpenMoved(f.dir)
	if err != nil {
		return fmt.Errorf("the database in the file cannot be used: %w", err)
	}
	return st.Close()
}

func unpackFile(root *os.Root, h *tar.Header, from io.Reader) error {
	if dir := path.Dir(h.Name); dir != "." {
		if err := root.MkdirAll(filepath.FromSlash(dir), 0o700); err != nil {
			return err
		}
	}
	name := filepath.FromSlash(h.Name)
	out, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600|h.FileInfo().Mode()&0o100)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, from)
	if err = errors.Join(err, out.Sync(), out.Close()); err != nil || h.ModTime.IsZero() {
		return err
	}
	return root.Chtimes(name, h.ModTime, h.ModTime)
}

// Result says what an import did.
type Result struct {
	// Kept is the folder with the data that was replaced.
	Kept string `json:"kept"`
	// Stopped is nil when the schedules, bots and the rest go on by themselves.
	Stopped *store.Stopped `json:"stopped,omitempty"`
	// MissingProjects are the folders of projects that this computer does not have.
	MissingProjects []string `json:"missingProjects,omitempty"`
}

// Apply replaces the data in the home directory with the file's, and keeps the replaced data in a folder of backups. The caller holds the home directory's instance lock. With goOn the schedules, bots, boards, goals and waiting messages of the file go on here; else they are stopped when the file comes from another computer, where they still run.
func (f *File) Apply(mgr *config.Manager, goOn bool) (Result, error) {
	var res Result
	if err := f.takeHostSettings(); err != nil {
		return res, err
	}
	st, err := store.OpenMoved(f.dir)
	if err != nil {
		return res, err
	}
	err = f.prepare(st, mgr, goOn, &res)
	if err = errors.Join(err, st.Close()); err != nil {
		return res, err
	}
	if err := noAgents(f.home); err != nil {
		return res, err
	}
	res.Kept, err = swap(f.home, f.dir)
	return res, err
}

// noAgents refuses while an agent goes on without its daemon. What it says is for the present data, and the daemon ends an agent whose session it does not know.
func noAgents(home string) error {
	if n := len(agentworker.Working(filepath.Join(home, "agent-workers"))); n > 0 {
		return fmt.Errorf("%d of the agents here have not ended yet: start Kaji and let them finish or stop them, then stop it and wait a minute", n)
	}
	return nil
}

func (f *File) prepare(st *store.Store, mgr *config.Manager, goOn bool, res *Result) error {
	if err := st.TakeHostRows(f.home); err != nil {
		return fmt.Errorf("keep what belongs to this computer: %w", err)
	}
	if err := f.takeHostSecrets(st); err != nil {
		return fmt.Errorf("keep the keys that belong to this computer: %w", err)
	}
	if !goOn && f.Manifest.ServerID != mgr.ServerID() {
		stopped, err := st.StopOwnWork()
		if err != nil {
			return err
		}
		res.Stopped = &stopped
	}
	projects, err := st.ListProjects()
	if err != nil {
		return err
	}
	for _, p := range projects {
		if _, err := os.Stat(p.Path); errors.Is(err, fs.ErrNotExist) {
			res.MissingProjects = append(res.MissingProjects, p.Path)
		}
	}
	return nil
}

func (f *File) takeHostSettings() error {
	own, err := os.ReadFile(filepath.Join(f.home, configName))
	if err != nil {
		return err
	}
	host := map[string]any{}
	if err := yaml.Unmarshal(own, &host); err != nil {
		return fmt.Errorf("read the settings: %w", err)
	}
	file := filepath.Join(f.dir, configName)
	raw, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	out, err := editSettings(raw, func(tree map[string]any) {
		for _, key := range hostSettings {
			delete(tree, key)
			if v, ok := host[key]; ok {
				tree[key] = v
			}
		}
	})
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(file, out, 0o600)
}

// takeHostSecrets seals the values of hostSecrets again with the key of the file, since that key replaces the one of the home directory.
func (f *File) takeHostSecrets(st *store.Store) error {
	if _, err := os.Stat(filepath.Join(f.home, databaseName)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	hostStore, err := store.OpenSecrets(f.home)
	if err != nil {
		return err
	}
	defer hostStore.Close()
	from, to := secrets.NewService(hostStore, f.home), secrets.NewService(st, f.dir)
	for _, prefix := range hostSecrets {
		names, err := hostStore.InternalSecretNames(prefix)
		if err != nil {
			return err
		}
		if prefix == "proxy." {
			// It belongs to the proxy of the other computer.
			others, err := st.InternalSecretNames(prefix)
			if err != nil {
				return err
			}
			for _, name := range others {
				if err := to.DeleteInternal(name); err != nil {
					return err
				}
			}
		}
		for _, name := range names {
			value, ok, err := from.GetInternal(name)
			if err != nil {
				return err
			}
			if ok {
				if err := to.SetInternal(name, value); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Undo brings the data back that the last import replaced, and keeps the present data in its place. The caller holds the home directory's instance lock.
func Undo(home string) (kept string, err error) {
	if err := noAgents(home); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(filepath.Join(home, "backups"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	for _, e := range slices.Backward(entries) {
		dir := filepath.Join(home, "backups", e.Name())
		if !e.IsDir() || !strings.HasPrefix(e.Name(), keptPrefix) {
			continue
		}
		if kept, err = swap(home, dir); err != nil {
			return "", err
		}
		return kept, os.RemoveAll(dir)
	}
	return "", errors.New("there is no import to undo")
}

const (
	// swapPrefix begins the folder of backups that an import fills while it is under way.
	swapPrefix = "importing-"
	swapNote   = "import.json"
)

// swapState says how to take back an import that was cut short. It lies in the folder with the replaced data until all of it is in place.
type swapState struct {
	// From is the folder that the new data comes from.
	From string `json:"from"`
	// Had are the names of the home directory's own data, and Brings those of the new data.
	Had    []string `json:"had"`
	Brings []string `json:"brings"`
}

var rename = os.Rename

// swap moves the data in home to a new folder of backups and the data in from to home. When a step fails, it puts everything back; when the process ends in the middle, Recover does.
func swap(home, from string) (kept string, err error) {
	backups := filepath.Join(home, "backups")
	if err := os.MkdirAll(backups, 0o700); err != nil {
		return "", err
	}
	stamp := time.Now().UTC().Format(keptTime)
	for i := 1; ; i++ {
		name := stamp
		if i > 1 {
			name = fmt.Sprintf("%s-%d", stamp, i)
		}
		kept = filepath.Join(backups, keptPrefix+name)
		if _, err := os.Lstat(kept); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		dir := filepath.Join(backups, swapPrefix+name)
		if err := os.Mkdir(dir, 0o700); err == nil {
			return kept, swapIn(home, from, dir, kept)
		} else if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
}

func swapIn(home, from, dir, kept string) error {
	state := swapState{From: from}
	for at, names := range map[string]*[]string{home: &state.Had, from: &state.Brings} {
		for _, name := range moved {
			if _, err := os.Lstat(filepath.Join(at, name)); err == nil {
				*names = append(*names, name)
			} else if !errors.Is(err, fs.ErrNotExist) {
				return errors.Join(err, os.Remove(dir))
			}
		}
	}
	note, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err := config.WriteFileAtomic(filepath.Join(dir, swapNote), note, 0o600); err != nil {
		return errors.Join(err, os.RemoveAll(dir))
	}
	for _, dirs := range [][2]string{{home, dir}, {from, home}} {
		for _, name := range moved {
			if err := rename(filepath.Join(dirs[0], name), filepath.Join(dirs[1], name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return errors.Join(err, takeBack(home, dir))
			}
		}
	}
	// From here on it is done.
	if err := os.Rename(dir, kept); err != nil {
		return errors.Join(err, takeBack(home, dir))
	}
	return os.Remove(filepath.Join(kept, swapNote))
}

// takeBack undoes what an import did of its moves that has its note in dir.
func takeBack(home, dir string) error {
	note, err := os.ReadFile(filepath.Join(dir, swapNote))
	if errors.Is(err, fs.ErrNotExist) {
		// It ended before its first move.
		return os.Remove(dir)
	}
	if err != nil {
		return err
	}
	var state swapState
	if err := json.Unmarshal(note, &state); err != nil {
		return fmt.Errorf("read what an import did: %w", err)
	}
	if err := os.MkdirAll(state.From, 0o700); err != nil {
		return err
	}
	for _, name := range slices.Backward(moved) {
		here, own := filepath.Join(home, name), filepath.Join(dir, name)
		taken, err := exists(own)
		if err != nil {
			return err
		}
		if !taken && slices.Contains(state.Had, name) {
			// Its turn had not come yet.
			continue
		}
		// What is here came from there, unless it is still there: a daemon that starts writes settings where it finds none.
		if waits, err := exists(filepath.Join(state.From, name)); err != nil {
			return err
		} else if !waits && slices.Contains(state.Brings, name) {
			if err := os.Rename(here, filepath.Join(state.From, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		if taken {
			if err := os.Rename(own, here); err != nil {
				return err
			}
		}
	}
	if err := os.Remove(filepath.Join(dir, swapNote)); err != nil {
		return err
	}
	return os.Remove(dir)
}

func exists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Recover takes back an import, or the undoing of one, that ended half way, as after a power failure, and reports whether there was any. The caller holds the home directory's instance lock and reads the settings anew when it did.
func Recover(home string) (bool, error) {
	dirs, err := filepath.Glob(filepath.Join(home, "backups", swapPrefix+"*"))
	for _, dir := range dirs {
		if err := takeBack(home, dir); err != nil {
			return true, fmt.Errorf("an import of data was cut short and could not be taken back, the data from before it is in %s: %w", dir, err)
		}
	}
	if len(dirs) > 0 {
		// What was unpacked has keys in it.
		err = errors.Join(err, removeLeftovers(home, importDir, 0))
	}
	return len(dirs) > 0, err
}
