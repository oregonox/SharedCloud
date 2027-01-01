// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"cmp"
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Keeps what was deleted from the phone for a while because Android has no trash
// for files. Other systems have their own one, and so do most clouds.
//
// Files with a path stay on the same volume, so this is fast and needs no
// space. Everything else has to be copied to the private folder of the app.

const (
	trashName = ".MesDrives-corbeille"
	trashTime = 30 * 24 * time.Hour
	// Next to the folder "files", which contains what was deleted.
	trashInfoName = "info.json"
)

const errTrash = clearError("Impossible de mettre cet élément dans la corbeille, par exemple par manque de place. Pour le supprimer quand même, choisissez « Supprimer définitivement ».")

type trashInfo struct {
	// Where it was.
	ID      string `json:"id"`
	Deleted int64  `json:"deleted"`
}

type trashItem struct {
	// Where it is now, with its old name.
	Item
	// The folder of this item in the trash.
	Key     string `json:"key"`
	Origin  string `json:"origin"`
	Deleted int64  `json:"deleted"`
}

type trash struct {
	app   *App
	mutex sync.Mutex
}

func (t *trash) enabled() bool { return !t.app.downloads }

// Files that were copied are in the last one.
func (t *trash) dirs() []string {
	dirs := []string{}
	for _, root := range t.volumes() {
		dirs = append(dirs, childID(root, trashName))
	}
	return append(dirs, t.private())
}

func (t *trash) private() string { return filepath.ToSlash(filepath.Join(t.app.dir, "trash")) }

func (t *trash) volumes() []string {
	roots := []string{}
	if d, _, err := t.app.device(); err == nil {
		for _, place := range d.Places {
			if isLocal(place.ID) && !isDocument(place.ID) {
				roots = append(roots, place.ID)
			}
		}
	}
	return roots
}

// The most specific volume that contains something, or nothing.
func (t *trash) volumeOf(id string) string {
	found := ""
	for _, root := range t.volumes() {
		if isInside(id, root) && len(root) > len(found) {
			found = root
		}
	}
	return found
}

// A new folder that contains the folder "files".
func newTrashFolder(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// Galleries must not show what is in there.
	if file, err := os.OpenFile(path.Join(dir, ".nomedia"), os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		file.Close()
	}
	for i := time.Now().UnixMilli(); ; i++ {
		key := path.Join(dir, strconv.FormatInt(i, 10))
		if err := os.Mkdir(key, 0o700); os.IsExist(err) {
			continue
		} else if err != nil {
			return "", err
		}
		return key, os.Mkdir(path.Join(key, "files"), 0o700)
	}
}

func writeTrashInfo(key string, info trashInfo) error {
	data, err := json.Marshal(info)
	if err != nil {
		return err
	}
	return writeFile(path.Join(key, trashInfoName), data)
}

// Move something to the trash. This returns its key.
func (t *trash) add(id string) (string, error) {
	t.mutex.Lock()
	defer t.mutex.Unlock()

	item, err := statLocal(id)
	if err != nil {
		return "", err
	}
	if !isPlainName(item.Name) {
		return "", errName
	}
	info := trashInfo{id, time.Now().UnixMilli()}

	if root := t.volumeOf(id); root != "" {
		key, err := newTrashFolder(childID(root, trashName))
		if err == nil {
			// Without this, nobody would know what the file is.
			if err = writeTrashInfo(key, info); err == nil {
				err = os.Rename(id, path.Join(key, "files", item.Name))
			}
			if err != nil {
				// Only removes empty folders.
				os.Remove(path.Join(key, trashInfoName))
				os.Remove(path.Join(key, "files"))
				os.Remove(key)
			}
		}
		if err != nil {
			return "", errTrash
		}
		return key, nil
	}

	key, err := newTrashFolder(t.private())
	if err != nil {
		return "", errTrash
	}
	if err = copyOut(item, path.Join(key, "files", item.Name)); err == nil {
		err = writeTrashInfo(key, info)
	}
	if err != nil {
		os.RemoveAll(key)
		return "", errTrash
	}
	if err := removeDevice(id, t.app); err != nil {
		// It is still there, at least partially, so keep the copy of a folder.
		if !item.Dir {
			os.RemoveAll(key)
		}
		return "", err
	}
	return key, nil
}

func removeDevice(id string, app *App) error {
	if isDocument(id) {
		return documents.Delete(id)
	}
	return app.host.Delete(filepath.FromSlash(id))
}

// Names of documents can be anything, but this must stay in the same folder.
func isPlainName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

// Copy a file or a folder from the device to a path.
func copyOut(item Item, target string) error {
	if item.Dir {
		if err := os.Mkdir(target, 0o700); err != nil {
			return err
		}
		items, err := listLocal(item.ID)
		if err != nil {
			return err
		}
		for _, child := range items {
			if !isPlainName(child.Name) {
				return errName
			}
			if err := copyOut(child, path.Join(target, child.Name)); err != nil {
				return err
			}
		}
		return nil
	}
	if err := copyLocalFile(item.ID, target, item.Size); err != nil {
		return err
	}
	if item.Modified > 0 {
		setModified(target, item.Modified)
	}
	return nil
}

// The target must not exist yet.
func copyLocalFile(id string, target string, size int64) error {
	in, err := openLocal(id)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := createLocal(target)
	if err != nil {
		return err
	}
	written, err := io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil && size >= 0 && written != size {
		err = errChanged
	}
	if err != nil {
		removeLocal(target)
	}
	return err
}

// Everything in the trash, starting with what was deleted last.
func (t *trash) list() []trashItem {
	found := []trashItem{}
	if !t.enabled() {
		return found
	}
	for _, dir := range t.dirs() {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if item, ok := readTrash(path.Join(dir, entry.Name())); entry.IsDir() && ok {
				found = append(found, item)
			}
		}
	}
	slices.SortFunc(found, func(a, b trashItem) int {
		return cmp.Or(cmp.Compare(b.Deleted, a.Deleted), cmp.Compare(b.Key, a.Key))
	})
	return found
}

func readTrash(key string) (trashItem, bool) {
	var info trashInfo
	data, err := os.ReadFile(path.Join(key, trashInfoName))
	if err != nil || json.Unmarshal(data, &info) != nil {
		return trashItem{}, false
	}
	items, err := listLocal(path.Join(key, "files"))
	if err != nil || len(items) != 1 {
		return trashItem{}, false
	}
	item := trashItem{items[0], key, info.ID, info.Deleted}
	// It was hidden before too, but that's not important here.
	item.Hidden = false
	return item, true
}

// The entries with these keys. Keys are paths, so never use them without this.
func (t *trash) find(keys []string) []trashItem {
	return slices.DeleteFunc(t.list(), func(item trashItem) bool { return !slices.Contains(keys, item.Key) })
}

// Delete what was there for long enough.
func (t *trash) expire() {
	if !t.enabled() {
		return
	}
	t.mutex.Lock()
	defer t.mutex.Unlock()
	for _, item := range t.list() {
		if time.Since(time.UnixMilli(item.Deleted)) > trashTime {
			os.RemoveAll(item.Key)
		}
	}
}

func (t *trash) remove(keys []string) []transferFailure {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	failures := []transferFailure{}
	for _, item := range t.find(keys) {
		if err := os.RemoveAll(item.Key); err != nil {
			failures = append(failures, transferFailure{item.Name, friendly(err)})
		}
	}
	return failures
}

func (t *trash) restore(keys []string) []transferFailure {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	failures := []transferFailure{}
	for _, item := range t.find(keys) {
		id, err := t.restoreItem(item)
		if err != nil {
			failures = append(failures, transferFailure{item.Name, friendly(err)})
			continue
		}
		t.app.backup.forgetCopied(id)
		t.app.changed(id)
	}
	return failures
}

func (t *trash) restoreItem(item trashItem) (string, error) {
	id := item.Origin
	// Other apps could have changed the information about it.
	isSafe := isLocal(id) && !isRoot(id) && !strings.Contains(id+"/", "/../") && !strings.Contains(id+"/", "/./")
	if !isSafe || !isDocument(id) && t.volumeOf(id) == "" {
		return "", clearError("MesDrives n'a plus accès au dossier d'origine. Redonnez cet accès dans les paramètres, puis réessayez.")
	}
	parent := parentID(id)
	if err := ensureLocalDir(parent); err != nil {
		if isDocument(id) {
			return "", clearError("Le dossier d'origine n'est plus accessible. Redonnez cet accès dans les paramètres, puis réessayez.")
		}
		return "", err
	}
	items, err := listLocal(parent)
	if err != nil {
		return "", err
	}
	name := uniqueFileName(item.Name, item.Dir, func(name string) bool {
		return slices.ContainsFunc(items, func(other Item) bool { return strings.EqualFold(other.Name, name) })
	})
	target := childID(parent, name)

	err = errNotDirectly
	if !isDocument(target) {
		err = os.Rename(item.ID, target)
	}
	if err != nil {
		if err := copyBack(item.Item, target); err != nil {
			return "", err
		}
	}
	return target, os.RemoveAll(item.Key)
}

func ensureLocalDir(id string) error {
	if item, err := statLocal(id); err == nil {
		if !item.Dir {
			return errTypeConflict
		}
		return nil
	} else if isRoot(id) || parentID(id) == id {
		return err
	}
	if err := ensureLocalDir(parentID(id)); err != nil {
		return err
	}
	return mkdirLocal(id)
}

// Copy a file or a folder with a path to anywhere on the device.
func copyBack(item Item, target string) error {
	if !item.Dir {
		err := copyLocalFile(item.ID, target, item.Size)
		if err == nil && !isDocument(target) {
			setModified(target, item.Modified)
		}
		return err
	}
	if err := mkdirLocal(target); err != nil {
		return err
	}
	items, err := listLocal(item.ID)
	if err != nil {
		return err
	}
	for _, child := range items {
		if err := copyBack(child, childID(target, child.Name)); err != nil {
			return err
		}
	}
	return nil
}

type deletion struct {
	Failures []transferFailure `json:"failures"`
	// What can be restored.
	Trashed []string `json:"trashed"`
}

func (a *App) delete(ids []string, forever bool) deletion {
	result := deletion{[]transferFailure{}, []string{}}
	for _, id := range ids {
		err := a.checkNotPlace(id)
		if err == nil && isLocal(id) && !forever && a.trash.enabled() {
			var key string
			if key, err = a.trash.add(id); err == nil {
				result.Trashed = append(result.Trashed, key)
			}
		} else if err == nil {
			err = a.remove(id)
		}
		if err != nil {
			result.Failures = append(result.Failures, transferFailure{nameOf(id), friendly(err)})
		} else {
			a.wasDeleted(id)
		}
	}
	a.changed(ids...)
	return result
}

func (a *App) wasDeleted(id string) {
	a.opened.deleted(id)
	a.deleted(id)
	if s := a.currentSearch(); s != nil {
		s.rb.Remove(id)
	}
}
