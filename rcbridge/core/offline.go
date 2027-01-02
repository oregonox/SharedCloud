// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rclone/rclone/backend/crypt"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config/configmap"
	"github.com/rclone/rclone/fs/object"

	"rcbridge"
)

// Files of clouds that are kept on the device, so that they can be read without
// a connection. Some of them come from encrypted folders, so the copies are
// encrypted too, also by rclone. Changes are only ever made in the clouds.

const (
	offlineIndex = "liste"

	offlineInterval = 15 * time.Minute
	offlineRetry    = 5 * time.Minute
	// Opening the app more often doesn't check again.
	offlineFreshTime   = 5 * time.Minute
	offlineLoaders     = 3
	offlineMaxFailures = 4
	// The rest of the device still needs some space.
	offlineSpace = 500 << 20

	// How long a cloud may need for telling whether a file was changed.
	offlinePatience = 3 * time.Second
	// How long the answers are remembered.
	offlineLostTime = 30 * time.Second
	offlineSameTime = time.Minute
)

type offlineFile struct {
	ID  string `json:"id"`
	Dir bool   `json:"dir,omitempty"`
	// These show whether it was changed in the cloud. The size is 0 if it is
	// unknown there.
	Size     int64 `json:"size"`
	Modified int64 `json:"modified"`
	// The name of the copy and its real size.
	Copy   string `json:"copy,omitempty"`
	Stored int64  `json:"stored,omitempty"`
}

func (f offlineFile) item() Item {
	name := nameOf(f.ID)
	item := Item{ID: f.ID, Name: name, Dir: f.Dir, Size: f.Stored, Modified: f.Modified, Hidden: isHiddenName(name)}
	if f.Dir {
		item.Size = -1
	}
	return item
}

type offlineItem struct {
	Item
	Parent string `json:"parent"`
	// The size of everything in it.
	Stored int64 `json:"stored"`
	Files  int   `json:"files"`
	// Whether it was complete at least once.
	Ready bool `json:"ready"`
}

type offlineStatus struct {
	Items   []offlineItem `json:"items"`
	Mobile  bool          `json:"mobile"`
	Running bool          `json:"running"`
	Done    int           `json:"done"`
	Todo    int           `json:"todo"`
	// "wifi" or "paused" if something is missing because of that.
	Waiting  string            `json:"waiting"`
	Failures []transferFailure `json:"failures"`
}

type offline struct {
	app    *App
	dir    string
	temp   string
	worker *worker

	mutex    sync.Mutex
	store    fs.Fs
	files    map[string]offlineFile
	stored   time.Time
	status   offlineStatus
	informed time.Time
	held     time.Time
	// Clouds that don't answer and files that are up to date.
	lost map[string]time.Time
	same map[string]time.Time
}

func newOffline(app *App) *offline {
	o := &offline{
		app: app, dir: filepath.Join(app.dir, "horsligne"), temp: filepath.Join(app.dir, "lecture"),
		lost: map[string]time.Time{}, same: map[string]time.Time{},
	}
	o.worker = newWorker(offlineInterval, offlineRetry, o.run)
	// Whatever was being shown when the app was closed.
	os.RemoveAll(o.temp)
	return o
}

// The copies.

// Open an encrypted folder on the device. Its passwords come from the one of the
// configuration, and are different for every purpose.
func (a *App) openStore(dir string, purpose string) (fs.Fs, error) {
	password, err := a.configPassword()
	if err != nil {
		return nil, err
	}
	derive := func(number string) (string, error) {
		key, err := hkdf.Key(sha256.New, []byte(password), nil, "MesDrives "+purpose+" "+number, 32)
		if err != nil {
			return "", err
		}
		return obscure(hex.EncodeToString(key))
	}
	first, err := derive("1")
	if err != nil {
		return nil, err
	}
	second, err := derive("2")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// These are the default options, which are normally added by rclone.
	return crypt.NewFs(context.Background(), "hors-connexion", "", configmap.Simple{
		"remote": dir, "password": first, "password2": second, "filename_encryption": "standard",
		"directory_name_encryption": "true", "filename_encoding": "base32", "suffix": ".bin"})
}

// The mutex must be held.
func (o *offline) load() error {
	if o.store != nil {
		return nil
	}
	store, err := o.app.openStore(o.dir, "hors connexion")
	if err != nil {
		return err
	}
	ctx := context.Background()
	o.store, o.files = store, map[string]offlineFile{}
	var files []offlineFile
	data, err := readCopy(store, offlineIndex, -1)
	if err == nil {
		err = json.Unmarshal(data, &files)
	}
	if err != nil {
		// There are none, or they belong to another configuration.
		os.RemoveAll(o.dir)
		return os.MkdirAll(o.dir, 0o700)
	}
	names := map[string]bool{offlineIndex: true}
	for _, file := range files {
		o.files[file.ID] = file
		names[file.Copy] = true
	}
	// The app may have been closed before the list was written.
	entries, _ := store.List(ctx, "")
	for _, entry := range entries {
		if copy, ok := entry.(fs.Object); ok && !names[entry.Remote()] {
			copy.Remove(ctx)
		}
	}
	return nil
}

// The mutex must be held.
func (o *offline) storeIndex() {
	files := make([]offlineFile, 0, len(o.files))
	for _, file := range o.files {
		files = append(files, file)
	}
	data, err := json.Marshal(files)
	if err != nil {
		return
	}
	// Never leave an incomplete list behind.
	ctx := context.Background()
	info := object.NewStaticObjectInfo(offlineIndex+".tmp", time.Now(), int64(len(data)), true, nil, o.store)
	temp, err := o.store.Put(ctx, bytes.NewReader(data), info)
	if err == nil {
		o.store.Features().Move(ctx, temp, offlineIndex)
	}
	o.stored = time.Now()
}

func openCopy(store fs.Fs, name string) (io.ReadCloser, error) {
	copy, err := store.NewObject(context.Background(), name)
	if err != nil {
		return nil, err
	}
	return copy.Open(context.Background())
}

// The limit is negative if there is none.
func readCopy(store fs.Fs, name string, limit int64) ([]byte, error) {
	in, err := openCopy(store, name)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	if limit < 0 {
		return io.ReadAll(in)
	}
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, errTooLarge
	}
	return data, err
}

// The mutex must be held.
func (o *offline) forget(id string) {
	file, ok := o.files[id]
	if !ok {
		return
	}
	delete(o.files, id)
	delete(o.same, id)
	o.removeCopy(file.Copy)
}

func (o *offline) removeCopy(name string) {
	if name == "" {
		return
	}
	if copy, err := o.store.NewObject(context.Background(), name); err == nil {
		copy.Remove(context.Background())
	}
}

// Delete everything, also if it can't be read anymore.
func (o *offline) reset() {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	o.store, o.files = nil, nil
	os.RemoveAll(o.dir)
}

// Reading.

func (o *offline) find(id string) (offlineFile, fs.Fs, bool) {
	if isLocal(id) || !isInAny(id, o.folders()) {
		return offlineFile{}, nil, false
	}
	o.mutex.Lock()
	defer o.mutex.Unlock()
	if o.load() != nil {
		return offlineFile{}, nil, false
	}
	file, ok := o.files[id]
	return file, o.store, ok && file.Copy != ""
}

type copyState int

const (
	// There is no copy, or it is too old.
	copyUseless copyState = iota
	copySame
	// The cloud doesn't answer.
	copyNeeded
)

// Reading a picture or a part of a file doesn't need to ask the cloud every time,
// so a recent answer is enough unless it has to be certain.
func (o *offline) check(id string, certain bool) copyState {
	file, _, ok := o.find(id)
	if !ok {
		return copyUseless
	}
	remote := remoteOf(id)
	o.mutex.Lock()
	isLost := time.Since(o.lost[remote]) < offlineLostTime
	isSame := time.Since(o.same[id]) < offlineSameTime
	o.mutex.Unlock()
	if isLost {
		return copyNeeded
	} else if isSame && !certain {
		return copySame
	}

	ctx, cancel := context.WithTimeout(context.Background(), offlinePatience)
	defer cancel()
	info, err := until(ctx, func() (*rcbridge.RbFileInfo, error) { return rcbridge.RbDocFileInfo(ctx, id) })

	o.mutex.Lock()
	defer o.mutex.Unlock()
	switch {
	case isNotFound(err):
		return copyUseless
	case err != nil:
		o.lost[remote] = time.Now()
		return copyNeeded
	case max(info.Size, 0) != file.Size || info.ModTime != file.Modified:
		o.worker.request()
		return copyUseless
	}
	o.same[id] = time.Now()
	return copySame
}

// Whether the copy can be shown instead of downloading the file.
func (o *offline) isUsable(id string) bool { return o.check(id, false) != copyUseless }

// NeedsCopy returns whether a file can only be opened by downloading it because
// its cloud can't be reached. Changes can't be saved then.
func (a *App) NeedsCopy(id string) bool { return a.offline.check(id, true) == copyNeeded }

// What is known about a file that is about to be read. Saving it later fails if
// the cloud has a newer one.
func (a *App) statNow(id string) (Item, error) {
	if a.NeedsCopy(id) {
		if file, _, ok := a.offline.find(id); ok {
			item := file.item()
			item.Size = file.Size
			return item, nil
		}
	}
	return newTransfer(transferRequest{}).stat(id)
}

func (o *offline) read(id string, limit int64) ([]byte, error) {
	file, store, ok := o.find(id)
	if !ok {
		return nil, errNotFound
	}
	return readCopy(store, file.Copy, limit)
}

// Decrypt a copy to a new local file.
func (o *offline) save(id string, path string) error {
	file, store, ok := o.find(id)
	if !ok {
		return errNotFound
	}
	in, err := openCopy(store, file.Copy)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

// The caller has to delete the file.
func (o *offline) temporary(id string) (string, error) {
	if err := os.MkdirAll(o.temp, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(o.temp, randomID()+"."+extension(nameOf(id)))
	err := o.save(id, path)
	if err != nil {
		os.Remove(path)
	}
	return path, err
}

// What is in a folder, as far as it is known without a connection.
func (o *offline) list(dir string) ([]Item, error) {
	items := []Item{}
	if !o.concerns(dir) {
		return items, nil
	}
	o.mutex.Lock()
	defer o.mutex.Unlock()
	if err := o.load(); err != nil {
		return nil, err
	}
	for id, file := range o.files {
		if (file.Dir || file.Copy != "") && !sameID(id, dir) && parentID(id) == dir {
			items = append(items, file.item())
		}
	}
	return items, nil
}

// The settings.

func (o *offline) folders() []string {
	var ids []string
	for _, f := range o.app.state.get().Offline {
		ids = append(ids, f.ID)
	}
	return ids
}

func (o *offline) concerns(id string) bool {
	return slices.ContainsFunc(o.folders(), func(other string) bool { return isAt(id, other) || isInside(other, id) })
}

func (o *offline) set(items []favorite, add bool) (any, error) {
	for _, item := range items {
		if item.ID == "" || isLocal(item.ID) || isRoot(item.ID) {
			return nil, errName
		}
	}
	o.worker.paused(func() {
		o.app.state.change(func(s *stateData) {
			marks := slices.Clone(s.Offline)
			for _, item := range items {
				marks = slices.DeleteFunc(marks, func(f favorite) bool {
					return f.ID == item.ID || add && isInside(f.ID, item.ID)
				})
				isIncluded := slices.ContainsFunc(marks, func(f favorite) bool { return isInside(item.ID, f.ID) })
				if add && !isIncluded {
					marks = append(marks, item)
				}
			}
			s.Offline = marks
		})
		o.prune()
		o.mutex.Lock()
		o.held = time.Time{}
		o.mutex.Unlock()
	})
	o.app.arrange()
	return o.getStatus()
}

func (o *offline) setMobile(enabled bool) (any, error) {
	o.app.state.change(func(s *stateData) { s.OfflineMobile = enabled })
	o.app.arrange()
	o.worker.restart()
	return o.getStatus()
}

// Delete the copies that nobody wants anymore. Nothing may be running.
func (o *offline) prune() {
	folders := o.folders()
	o.mutex.Lock()
	defer o.mutex.Unlock()
	if len(folders) == 0 {
		if exists(o.dir) {
			o.store, o.files = nil, nil
			os.RemoveAll(o.dir)
		}
		return
	}
	if o.load() != nil {
		return
	}
	changed := false
	for id := range o.files {
		if !isInAny(id, folders) {
			o.forget(id)
			changed = true
		}
	}
	if changed {
		o.storeIndex()
	}
}

func (o *offline) getStatus() (*offlineStatus, error) {
	s := o.app.state.get()
	o.mutex.Lock()
	defer o.mutex.Unlock()
	status := o.status
	status.Items = []offlineItem{}
	status.Mobile = s.OfflineMobile
	status.Failures = append([]transferFailure{}, status.Failures...)
	if len(s.Offline) == 0 {
		return &status, nil
	}
	if err := o.load(); err != nil {
		return nil, err
	}
	for _, mark := range s.Offline {
		item := offlineItem{Item: mark.item(), Parent: parentID(mark.ID)}
		if file, ok := o.files[mark.ID]; ok {
			item.Item, item.Ready = file.item(), file.Dir || file.Copy != ""
		}
		for id, file := range o.files {
			if file.Copy != "" && isAt(id, mark.ID) {
				item.Stored += file.Stored
				item.Files++
			}
		}
		status.Items = append(status.Items, item)
	}
	return &status, nil
}

func (o *offline) setStatus(change func(*offlineStatus)) {
	o.mutex.Lock()
	wasRunning := o.status.Running
	change(&o.status)
	inform := o.status.Running != wasRunning || !o.status.Running || time.Since(o.informed) > 500*time.Millisecond
	if inform {
		o.informed = time.Now()
	}
	o.mutex.Unlock()
	if inform {
		if status, err := o.getStatus(); err == nil {
			o.app.emit("offline", status)
		}
	}
}

func (o *offline) request() {
	o.mutex.Lock()
	o.held = time.Time{}
	clear(o.lost)
	o.mutex.Unlock()
	o.worker.request()
}

func (o *offline) cancel() {
	o.mutex.Lock()
	o.held = time.Now().Add(backupPause)
	o.mutex.Unlock()
	o.worker.stop()
}

// Renamed or moved by the app. The copies are still the same.
func (o *offline) moved(from string, to string) {
	if !slices.ContainsFunc([]string{from, to}, o.concerns) {
		return
	}
	o.worker.paused(func() {
		o.app.state.change(func(s *stateData) {
			marks := []favorite{}
			for _, mark := range s.Offline {
				mark.ID = renamedID(mark.ID, from, to)
				// It may be on the device now.
				if !isLocal(mark.ID) {
					marks = append(marks, mark)
				}
			}
			s.Offline = marks
		})
		o.mutex.Lock()
		if o.load() == nil {
			for id, file := range o.files {
				if renamed := renamedID(id, from, to); renamed != id {
					delete(o.files, id)
					o.forget(renamed)
					file.ID = renamed
					o.files[renamed] = file
				}
			}
			o.storeIndex()
		}
		o.mutex.Unlock()
		o.prune()
	})
	o.app.arrange()
}

func (o *offline) deleted(id string) {
	if !o.concerns(id) {
		return
	}
	o.worker.paused(func() {
		o.app.state.change(func(s *stateData) {
			s.Offline = slices.DeleteFunc(slices.Clone(s.Offline), func(f favorite) bool { return isAt(f.ID, id) })
		})
		o.mutex.Lock()
		if o.load() == nil {
			for other := range o.files {
				if isAt(other, id) {
					o.forget(other)
				}
			}
			o.storeIndex()
		}
		o.mutex.Unlock()
		o.prune()
	})
	o.app.arrange()
}

func (o *offline) changed(ids ...string) {
	if slices.ContainsFunc(ids, o.concerns) {
		o.worker.request()
	}
}

// Downloading.

type offlineRun struct {
	o      *offline
	hidden []string
	// Everything that has to be there.
	found map[string]offlineFile
	// Folders that could not be loaded. Their copies are kept.
	unknown  []string
	failures []transferFailure
}

func (r *offlineRun) fail(id string, err error) {
	r.unknown = append(r.unknown, id)
	message := friendly(err)
	if !slices.ContainsFunc(r.failures, func(f transferFailure) bool { return f.Message == message }) {
		r.failures = append(r.failures, transferFailure{id, message})
	}
}

func (r *offlineRun) walk(ctx context.Context, mark favorite) {
	if !mark.Dir {
		info, err := until(ctx, func() (*rcbridge.RbFileInfo, error) { return rcbridge.RbDocFileInfo(ctx, mark.ID) })
		if isNotFound(err) {
			err = clearError("Ce fichier n'est plus dans le cloud. Sa copie est conservée.")
		}
		if err != nil {
			r.fail(mark.ID, err)
			return
		}
		r.found[mark.ID] = offlineFile{ID: mark.ID, Size: max(info.Size, 0), Modified: info.ModTime}
		return
	}

	dirs := []string{mark.ID}
	for len(dirs) > 0 && ctx.Err() == nil {
		dir := dirs[len(dirs)-1]
		dirs = dirs[:len(dirs)-1]
		forget(dir)
		items, err := until(ctx, func() ([]Item, error) { return listCloud(dir) })
		if dir == mark.ID && isNotFound(err) {
			err = clearError("Ce dossier n'est plus dans le cloud. Sa copie est conservée.")
		}
		if err != nil {
			r.fail(dir, err)
			continue
		}
		r.found[dir] = offlineFile{ID: dir, Dir: true, Size: -1}
		for _, item := range items {
			if !item.Dir {
				r.found[item.ID] = offlineFile{ID: item.ID, Size: max(item.Size, 0), Modified: item.Modified}
			} else if !slices.Contains(r.hidden, item.ID) {
				dirs = append(dirs, item.ID)
			}
		}
	}
}

// Forget what is gone and return what has to be downloaded.
func (r *offlineRun) compare() []offlineFile {
	o := r.o
	o.mutex.Lock()
	defer o.mutex.Unlock()
	var todo []offlineFile
	for id, file := range r.found {
		old, ok := o.files[id]
		if file.Dir {
			if ok && !old.Dir {
				o.forget(id)
			}
			o.files[id] = file
		} else if !ok || old.Copy == "" || old.Size != file.Size || old.Modified != file.Modified {
			todo = append(todo, file)
		}
	}
	for id := range o.files {
		if _, ok := r.found[id]; !ok && !isInAny(id, r.unknown) {
			o.forget(id)
		}
	}
	o.storeIndex()
	slices.SortFunc(todo, func(a, b offlineFile) int { return strings.Compare(a.ID, b.ID) })
	return todo
}

func (o *offline) run(ctx context.Context) bool {
	s := o.app.state.get()
	o.prune()
	if len(s.Offline) == 0 {
		o.setStatus(func(s *offlineStatus) { *s = offlineStatus{} })
		return true
	}
	configs, err := remoteConfigs()
	if err != nil {
		return false
	}
	h, err := o.app.home()
	if err != nil {
		return false
	}

	o.mutex.Lock()
	if o.load() != nil {
		o.mutex.Unlock()
		return false
	}
	missing := 0
	for _, mark := range s.Offline {
		if file := o.files[mark.ID]; !file.Dir && file.Copy == "" {
			missing++
		}
	}
	held := time.Now().Before(o.held)
	o.mutex.Unlock()
	obstacle := func() string {
		if held {
			return "paused"
		} else if !s.OfflineMobile && !o.app.isUnmetered() {
			return "wifi"
		}
		return ""
	}
	if waiting := obstacle(); waiting != "" {
		if missing == 0 {
			waiting = ""
		}
		o.setStatus(func(s *offlineStatus) { *s = offlineStatus{Waiting: waiting, Failures: s.Failures} })
		return missing == 0
	}
	if !s.OfflineMobile {
		var cancel context.CancelFunc
		ctx, cancel = o.app.whileUnmetered(ctx)
		defer cancel()
	}

	if missing > 0 {
		o.app.host.Working("offline", true)
		defer o.app.host.Working("offline", false)
		o.setStatus(func(s *offlineStatus) { *s = offlineStatus{Running: true} })
	}
	r := &offlineRun{o: o, hidden: h.Hidden, found: map[string]offlineFile{}, failures: []transferFailure{}}
	for _, mark := range s.Offline {
		if configs[remoteOf(mark.ID)] == nil {
			r.fail(mark.ID, clearError("Ce cloud n'est plus connecté."))
		} else {
			r.walk(ctx, mark)
		}
	}
	if ctx.Err() != nil {
		o.setStatus(func(s *offlineStatus) { *s = offlineStatus{Waiting: obstacle(), Failures: s.Failures} })
		return false
	}
	todo := r.compare()

	need := int64(0)
	for _, file := range todo {
		need += file.Size
	}
	if free := freeSpace(o.dir); len(todo) > 0 && free >= 0 && need > free-offlineSpace {
		r.failures = append(r.failures, transferFailure{"", string(errDeviceFull)})
	} else if len(todo) > 0 {
		if missing == 0 {
			o.app.host.Working("offline", true)
			defer o.app.host.Working("offline", false)
		}
		o.setStatus(func(s *offlineStatus) { *s = offlineStatus{Running: true, Todo: len(todo)} })
		o.download(ctx, todo, r)
	}

	o.mutex.Lock()
	held = time.Now().Before(o.held)
	o.storeIndex()
	o.mutex.Unlock()
	waiting := ""
	if ctx.Err() != nil {
		waiting = obstacle()
	}
	o.setStatus(func(s *offlineStatus) { *s = offlineStatus{Waiting: waiting, Failures: r.failures} })
	return ctx.Err() == nil && len(r.failures) == 0
}

const errDeviceFull = clearError("Il n'y a pas assez de place sur cet appareil. Libérez de la place ou gardez moins de fichiers hors connexion.")

func (o *offline) download(ctx context.Context, todo []offlineFile, r *offlineRun) {
	rb := rcbridge.RbNewTransfer()
	defer rb.Cancel()
	defer context.AfterFunc(ctx, rb.Cancel)()

	next := make(chan offlineFile)
	var failed atomic.Int64
	var mutex sync.Mutex
	var group sync.WaitGroup
	for range offlineLoaders {
		group.Go(func() {
			for file := range next {
				if err := o.downloadOne(rb, file); err == nil {
					failed.Store(0)
					o.setStatus(func(s *offlineStatus) { s.Done++ })
				} else if ctx.Err() == nil {
					failed.Add(1)
					mutex.Lock()
					r.fail(file.ID, err)
					mutex.Unlock()
				}
			}
		})
	}
	for _, file := range todo {
		if ctx.Err() != nil || failed.Load() >= offlineMaxFailures {
			break
		}
		next <- file
	}
	close(next)
	group.Wait()
}

func (o *offline) downloadOne(rb *rcbridge.RbTransfer, file offlineFile) error {
	file.Copy = randomID()
	o.mutex.Lock()
	store := o.store
	o.mutex.Unlock()
	size, err := rb.CopyTo(file.ID, store, file.Copy)

	o.mutex.Lock()
	defer o.mutex.Unlock()
	if err != nil {
		o.removeCopy(file.Copy)
		return err
	}
	file.Stored = size
	o.forget(file.ID)
	o.files[file.ID] = file
	if time.Since(o.stored) > 10*time.Second {
		o.storeIndex()
	}
	return nil
}
