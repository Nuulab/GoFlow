package connect

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// fileStamp identifies a version of the store file.
type fileStamp struct {
	mod  time.Time
	size int64
}

func statStamp(path string) (fileStamp, error) {
	st, err := os.Stat(path)
	if err != nil {
		return fileStamp{}, err
	}
	return fileStamp{mod: st.ModTime(), size: st.Size()}, nil
}

// mutate applies fn to the in-memory state and persists it. With a store
// file it holds an exclusive file lock, reloads the file first (so changes
// made by other processes are kept) and writes atomically.
func (m *Manager) mutate(fn func() error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.storePath == "" {
		return fn()
	}
	if err := os.MkdirAll(filepath.Dir(m.storePath), 0o755); err != nil {
		return err
	}
	unlock, err := lockFile(m.storePath+".lock", true)
	if err != nil {
		return fmt.Errorf("connect: lock store: %w", err)
	}
	defer unlock()

	if err := m.reloadLocked(); err != nil && !errors.Is(err, os.ErrNotExist) {
		m.loadErr = err
		return fmt.Errorf("connect: store %s is unreadable, refusing to overwrite it: %w", m.storePath, err)
	}
	m.loadErr = nil
	if err := fn(); err != nil {
		return err
	}
	return m.saveLocked()
}

// refresh reloads the store file if it changed since it was last read.
// Errors keep the current in-memory state.
func (m *Manager) refresh() {
	if m.storePath == "" {
		return
	}
	stamp, err := statStamp(m.storePath)
	if err != nil {
		return
	}
	m.mu.RLock()
	same := stamp == m.loadedStamp
	m.mu.RUnlock()
	if same {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	unlock, err := lockFile(m.storePath+".lock", false)
	if err != nil {
		return
	}
	defer unlock()
	if err := m.reloadLocked(); err != nil && !errors.Is(err, os.ErrNotExist) {
		m.loadErr = err
	}
}

// reloadLocked replaces the in-memory state with the store file contents.
// m.mu must be held.
func (m *Manager) reloadLocked() error {
	stamp, err := statStamp(m.storePath)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(m.storePath)
	if err != nil {
		return err
	}
	var snap stateSnapshot
	if len(data) > 0 {
		if err := json.Unmarshal(data, &snap); err != nil {
			return fmt.Errorf("parse %s: %w", m.storePath, err)
		}
	}
	m.connectors = orEmpty(snap.Connectors)
	m.installations = orEmpty(snap.Installations)
	m.links = orEmpty(snap.Links)
	m.triggers = orEmpty(snap.Triggers)
	m.loadedStamp = stamp
	m.loadErr = nil
	return nil
}

func orEmpty[V any](mp map[string]V) map[string]V {
	if mp == nil {
		return make(map[string]V)
	}
	return mp
}

// saveLocked writes the state atomically (temp file + rename). m.mu and the
// file lock must be held.
func (m *Manager) saveLocked() error {
	if m.storePath == "" {
		return nil
	}
	dir := filepath.Dir(m.storePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	snap := stateSnapshot{
		Connectors:    m.connectors,
		Installations: m.installations,
		Links:         m.links,
		Triggers:      m.triggers,
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(m.storePath)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, m.storePath); err != nil {
		cleanup()
		return err
	}
	if stamp, err := statStamp(m.storePath); err == nil {
		m.loadedStamp = stamp
	}
	return nil
}
