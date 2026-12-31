// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"rcbridge"
)

const (
	watchInterval = 2 * time.Second
	// For problems that may need the user's help.
	saveRetry = time.Minute
)

// A file from a cloud that was opened with another program. It has to be on the
// PC for that. Changes are sent back to the cloud.
type openedFile struct {
	Doc  string `json:"doc"`
	Path string `json:"path"`
	// What was last known to be the same in both places.
	Size          int64 `json:"size"`
	Modified      int64 `json:"modified"`
	CloudSize     int64 `json:"cloudSize"`
	CloudModified int64 `json:"cloudModified"`

	// The state when it was last checked.
	seenSize     int64
	seenModified int64
	retryAt      time.Time
	// Opened since the app was started. Older files are deleted at the start.
	inUse  bool
	failed bool
}

type opened struct {
	app  *App
	dir  string
	list string

	// Held while downloading or saving.
	work  sync.Mutex
	mutex sync.Mutex
	files []*openedFile
	stop  chan struct{}
	ended chan struct{}
}

func newOpened(app *App) *opened {
	return &opened{
		app:   app,
		dir:   filepath.Join(app.dir, "Ouverts"),
		list:  filepath.Join(app.dir, "ouverts.bin"),
		stop:  make(chan struct{}),
		ended: make(chan struct{}),
	}
}

// Continue with the files that could not be saved or deleted the last time.
func (o *opened) load() {
	if data, err := os.ReadFile(o.list); err == nil {
		if data, err = o.app.host.Unprotect(data); err == nil {
			json.Unmarshal(data, &o.files)
		}
	}
	for _, file := range o.files {
		file.seenSize, file.seenModified = file.Size, file.Modified
	}
}

// The names may come from an encrypted folder. The mutex must be held.
func (o *opened) store() {
	data, err := json.Marshal(o.files)
	if err != nil {
		return
	}
	if data, err = o.app.host.Protect(data); err == nil {
		writeFile(o.list, data)
	}
}

func (o *opened) loop() {
	defer close(o.ended)
	// Files that were not changed are not needed anymore.
	o.check()
	o.clean(false)

	ticker := time.NewTicker(watchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-o.stop:
			return
		case <-ticker.C:
			o.check()
		}
	}
}

func (o *opened) snapshot() []*openedFile {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	return append([]*openedFile(nil), o.files...)
}

func localState(path string) (size int64, modified int64, err error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, 0, err
	}
	return info.Size(), info.ModTime().UnixMilli(), nil
}

// Some programs don't let anybody else read a file while they are using it.
func isLocked(path string) bool {
	file, err := os.Open(path)
	if err == nil {
		file.Close()
	}
	return err != nil
}

func (f *openedFile) isChanged() bool {
	size, modified, err := localState(f.Path)
	// Some programs delete the old file for a moment.
	return err == nil && (size != f.Size || modified != f.Modified)
}

// Whether there are changes that aren't in the cloud yet.
func (o *opened) hasChanges() bool {
	for _, file := range o.snapshot() {
		if file.isChanged() {
			return true
		}
	}
	return false
}

// Download a file and return where it is. The bool is false if changes can't be
// sent back.
func (o *opened) get(doc string) (string, bool, error) {
	o.work.Lock()
	defer o.work.Unlock()

	// Only if the cloud doesn't answer. The next time, this is replaced by the
	// file of the cloud.
	useCopy := o.app.NeedsCopy(doc)
	info := &rcbridge.RbFileInfo{Size: -1}
	if !useCopy {
		var err error
		if info, err = rcbridge.RbDocFileInfo(context.Background(), doc); err != nil {
			return "", false, err
		}
	}

	for _, file := range o.snapshot() {
		if file.Doc != doc {
			continue
		}
		if _, err := os.Stat(file.Path); err != nil {
			o.drop(file)
			continue
		}
		// Use it again, especially if it has changes.
		if file.isChanged() || useCopy || info.Size == file.CloudSize && info.ModTime == file.CloudModified {
			file.inUse = true
			return file.Path, file.CloudSize >= 0, nil
		}
		if os.Remove(file.Path) != nil {
			return "", false, clearError("Une ancienne version de ce fichier est encore ouverte. Fermez-la, puis réessayez.")
		}
		o.drop(file)
	}

	dir := filepath.Join(o.dir, randomID())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", false, err
	}
	path := filepath.Join(dir, toLocalName(nameOf(doc)))

	if err := o.app.Download(doc, path); err != nil {
		os.RemoveAll(dir)
		return "", false, err
	}

	file := &openedFile{Doc: doc, Path: path, CloudSize: info.Size, CloudModified: info.ModTime, inUse: true}
	// The size of Google Docs is unknown because they are converted, which only
	// works in one direction. Copies can't be sent back either.
	editable := info.Size >= 0
	var err error
	if editable && info.ModTime > 0 {
		setModified(path, info.ModTime)
	} else if !editable {
		os.Chmod(path, 0o400)
	}
	if file.Size, file.Modified, err = localState(path); err != nil {
		return "", false, err
	}
	file.seenSize, file.seenModified = file.Size, file.Modified

	o.mutex.Lock()
	defer o.mutex.Unlock()
	o.files = append(o.files, file)
	o.store()
	return path, editable, nil
}

func (o *opened) drop(file *openedFile) {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	for i := range o.files {
		if o.files[i] == file {
			o.files = append(o.files[:i], o.files[i+1:]...)
			break
		}
	}
	os.Remove(filepath.Dir(file.Path))
	o.store()
}

// Send everything that was changed to the cloud.
func (o *opened) check() {
	o.work.Lock()
	defer o.work.Unlock()

	for _, file := range o.snapshot() {
		size, modified, err := localState(file.Path)
		if err != nil || size == file.Size && modified == file.Modified {
			continue
		}
		// Wait until the program has finished writing.
		if size != file.seenSize || modified != file.seenModified {
			file.seenSize, file.seenModified = size, modified
			continue
		}
		if time.Now().Before(file.retryAt) || isLocked(file.Path) {
			continue
		}

		if err := o.save(file, size, modified); err != nil {
			file.retryAt = time.Now().Add(saveRetry)
			if !file.failed {
				file.failed = true
				o.app.emit("saved", params{"name": nameOf(file.Doc), "error": friendly(err)})
			}
		}
	}
}

func (o *opened) save(file *openedFile, size int64, modified int64) error {
	ctx := context.Background()
	o.mutex.Lock()
	doc := file.Doc
	o.mutex.Unlock()
	conflict := false

	info, err := rcbridge.RbDocFileInfo(ctx, doc)
	if err != nil && !isNotFound(err) {
		return err
	}
	if err == nil && (info.Size != file.CloudSize || info.ModTime != file.CloudModified) {
		// Somebody else has changed it too. Keep both.
		conflict = true
		items, err := listCloud(parentID(doc))
		if err != nil {
			return err
		}
		names := newTargetNames(parentID(doc), items)
		base, ext := nameOf(doc), ""
		if e := filepath.Ext(base); e != "" && e != base {
			base, ext = base[:len(base)-len(e)], e
		}
		doc = childID(parentID(doc), names.unique(base+" (modifié sur ce PC)"+ext, false))
	}

	transfer := rcbridge.RbNewTransfer()
	defer transfer.Cancel()
	if err := transfer.UploadFile(file.Path, doc); err != nil {
		return err
	}
	if info, err = rcbridge.RbDocFileInfo(ctx, doc); err != nil {
		return err
	}

	o.mutex.Lock()
	file.Doc = doc
	// If it was changed again during the upload, this is noticed the next time.
	file.Size, file.Modified = size, modified
	file.CloudSize, file.CloudModified = info.Size, info.ModTime
	file.failed = false
	o.store()
	o.mutex.Unlock()

	forget(parentID(doc))
	o.app.emit("saved", params{"name": nameOf(doc), "dir": parentID(doc), "conflict": conflict})
	o.app.changed(doc)
	return nil
}

// Delete everything that is not needed anymore. Files that are still open can't
// be deleted yet.
func (o *opened) clean(all bool) {
	o.work.Lock()
	defer o.work.Unlock()

	for _, file := range o.snapshot() {
		if file.isChanged() || file.inUse && !all {
			continue
		}
		os.Chmod(file.Path, 0o600)
		if err := os.Remove(file.Path); err == nil || isNotFound(err) {
			o.drop(file)
		}
	}
	o.mutex.Lock()
	defer o.mutex.Unlock()
	if len(o.files) == 0 {
		os.RemoveAll(o.dir)
	}
}

// The file has another name in the cloud now.
func (o *opened) renamed(old string, new string) {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	changed := false
	for _, file := range o.files {
		if file.Doc == old {
			file.Doc = new
		} else if isInside(file.Doc, old) {
			file.Doc = childID(new, file.Doc[len(childID(old, "")):])
		} else {
			continue
		}
		changed = true
	}
	if changed {
		o.store()
	}
}

// The user doesn't need the file anymore.
func (o *opened) deleted(doc string) {
	for _, file := range o.snapshot() {
		if file.Doc == doc || isInside(file.Doc, doc) {
			os.Chmod(file.Path, 0o600)
			os.Remove(file.Path)
			o.drop(file)
		}
	}
}

func (o *opened) close() {
	close(o.stop)
	<-o.ended
	o.clean(true)
}
