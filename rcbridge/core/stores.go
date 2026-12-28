// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"errors"
	"path/filepath"
	"strings"

	"rcbridge"
)

// Item is a file or a folder on the device or in a cloud.
type Item struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
	// This is negative if it is unknown.
	Size int64 `json:"size"`
	// These are 0 if they are unknown.
	Modified int64 `json:"modified"`
	Created  int64 `json:"created,omitempty"`
	Hidden   bool  `json:"hidden,omitempty"`

	// Links to other folders. Following them could copy or delete too much.
	link bool
}

func listCloud(dir string) ([]Item, error) {
	var rbErr rcbridge.RbError
	list := rcbridge.RbDocListDir(dir, &rbErr)
	if list == nil {
		return nil, rbErr.AsError()
	}

	items := make([]Item, 0, list.Size())
	for i := range list.Size() {
		entry := list.Get(i)
		item := Item{
			ID:       entry.Doc,
			Name:     entry.Name,
			Dir:      entry.Mode&0o170000 == 0o040000,
			Size:     entry.Size,
			Modified: entry.ModTime,
			Hidden:   isHiddenName(entry.Name),
		}
		if item.Dir {
			item.Size = -1
		}
		items = append(items, item)
	}
	return items, nil
}

func list(dir string) ([]Item, error) {
	if isLocal(dir) {
		return listLocal(dir)
	}
	return listCloud(dir)
}

// The next listing includes changes that were not made by the VFS.
func forget(dir string) {
	if !isLocal(dir) {
		rcbridge.RbDocForgetDir(dir)
	}
}

func checkName(parent string, name string) error {
	if isLocal(parent) && !isValidLocalName(name) || !isValidName(name) {
		return errName
	}
	return nil
}

// Names that only differ in their case are confusing, even where they work.
func checkNewName(parent string, name string, except string) error {
	if err := checkName(parent, name); err != nil {
		return err
	}
	items, err := list(parent)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.ID != except && strings.EqualFold(item.Name, name) {
			return errExists
		}
	}
	return nil
}

// The caller must ensure that the name does not exist yet.
func createDir(parent string, name string) (Item, error) {
	item := Item{ID: childID(parent, name), Name: name, Dir: true, Size: -1}
	if isLocal(parent) {
		return item, mkdirLocal(item.ID)
	}

	var rbErr rcbridge.RbError
	if !rcbridge.RbDocMkdir(item.ID, 0o777, &rbErr) {
		return item, rbErr.AsError()
	}
	return item, nil
}

// The caller must ensure that the name does not exist yet.
func rename(id string, name string) (string, error) {
	target := childID(parentID(id), name)
	if isLocal(id) {
		return target, moveLocal(id, target)
	}

	var rbErr rcbridge.RbError
	if !rcbridge.RbDocRename(id, target, &rbErr) {
		return target, rbErr.AsError()
	}
	return target, nil
}

// Delete a file or a folder with everything in it.
func (a *App) remove(id string) error {
	if isRoot(id) {
		// Nothing in the app does this, but it would be a disaster.
		return errors.New("refusing to delete a whole place")
	}
	if isLocal(id) {
		if isDocument(id) {
			return documents.Delete(id)
		}
		return a.host.Delete(filepath.FromSlash(id))
	}
	return removeFromCloud(id)
}

func removeFromCloud(id string) error {
	var rbErr rcbridge.RbError
	if !rcbridge.RbDocRemove(id, true, &rbErr) {
		if err := rbErr.AsError(); !isNotFound(err) {
			return err
		}
	}
	return nil
}

// Get the creation dates of the files in a folder of a cloud.
func listCreated(dir string) (map[string]int64, error) {
	dates := map[string]int64{}
	if isLocal(dir) {
		return dates, nil
	}

	var rbErr rcbridge.RbError
	list := rcbridge.RbDocListCreated(dir, &rbErr)
	if list == nil {
		return nil, rbErr.AsError()
	}
	for i := range list.Size() {
		created := list.Get(i)
		dates[created.Doc] = created.Time
	}
	return dates, nil
}
