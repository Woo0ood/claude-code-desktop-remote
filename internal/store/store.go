// Package store reads and atomically replaces JSON data files.
package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"ccdr/internal/platform"
)

func ReadJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

// WriteJSON atomically replaces a file in an existing directory.
func WriteJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return err
	}

	unlock := lockPath(path)
	defer unlock()
	return platform.Current().SafeWrite(path, data)
}

type pathLock struct {
	mu    sync.Mutex
	users int
}

var (
	locksMu sync.Mutex
	locks   = make(map[string]*pathLock)
)

func lockPath(path string) func() {
	locksMu.Lock()
	lock := locks[path]
	if lock == nil {
		lock = &pathLock{}
		locks[path] = lock
	}
	lock.users++
	locksMu.Unlock()

	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()

		locksMu.Lock()
		lock.users--
		if lock.users == 0 {
			delete(locks, path)
		}
		locksMu.Unlock()
	}
}
