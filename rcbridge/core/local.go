// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Files on the device. They normally have a path. The ones of documents don't,
// but everything else in the app doesn't have to know that.

// Set if the device has folders without a path. There is only one App.
var documents Documents

func isDocument(id string) bool {
	return documents != nil && strings.HasPrefix(id, "//")
}

func documentItem(data string, err error) (Item, error) {
	var item Item
	if err == nil {
		err = json.Unmarshal([]byte(data), &item)
	}
	return item, err
}

func isHiddenName(name string) bool {
	return strings.HasPrefix(name, ".")
}

func localItem(dir string, info fs.FileInfo) Item {
	id := childID(dir, info.Name())
	hidden, created := fileDetails(info)

	item := Item{
		ID:       id,
		Name:     info.Name(),
		Dir:      info.IsDir(),
		Size:     info.Size(),
		Modified: info.ModTime().UnixMilli(),
		Created:  created,
		Hidden:   hidden || isHiddenName(info.Name()),
	}

	if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		// Folders that are synchronized by other programs are irregular too, but
		// they aren't links.
		_, err := os.Readlink(filepath.FromSlash(id))
		item.link = err == nil

		if target, err := os.Stat(filepath.FromSlash(id)); err == nil {
			item.Dir = target.IsDir()
			item.Size = target.Size()
			item.Modified = target.ModTime().UnixMilli()
		}
	}
	if item.Dir {
		item.Size = -1
	}
	return item
}

func statLocal(id string) (Item, error) {
	if isDocument(id) {
		return documentItem(documents.Stat(id))
	}
	info, err := os.Lstat(filepath.FromSlash(id))
	if err != nil {
		return Item{}, err
	}
	item := localItem(parentID(id), info)
	item.ID = id
	return item, nil
}

func listLocal(dir string) ([]Item, error) {
	if isDocument(dir) {
		data, err := documents.List(dir)
		if err != nil {
			return nil, err
		}
		var all []Item
		if err := json.Unmarshal([]byte(data), &all); err != nil {
			return nil, err
		}
		items := make([]Item, 0, len(all))
		for _, item := range all {
			if !isTempName(item.Name) && item.Name != trashName {
				item.Hidden = isHiddenName(item.Name)
				items = append(items, item)
			}
		}
		return items, nil
	}

	entries, err := os.ReadDir(filepath.FromSlash(dir))
	if err != nil {
		return nil, err
	}

	items := make([]Item, 0, len(entries))
	for _, entry := range entries {
		if isTempName(entry.Name()) || entry.Name() == trashName {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			// It was deleted just now.
			continue
		}
		items = append(items, localItem(dir, info))
	}
	return items, nil
}

func mkdirLocal(id string) error {
	if isDocument(id) {
		return documents.CreateDir(id)
	}
	return os.Mkdir(filepath.FromSlash(id), 0o777)
}

func openLocal(id string) (*os.File, error) {
	if isDocument(id) {
		fd, err := documents.OpenRead(id)
		return fileFromDescriptor(fd, id, err)
	}
	return os.Open(filepath.FromSlash(id))
}

// The file must not exist yet.
func createLocal(id string) (*os.File, error) {
	if isDocument(id) {
		fd, err := documents.Create(id)
		return fileFromDescriptor(fd, id, err)
	}
	return os.OpenFile(filepath.FromSlash(id), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
}

func fileFromDescriptor(fd int, id string, err error) (*os.File, error) {
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), id)
	if file == nil {
		return nil, os.ErrInvalid
	}
	return file, nil
}

func readLocal(id string, limit int64) ([]byte, error) {
	file, err := openLocal(id)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, errTooLarge
	}
	return data, err
}

// Move a file or a folder. Existing files are replaced in a single step, except
// if they don't have a path. The caller must ensure that there aren't any then.
func moveLocal(id string, target string) error {
	if isDocument(id) || isDocument(target) {
		if parentID(id) != parentID(target) {
			return errNotDirectly
		}
		return documents.Rename(id, nameOf(target))
	}
	return os.Rename(filepath.FromSlash(id), filepath.FromSlash(target))
}

// Delete a file or an empty folder.
func removeLocal(id string) error {
	if isDocument(id) {
		return documents.Delete(id)
	}
	return os.Remove(filepath.FromSlash(id))
}

func setModified(path string, modified int64) {
	// This is not important enough for failing.
	t := time.UnixMilli(modified)
	os.Chtimes(path, t, t)
}

// The same file can be reachable in several ways.
func isSameLocalFile(id string, other string) bool {
	a, err := openLocal(id)
	if err != nil {
		return false
	}
	defer a.Close()
	b, err := openLocal(other)
	if err != nil {
		return false
	}
	defer b.Close()

	infoA, errA := a.Stat()
	infoB, errB := b.Stat()
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}
