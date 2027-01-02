// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rcbridge"
)

// Copies the new photos and videos of the device to a folder in a cloud. This
// only ever adds files: nothing is replaced or deleted, neither on the device
// nor in the cloud.

const (
	backupInterval = 15 * time.Minute
	backupRetry    = 5 * time.Minute
	backupLoaders  = 3
	// Something is wrong with the connection or with the cloud.
	backupMaxFailures = 4
	// The camera may still be writing newer files.
	backupMinAge = 15 * time.Second
	// How long nothing happens after the user has cancelled it.
	backupPause = time.Hour
	// Clouds store times with less precision.
	backupTolerance = 2000
)

var photoExtensions, videoExtensions = map[string]bool{}, map[string]bool{}

// Files of these types practically never have the same size by accident. Keep this
// in sync with photos.js.
var compressedTypes = map[string]bool{}

func init() {
	for _, ext := range strings.Fields(`arw avif bmp cr2 cr3 dng gif heic heif jfif jpeg jpg nef orf png
		raf rw2 webp`) {
		photoExtensions[ext] = true
	}
	for _, ext := range strings.Fields("avif gif heic heif jfif jpeg jpg png webp") {
		compressedTypes[ext] = true
	}
	for _, ext := range strings.Fields("3gp avi m4v mkv mov mp4 mpg mts webm") {
		videoExtensions[ext] = true
		compressedTypes[ext] = true
	}
}

type backupState struct {
	Enabled bool `json:"enabled"`
	// Folders on the device.
	Sources []string `json:"sources"`
	// A folder in a cloud. This is empty if it was deleted.
	Target string `json:"target"`
	Videos bool   `json:"videos"`
	// Whether this may also use mobile data.
	Mobile bool `json:"mobile"`
	// Older files are ignored if the user only wants the new ones.
	Since int64 `json:"since"`
	// When nothing was missing for the last time.
	LastSuccess int64 `json:"lastSuccess"`
}

type backupStatus struct {
	backupState
	Running bool `json:"running"`
	Done    int  `json:"done"`
	Todo    int  `json:"todo"`
	// "wifi" or "paused" if something isn't copied yet because of that.
	Waiting  string            `json:"waiting"`
	Failures []transferFailure `json:"failures"`
}

type backup struct {
	app    *App
	path   string
	worker *worker

	mutex    sync.Mutex
	status   backupStatus
	informed time.Time
	held     time.Time
	// What was already copied. This doesn't depend on the folder, so photos can
	// be moved, and copies can be moved or deleted.
	saved  map[string]bool
	stored time.Time
}

func newBackup(app *App) *backup {
	b := &backup{app: app, path: filepath.Join(app.dir, "photos.json")}
	b.worker = newWorker(backupInterval, backupRetry, b.run)
	return b
}

// The files that were already copied.

func backupKey(item Item) string {
	return fmt.Sprintf("%d/%d/%s", item.Modified/1000, item.Size, item.Name)
}

// The mutex must be held.
func (b *backup) load() {
	if b.saved != nil {
		return
	}
	b.saved = map[string]bool{}
	var keys []string
	if data, err := os.ReadFile(b.path); err == nil {
		// Without this list, the files in the cloud are compared instead.
		json.Unmarshal(data, &keys)
	}
	for _, key := range keys {
		b.saved[key] = true
	}
}

// The mutex must be held.
func (b *backup) store() {
	keys := make([]string, 0, len(b.saved))
	for key := range b.saved {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if data, err := json.Marshal(keys); err == nil {
		writeFile(b.path, data)
	}
	b.stored = time.Now()
}

func (b *backup) remember(item Item) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.saved[backupKey(item)] = true
	if time.Since(b.stored) > 10*time.Second {
		b.store()
	}
}

// Copy something again that was restored. Its copy may have been deleted too.
func (b *backup) forgetCopied(id string) {
	item, err := statLocal(id)
	if err != nil || item.link {
		return
	}
	if item.Dir {
		items, _ := listLocal(id)
		for _, child := range items {
			b.forgetCopied(child.ID)
		}
		return
	}
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.load()
	if key := backupKey(item); b.saved[key] {
		delete(b.saved, key)
		b.store()
	}
}

// The settings.

type backupRequest struct {
	Enabled bool     `json:"enabled"`
	Sources []string `json:"sources"`
	Target  string   `json:"target"`
	Videos  bool     `json:"videos"`
	Mobile  bool     `json:"mobile"`
	OnlyNew bool     `json:"onlyNew"`
}

func (b *backup) set(p backupRequest) (any, error) {
	sources := []string{}
	for _, id := range p.Sources {
		if !isLocal(id) {
			return nil, errNotFound
		}
		if !isInAny(id, sources) {
			sources = slices.DeleteFunc(sources, func(other string) bool { return isInside(other, id) })
			sources = append(sources, id)
		}
	}
	if p.Enabled && len(sources) == 0 {
		return nil, clearError("Choisissez au moins un dossier de photos.")
	}
	if p.Enabled && (p.Target == "" || isLocal(p.Target)) {
		return nil, clearError("Choisissez un dossier dans un de vos clouds.")
	}

	b.worker.paused(func() {
		b.app.state.change(func(s *stateData) {
			old := s.Backup
			s.Backup = backupState{
				Enabled: p.Enabled, Sources: sources, Target: p.Target, Videos: p.Videos, Mobile: p.Mobile,
				LastSuccess: old.LastSuccess,
			}
			if p.OnlyNew {
				if s.Backup.Since = old.Since; old.Since == 0 {
					s.Backup.Since = time.Now().UnixMilli()
				}
			}
			if old.Target != "" && old.Target != p.Target {
				// The new folder needs everything.
				s.Backup.LastSuccess = 0
				b.mutex.Lock()
				b.saved = map[string]bool{}
				os.Remove(b.path)
				b.mutex.Unlock()
			}
		})
		b.mutex.Lock()
		b.status, b.held = backupStatus{}, time.Time{}
		b.mutex.Unlock()
	})
	b.app.arrange()
	return b.getStatus(), nil
}

func (b *backup) getStatus() *backupStatus {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	status := b.status
	status.backupState = b.app.state.get().Backup
	if status.Sources == nil {
		status.Sources = []string{}
	}
	status.Failures = append([]transferFailure{}, status.Failures...)
	return &status
}

func (b *backup) setStatus(change func(*backupStatus)) {
	b.mutex.Lock()
	wasRunning := b.status.Running
	change(&b.status)
	inform := b.status.Running != wasRunning || !b.status.Running || time.Since(b.informed) > 500*time.Millisecond
	if inform {
		b.informed = time.Now()
	}
	b.mutex.Unlock()
	if inform {
		b.app.emit("backup", b.getStatus())
	}
}

// Start immediately, also if the user has cancelled it before.
func (b *backup) request() {
	b.mutex.Lock()
	b.held = time.Time{}
	b.mutex.Unlock()
	b.worker.request()
}

// The user doesn't want this right now.
func (b *backup) cancel() {
	b.mutex.Lock()
	b.held = time.Now().Add(backupPause)
	b.mutex.Unlock()
	b.worker.stop()
}

// Renamed or moved by the app.
func (b *backup) moved(from string, to string) {
	state := b.app.state.get().Backup
	if !slices.ContainsFunc(append(state.Sources, state.Target), func(id string) bool { return id != "" && isAt(id, from) }) {
		return
	}
	b.worker.paused(func() {
		b.app.state.change(func(s *stateData) {
			s.Backup.Target = renamedID(s.Backup.Target, from, to)
			sources := []string{}
			for _, id := range s.Backup.Sources {
				sources = append(sources, renamedID(id, from, to))
			}
			s.Backup.Sources = sources
		})
	})
}

func (b *backup) deleted(id string) {
	target := b.app.state.get().Backup.Target
	if target == "" || !isAt(target, id) {
		return
	}
	b.worker.paused(func() {
		b.app.state.change(func(s *stateData) { s.Backup.Target = "" })
	})
}

// What something is called after it or a folder above it was moved.
func renamedID(id string, from string, to string) string {
	switch {
	case id == "":
		return id
	case sameID(id, from):
		return to
	case isInside(id, from):
		return childID(to, id[len(childID(from, "")):])
	}
	return id
}

// Copying.

type backupRun struct {
	b     *backup
	state backupState
	rb    *rcbridge.RbTransfer

	mutex    sync.Mutex
	failures []transferFailure
	// Failures in a row.
	failed atomic.Int64
}

// There may be hundreds of failures with the same reason.
func (r *backupRun) fail(name string, err error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	message := friendly(err)
	if !slices.ContainsFunc(r.failures, func(f transferFailure) bool { return f.Message == message }) {
		r.failures = append(r.failures, transferFailure{name, message})
	}
}

func (b *backup) run(ctx context.Context) bool {
	state := b.app.state.get().Backup
	b.mutex.Lock()
	b.load()
	held := time.Now().Before(b.held)
	b.mutex.Unlock()
	if !state.Enabled {
		return true
	}

	waiting := ""
	if held {
		waiting = "paused"
	} else if !state.Mobile && !b.app.isUnmetered() {
		waiting = "wifi"
	}
	r := &backupRun{
		b: b, state: state, rb: rcbridge.RbNewTransfer(), failures: []transferFailure{},
	}
	defer r.rb.Cancel()
	todo, complete := r.find(ctx)
	if waiting != "" && len(todo) > 0 {
		b.setStatus(func(s *backupStatus) {
			*s = backupStatus{Waiting: waiting, Todo: len(todo), Failures: r.failures}
		})
		return false
	}

	if len(todo) > 0 {
		if !state.Mobile {
			var cancel context.CancelFunc
			ctx, cancel = b.app.whileUnmetered(ctx)
			defer cancel()
		}
		defer context.AfterFunc(ctx, r.rb.Cancel)()
		b.setStatus(func(s *backupStatus) { *s = backupStatus{Running: true, Todo: len(todo), Failures: s.Failures} })
		b.app.host.Working("backup", true)
		complete = r.copyAll(ctx, todo) && complete
		b.app.host.Working("backup", false)
	}

	b.mutex.Lock()
	if len(todo) > 0 {
		b.store()
	}
	held = time.Now().Before(b.held)
	b.mutex.Unlock()
	if ctx.Err() != nil {
		complete = false
		if held {
			waiting = "paused"
		} else if !state.Mobile && !b.app.isUnmetered() {
			waiting = "wifi"
		}
	}
	if complete {
		b.app.state.change(func(s *stateData) { s.Backup.LastSuccess = time.Now().UnixMilli() })
	}
	b.setStatus(func(s *backupStatus) {
		*s = backupStatus{Waiting: waiting, Todo: s.Todo - s.Done, Failures: r.failures}
	})
	if len(todo) > 0 {
		b.app.changed(state.Target)
	}
	return complete
}

// Get what isn't in the cloud yet, starting with the newest one, and whether
// that's everything.
func (r *backupRun) find(ctx context.Context) ([]Item, bool) {
	var todo []Item
	complete := true
	now := time.Now().UnixMilli()
	// The same photo can be in several folders.
	seen := map[string]bool{}

	folders := slices.Clone(r.state.Sources)
	for len(folders) > 0 && ctx.Err() == nil {
		dir := folders[len(folders)-1]
		folders = folders[:len(folders)-1]
		items, err := listLocal(dir)
		if err != nil {
			r.fail(nameOf(dir), err)
			complete = false
			continue
		}
		r.b.mutex.Lock()
		for _, item := range items {
			// This includes the trash of Android and files that aren't complete yet.
			if item.Hidden || item.link {
				continue
			}
			if item.Dir {
				folders = append(folders, item.ID)
				continue
			}
			ext := extension(item.Name)
			if !photoExtensions[ext] && !(r.state.Videos && videoExtensions[ext]) || item.Size <= 0 ||
				item.Modified < r.state.Since || r.b.saved[backupKey(item)] || seen[backupKey(item)] {
				continue
			}
			if age := now - item.Modified; age >= 0 && age < backupMinAge.Milliseconds() {
				complete = false
				continue
			}
			seen[backupKey(item)] = true
			todo = append(todo, item)
		}
		r.b.mutex.Unlock()
	}
	slices.SortStableFunc(todo, func(a, b Item) int {
		return int(max(-1, min(1, b.Modified-a.Modified)))
	})
	return todo, complete && ctx.Err() == nil
}

// Returns whether everything was copied.
func (r *backupRun) copyAll(ctx context.Context, todo []Item) bool {
	months, err := r.b.app.openMonths(ctx, r.state.Target)
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		r.fail(strings.TrimSuffix(nameOf(r.state.Target), ":"), err)
		return false
	}
	defer months.close()

	type job struct {
		item   Item
		target string
	}
	next := make(chan job)
	var incomplete atomic.Bool
	var group sync.WaitGroup
	for range backupLoaders {
		group.Go(func() {
			for job := range next {
				if err := r.copy(job.item, job.target); err != nil {
					incomplete.Store(true)
					if ctx.Err() == nil {
						r.failed.Add(1)
						r.fail(job.item.Name, err)
					}
					continue
				}
				r.failed.Store(0)
				r.b.setStatus(func(s *backupStatus) { s.Done++ })
			}
		})
	}

	for _, item := range todo {
		if ctx.Err() != nil || r.failed.Load() >= backupMaxFailures {
			incomplete.Store(true)
			break
		}
		target, err := months.prepare(ctx, item, false)
		if err != nil {
			incomplete.Store(true)
			if ctx.Err() == nil {
				r.failed.Add(1)
				r.fail(item.Name, err)
			}
		} else if target == "" {
			r.b.remember(item)
			r.b.setStatus(func(s *backupStatus) { s.Done++ })
		} else {
			next <- job{item, target}
		}
	}
	close(next)
	group.Wait()
	return !incomplete.Load()
}

// The lists of files that were read before don't contain these. They can be forgotten
// as soon as nobody uses such a list anymore.
type reservedNames struct {
	mutex sync.Mutex
	users int
	ids   map[string]bool
}

func (r *reservedNames) open() {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.users++
}

func (r *reservedNames) close() {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if r.users--; r.users == 0 {
		r.ids = nil
	}
}

func (r *reservedNames) has(id string) bool {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return r.ids[id]
}

func (r *reservedNames) set(id string, reserved bool) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if !reserved {
		delete(r.ids, id)
		return
	}
	if r.ids == nil {
		r.ids = map[string]bool{}
	}
	r.ids[id] = true
}

// Names like "image.jpg" are used for many different photos.
func isSpecificName(name string) bool {
	digits := 0
	for _, r := range name {
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	return digits >= 4
}

// A folder in a cloud with a folder for every month.
type monthFolders struct {
	app    *App
	target string
	zone   *time.Location
	months *targetNames
	dirs   map[string]*targetNames
}

func (a *App) openMonths(ctx context.Context, target string) (_ *monthFolders, err error) {
	a.reserved.open()
	defer func() {
		if err != nil {
			a.reserved.close()
		}
	}()
	if target == "" {
		return nil, clearError("Le dossier de sauvegarde a été supprimé. Choisissez-en un autre.")
	}
	if configs, err := remoteConfigs(); err == nil && configs[remoteOf(target)] == nil {
		return nil, clearError("Ce cloud n'est plus connecté. Reconnectez-le ou choisissez un autre dossier.")
	}
	forget(target)
	items, err := until(ctx, func() ([]Item, error) { return list(target) })
	if isNotFound(err) {
		err = clearError("Ce dossier n'existe plus. Choisissez-en un autre.")
	}
	if err != nil {
		return nil, err
	}
	return &monthFolders{a, target, a.zone(), newTargetNames(target, items), map[string]*targetNames{}}, nil
}

// Get the ID for a new file. It is empty if the file is already there, unless it
// is certain that it isn't.
func (m *monthFolders) prepare(ctx context.Context, item Item, isNew bool) (string, error) {
	month := time.UnixMilli(item.Modified).In(m.zone).Format("2006-01")
	dir := childID(m.target, month)
	names := m.dirs[dir]
	if names == nil {
		var items []Item
		if existing := m.months.find(month); existing == nil {
			created, err := until(ctx, func() (Item, error) { return createDir(m.target, month) })
			if err != nil {
				return "", err
			}
			m.months.add(created)
		} else if !existing.Dir {
			return "", errTypeConflict
		} else {
			forget(dir)
			var err error
			if items, err = until(ctx, func() ([]Item, error) { return list(dir) }); err != nil {
				return "", err
			}
		}
		names = newTargetNames(dir, items)
		m.dirs[dir] = names
	}

	name := names.convert(item.Name)
	isSame := func(other *Item) bool {
		diff := other.Modified - item.Modified
		return !isNew && !other.Dir && other.Size == item.Size &&
			(diff <= backupTolerance && diff >= -backupTolerance || compressedTypes[extension(name)] && isSpecificName(name))
	}
	unique := uniqueFileName(name, false, func(name string) bool {
		if other := names.find(name); other != nil {
			return !isSame(other)
		}
		return m.app.reserved.has(childID(dir, name))
	})
	if names.find(unique) != nil {
		// It was copied before, but the list of copied files got lost. Or it comes
		// from Google Photos, where the time is a bit different.
		return "", nil
	}
	// The size is only set for what is really there.
	names.add(Item{Name: unique, Size: -1})
	id := childID(dir, unique)
	m.app.reserved.set(id, true)
	return id, nil
}

func (m *monthFolders) close() {
	m.app.reserved.close()
	for dir := range m.dirs {
		forget(dir)
	}
}

func (r *backupRun) copy(item Item, target string) error {
	in, err := openLocal(item.ID)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := r.rb.UploadFrom(in, target, item.Modified); err != nil {
		r.b.app.reserved.set(target, false)
		return err
	}
	current, err := statLocal(item.ID)
	if err == nil && (current.Size != item.Size || current.Modified != item.Modified) {
		// It was still being written. This copy is useless, and there was nothing
		// with this name before.
		removeFromCloud(target)
		r.b.app.reserved.set(target, false)
		return clearError("Ce fichier a changé pendant la copie. Il sera copié plus tard.")
	}
	r.b.remember(item)
	// The photo may be deleted from the device later.
	r.b.app.thumbs.addFrom(context.Background(), item.ID, item)
	return nil
}
