// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package rcbridge

import (
	goSync "sync"
	"syscall"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config"
	"github.com/rclone/rclone/fs/config/configfile"
	"github.com/rclone/rclone/vfs"
)

// rclone only has a single global config path and password. Importing and
// exporting requires temporarily changing them, but backends can save refreshed
// tokens at any time. All accesses to the config go through this storage, so
// nothing else can read or write the config while they are changed.
type lockedStorage struct {
	mu    goSync.Mutex
	inner *configfile.Storage
}

var configStorage *lockedStorage

// Must be called after the config path is initialized.
func installConfigStorage() {
	configStorage = &lockedStorage{inner: &configfile.Storage{}}
	config.SetData(configStorage)
}

func (s *lockedStorage) GetSectionList() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.GetSectionList()
}

func (s *lockedStorage) HasSection(section string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.HasSection(section)
}

func (s *lockedStorage) DeleteSection(section string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inner.DeleteSection(section)
}

func (s *lockedStorage) GetKeyList(section string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.GetKeyList(section)
}

func (s *lockedStorage) GetValue(section string, key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.GetValue(section, key)
}

func (s *lockedStorage) SetValue(section string, key string, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inner.SetValue(section, key, value)
}

func (s *lockedStorage) DeleteKey(section string, key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.DeleteKey(section, key)
}

func (s *lockedStorage) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.Load()
}

func (s *lockedStorage) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.Save()
}

func (s *lockedStorage) Serialize() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.Serialize()
}

type configLocation struct {
	path     string
	password string
}

func (l configLocation) use() error {
	if err := config.SetConfigPath(l.path); err != nil {
		return err
	}
	if l.password == "" {
		config.ClearConfigPassword()
		return nil
	}
	return config.SetConfigPassword(l.password)
}

// withLocation runs block with another config path and password and then
// switches back to the app's own config. The lock must be held.
func withLocation(other configLocation, own configLocation, block func() error) error {
	err := other.use()
	if err == nil {
		err = block()
	}
	if ownErr := own.use(); ownErr != nil {
		return ownErr
	}
	return err
}

func (s *lockedStorage) importFrom(source configLocation, own configLocation) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// The current config is left untouched until everything else has succeeded.
	imported := &configfile.Storage{}

	err := withLocation(source, own, func() error {
		if err := imported.Load(); err != nil {
			return err
		}
		return migrateConfig(imported)
	})
	if err != nil {
		return err
	}

	if err := imported.Save(); err != nil {
		return err
	}
	s.inner = imported

	return nil
}

func (s *lockedStorage) exportTo(target configLocation, own configLocation) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// rclone reloads the config from the disk after the path was changed, so
	// make sure that it's up to date.
	if err := s.inner.Save(); err != nil {
		return err
	}

	return withLocation(target, own, s.inner.Save)
}

// RbConfigImport replaces the config with another config file. The current
// config is left untouched if this fails.
func RbConfigImport(path string, password string, ownPath string, ownPassword string, errOut *RbError) bool {
	err := configStorage.importFrom(
		configLocation{path, password}, configLocation{ownPath, ownPassword})
	if err != nil {
		assignError(errOut, err, syscall.EIO)
		return false
	}

	RbCacheClearAll(true)

	return true
}

// RbConfigExport writes a copy of the config.
func RbConfigExport(path string, password string, ownPath string, ownPassword string, errOut *RbError) bool {
	err := configStorage.exportTo(
		configLocation{path, password}, configLocation{ownPath, ownPassword})
	if err != nil {
		assignError(errOut, err, syscall.EIO)
		return false
	}

	return true
}

var (
	// Held for reading during VFS operations and for writing when deleting VFS
	// instances that are not used by anything.
	vfsUseLock goSync.RWMutex

	openFilesLock goSync.Mutex
	openFiles     = make(map[*vfs.VFS]int)
)

func trackOpenFile(v *vfs.VFS, change int) {
	openFilesLock.Lock()
	defer openFilesLock.Unlock()

	openFiles[v] += change
	if openFiles[v] <= 0 {
		delete(openFiles, v)
	}
}

func hasOpenFiles(v *vfs.VFS) bool {
	openFilesLock.Lock()
	defer openFilesLock.Unlock()

	return openFiles[v] > 0
}

// RbCacheClearIdle deletes the local copies of files for all remotes where there
// are no open files and no pending uploads. This returns whether there is
// something left that could not be deleted yet.
func RbCacheClearIdle() bool {
	// Never wait because that would block everything else.
	if !vfsUseLock.TryLock() {
		return true
	}
	defer vfsUseLock.Unlock()

	vfsLock.Lock()
	defer vfsLock.Unlock()

	remaining := false

	for remote, v := range vfsInstances {
		if hasOpenFiles(v) || v.Busy() {
			remaining = true
			continue
		}

		fs.Logf(remote, "Deleting idle VFS cache")
		v.Shutdown()
		if err := v.CleanUp(); err != nil {
			fs.Errorf(remote, "Failed to delete VFS cache: %v", err)
		}
		delete(vfsInstances, remote)
	}

	return remaining
}
