//go:build !js

package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	jsonv2 "github.com/go-json-experiment/json"
)

const (
	// swapPrefix begins the name of the folder that holds the replaced data while SwapData is under way.
	swapPrefix = "half-"
	swapNote   = "swap.json"
)

// swapState says how to take back a SwapData that was cut short. It lies in the folder with the replaced data until all of the new data is in place.
type swapState struct {
	// From is the folder that the new data comes from, and Names is what is moved, in this order.
	From  string   `json:"from"`
	Names []string `json:"names"`
	// Had are the names of the home directory's own data, and Brings those of the new data.
	Had    []string `json:"had"`
	Brings []string `json:"brings"`
}

var rename = os.Rename

// SwapData moves names from home to the new folder kept, which is one in home's folder of backups, and those in from to home. When a step fails, it puts everything back; when the process ends in the middle, the next Open does. The caller holds the instance lock.
func SwapData(home, from, kept string, names []string) error {
	dir := filepath.Join(filepath.Dir(kept), swapPrefix+filepath.Base(kept))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	state := swapState{From: from, Names: names}
	for _, side := range []struct {
		at   string
		list *[]string
	}{{home, &state.Had}, {from, &state.Brings}} {
		for _, name := range names {
			there, err := exists(filepath.Join(side.at, name))
			if err != nil {
				return errors.Join(err, os.Remove(dir))
			}
			if there {
				*side.list = append(*side.list, name)
			}
		}
	}
	note, err := jsonv2.Marshal(&state, configJSONMarshalOpts)
	if err == nil {
		err = WriteFileAtomic(filepath.Join(dir, swapNote), note, 0o600)
	}
	if err != nil {
		return errors.Join(err, os.RemoveAll(dir))
	}
	for _, dirs := range [][2]string{{home, dir}, {from, home}} {
		for _, name := range names {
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

// takeBack undoes the moves that a SwapData did which has its note in dir.
func takeBack(home, dir string) error {
	note, err := os.ReadFile(filepath.Join(dir, swapNote))
	if errors.Is(err, fs.ErrNotExist) {
		// It ended before its first move. What else is there is a note that was not finished.
		return os.RemoveAll(dir)
	}
	if err != nil {
		return err
	}
	var state swapState
	if err := jsonv2.Unmarshal(note, &state, configJSONUnmarshalOpts); err != nil {
		return fmt.Errorf("read what was moved: %w", err)
	}
	if err := os.MkdirAll(state.From, 0o700); err != nil {
		return err
	}
	for _, name := range slices.Backward(state.Names) {
		here, own, from := filepath.Join(home, name), filepath.Join(dir, name), filepath.Join(state.From, name)
		taken, err := exists(own)
		if err != nil {
			return err
		}
		if !taken && slices.Contains(state.Had, name) {
			// Its turn had not come yet.
			continue
		}
		// What is here came from there, unless it is still there: an older daemon that starts writes settings where it finds none.
		waits, err := exists(from)
		if err != nil {
			return err
		}
		if !waits && slices.Contains(state.Brings, name) {
			if err := os.Rename(here, from); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		if taken {
			if err := os.Rename(own, here); err != nil {
				return err
			}
		}
	}
	return os.RemoveAll(dir)
}

func exists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// recoverSwap takes back a SwapData that ended half way, as after a power failure. Settings and database belong together, so nothing can be read before.
func recoverSwap(home string) error {
	half := filepath.Join(home, "backups", swapPrefix+"*")
	if dirs, err := filepath.Glob(half); err != nil || len(dirs) == 0 {
		return err
	}
	lock, err := (&Manager{homeDir: home}).AcquireLock()
	if errors.Is(err, ErrDaemonRunning) {
		return errors.New("the data in " + home + " is being replaced: try again when that is done")
	}
	if err != nil {
		return err
	}
	defer lock.Release()
	// It may have ended while this waited for the lock.
	dirs, err := filepath.Glob(half)
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		if err := takeBack(home, dir); err != nil {
			return fmt.Errorf("the data was being replaced when Kaji ended, and this could not be taken back; the data from before is in %s: %w", dir, err)
		}
	}
	return nil
}
