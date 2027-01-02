// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/object"

	"rcbridge"
)

// Small pictures of the photos in the clouds. Without them, the whole photo has
// to be downloaded every time it appears in a list. They stay on the device and
// are encrypted because many of the photos are.

const (
	thumbInterval = 6 * time.Hour
	thumbRetry    = 15 * time.Minute
	// Other things are more urgent when the app is opened.
	thumbDelay       = 15 * time.Second
	thumbLoaders     = 3
	thumbMaxFailures = 4
	// A notification for a few pictures would only be annoying.
	thumbQuiet = 20

	defaultThumbLimit = 500
	maxThumbLimit     = 10_000
	// The ones that are large enough for the top of a list. They need much more
	// space, so only the ones that were really shown are stored.
	coverSuffix = ".g"
	// Large tiles ask for both sizes, one after the other.
	recentCovers = 8

	// How exactly it is known when a picture was last used.
	thumbUsePrecision = 24 * time.Hour
	// Files that aren't pictures are tried again after this time.
	thumbUselessTime = 30 * 24 * time.Hour
)

type thumbsState struct {
	Off bool `json:"off"`
	// In MB. This is 0 if the user hasn't changed it.
	Limit int64 `json:"limit"`
}

func (s thumbsState) bytes() int64 { return cmp.Or(s.Limit, defaultThumbLimit) * 1_000_000 }

type thumbsStatus struct {
	Enabled bool  `json:"enabled"`
	Limit   int64 `json:"limit"`
	Used    int64 `json:"used"`
	Count   int   `json:"count"`
	Running bool  `json:"running"`
	Done    int   `json:"done"`
	Todo    int   `json:"todo"`
	// "wifi", "paused", or "full" if something is missing because of that.
	Waiting  string            `json:"waiting"`
	Failures []transferFailure `json:"failures"`
}

type thumbEntry struct {
	// This is 1 if the file isn't a picture.
	size int64
	used time.Time
}

type thumbCover struct {
	name     string
	resource *Resource
}

type thumbs struct {
	app    *App
	dir    string
	temp   string
	worker *worker

	mutex  sync.Mutex
	store  fs.Fs
	known  map[string]thumbEntry
	used   int64
	covers []thumbCover
	// Photos that are being downloaded for showing them.
	busy     map[string]chan struct{}
	status   thumbsStatus
	informed time.Time
	held     time.Time
}

func newThumbs(app *App) *thumbs {
	t := &thumbs{
		app: app, dir: filepath.Join(app.dir, "miniatures"), temp: filepath.Join(app.dir, "vignettes"),
		busy: map[string]chan struct{}{},
	}
	t.worker = newWorker(thumbInterval, thumbRetry, t.run)
	// Only if the app was closed by force.
	os.RemoveAll(t.temp)
	return t
}

// Copies of a photo have the same picture, also after moving them.
func thumbName(name string, size int64, modified int64) string {
	return strings.ReplaceAll(dateKey(name, size, modified), "/", "-")
}

// The pictures.

// The mutex must be held.
func (t *thumbs) load() error {
	if t.store != nil {
		return nil
	}
	store, err := t.app.openStore(t.dir, "miniatures")
	if err != nil {
		return err
	}
	ctx := context.Background()
	entries, err := store.List(ctx, "")
	if err != nil {
		return err
	}
	t.store, t.known, t.used = store, map[string]thumbEntry{}, 0
	for _, entry := range entries {
		picture, ok := entry.(fs.Object)
		if !ok {
			continue
		}
		used := picture.ModTime(ctx)
		if picture.Size() <= 1 && time.Since(used) > thumbUselessTime {
			picture.Remove(ctx)
			continue
		}
		t.known[picture.Remote()] = thumbEntry{picture.Size(), used}
		t.used += picture.Size()
	}
	if files, _ := os.ReadDir(t.dir); len(t.known) == 0 && len(files) > 0 {
		// They belong to another configuration.
		os.RemoveAll(t.dir)
		return os.MkdirAll(t.dir, 0o700)
	}
	return nil
}

func (t *thumbs) isOn() bool { return !t.app.state.get().Thumbs.Off }

// Whether there is a picture, or whether it is known that there can't be one.
func (t *thumbs) has(name string) bool {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if t.load() != nil {
		return false
	}
	_, ok := t.known[name]
	return ok
}

// Returns nil if there is none.
func (t *thumbs) get(name string) []byte {
	t.mutex.Lock()
	if t.load() != nil {
		t.mutex.Unlock()
		return nil
	}
	entry, ok := t.known[name]
	store := t.store
	t.mutex.Unlock()
	if !ok || entry.size <= 1 {
		return nil
	}

	ctx := context.Background()
	data, err := readCopy(store, name, -1)
	if err != nil {
		// The app may have been closed while it was being written.
		t.remove(name)
		return nil
	}
	if now := time.Now(); now.Sub(entry.used) > thumbUsePrecision {
		if picture, err := store.NewObject(ctx, name); err == nil {
			picture.SetModTime(ctx, now)
		}
		t.mutex.Lock()
		if _, ok := t.known[name]; ok {
			t.known[name] = thumbEntry{entry.size, now}
		}
		t.mutex.Unlock()
	}
	return data
}

func (t *thumbs) put(name string, data []byte) {
	if len(data) == 0 {
		return
	}
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if t.app.state.get().Thumbs.Off || t.load() != nil {
		return
	}
	now := time.Now()
	ctx := context.Background()
	info := object.NewStaticObjectInfo(name, now, int64(len(data)), true, nil, t.store)
	if _, err := t.store.Put(ctx, bytes.NewReader(data), info); err != nil {
		t.forget(name)
		return
	}
	t.used += int64(len(data)) - t.known[name].size
	t.known[name] = thumbEntry{int64(len(data)), now}
	t.shrink()
}

// Delete what wasn't used for the longest time if there is too much. The mutex
// must be held.
func (t *thumbs) shrink() {
	limit := t.app.state.get().Thumbs.bytes()
	if t.used <= limit {
		return
	}
	names := make([]string, 0, len(t.known))
	for name := range t.known {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int { return t.known[a].used.Compare(t.known[b].used) })
	for _, name := range names {
		if t.used <= limit/10*9 {
			break
		}
		t.forget(name)
	}
}

// The mutex must be held.
func (t *thumbs) forget(name string) {
	if picture, err := t.store.NewObject(context.Background(), name); err == nil {
		picture.Remove(context.Background())
	}
	t.used -= t.known[name].size
	delete(t.known, name)
}

func (t *thumbs) remove(name string) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if t.store != nil {
		t.forget(name)
	}
}

// Delete everything, also if it can't be read anymore.
func (t *thumbs) clear() {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.store, t.known, t.used, t.covers = nil, nil, 0, nil
	os.RemoveAll(t.dir)
}

func (t *thumbs) recentCover(name string) *Resource {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	for _, cover := range t.covers {
		if cover.name == name {
			return cover.resource
		}
	}
	return nil
}

func (t *thumbs) keepCover(name string, resource *Resource) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if len(t.covers) == recentCovers {
		t.covers = slices.Delete(t.covers, 0, 1)
	}
	t.covers = append(t.covers, thumbCover{name, resource})
}

// Never download the same photo twice at the same time.
func (t *thumbs) lock(name string) func() {
	t.mutex.Lock()
	for t.busy[name] != nil {
		other := t.busy[name]
		t.mutex.Unlock()
		<-other
		t.mutex.Lock()
	}
	done := make(chan struct{})
	t.busy[name] = done
	t.mutex.Unlock()
	return func() {
		t.mutex.Lock()
		delete(t.busy, name)
		t.mutex.Unlock()
		close(done)
	}
}

// Showing them.

// Create a small picture of any file.
func (a *App) newPicture(ctx context.Context, id string, size int) (*Resource, error) {
	if a.pictures {
		return a.picture(id, size)
	}
	return a.smallImage(ctx, id, size)
}

// The picture for a list. The size and the date are the ones in the list. They
// are 0 if they are unknown.
func (a *App) listPicture(ctx context.Context, id string, size int, item Item) (*Resource, error) {
	t := a.thumbs
	if isLocal(id) || item.Size <= 0 || a.broken != "" || !t.isOn() {
		return a.newPicture(ctx, id, size)
	}
	name := thumbName(nameOf(id), item.Size, item.Modified)
	isCover := size == coverSize
	find := func() *Resource {
		if !isCover {
			if data := t.get(name); data != nil {
				return pictureResource(data)
			}
		} else if data := t.get(name + coverSuffix); data != nil {
			return pictureResource(data)
		} else if cover := t.recentCover(name); cover != nil {
			t.put(name+coverSuffix, cover.Data)
			return cover
		}
		return nil
	}
	if found := find(); found != nil {
		return found, nil
	}
	defer t.lock(name)()
	if found := find(); found != nil {
		return found, nil
	}

	if videoTypes[extension(nameOf(id))] {
		picture, err := a.newPicture(ctx, id, photoSize)
		if err == nil {
			t.put(name, picture.Data)
		}
		return picture, err
	}
	// Both sizes only need a single download.
	cover, err := a.newPicture(ctx, id, coverSize)
	if err != nil {
		return nil, err
	}
	small, err := shrinkImage(cover.Data, photoSize)
	if err != nil {
		return cover, nil
	}
	t.put(name, small.Data)
	if isCover {
		t.put(name+coverSuffix, cover.Data)
		return cover, nil
	}
	t.keepCover(name, cover)
	return small, nil
}

// Use a file on the device for the picture of its copy in the cloud.
func (t *thumbs) addFrom(ctx context.Context, path string, copied Item) {
	name := thumbName(copied.Name, copied.Size, copied.Modified)
	if copied.Size <= 0 || !t.isOn() || !t.app.canPicture(copied.Name) || t.has(name) {
		return
	}
	if picture, err := t.app.newPicture(ctx, path, photoSize); err == nil {
		t.put(name, picture.Data)
	}
}

func (a *App) canPicture(name string) bool {
	ext := extension(name)
	if a.pictures {
		return imageTypes[ext] != "" || photoExtensions[ext] || videoTypes[ext]
	}
	return imageTypes[ext] != ""
}

// The settings.

func (t *thumbs) set(state thumbsState) (any, error) {
	if state.Limit != 0 && (state.Limit < 100 || state.Limit > maxThumbLimit) {
		return nil, errCancelled
	}
	t.worker.paused(func() {
		t.app.state.change(func(s *stateData) { s.Thumbs = state })
		if state.Off {
			t.clear()
		}
		t.mutex.Lock()
		if t.store != nil {
			t.shrink()
		}
		t.status, t.held = thumbsStatus{}, time.Time{}
		t.mutex.Unlock()
	})
	return t.getStatus(), nil
}

// The user wants the space back. Everything that is shown comes back.
func (t *thumbs) empty() any {
	t.worker.stop()
	t.worker.work.Lock()
	defer t.worker.work.Unlock()
	t.clear()
	t.mutex.Lock()
	t.status, t.held = thumbsStatus{}, time.Now().Add(backupPause)
	t.mutex.Unlock()
	return t.getStatus()
}

func (t *thumbs) getStatus() *thumbsStatus {
	state := t.app.state.get().Thumbs
	t.mutex.Lock()
	defer t.mutex.Unlock()
	status := t.status
	status.Enabled, status.Limit = !state.Off, cmp.Or(state.Limit, defaultThumbLimit)
	status.Failures = append([]transferFailure{}, status.Failures...)
	if status.Enabled && t.load() == nil {
		status.Used = t.used
		for name, entry := range t.known {
			if entry.size > 1 && !strings.HasSuffix(name, coverSuffix) {
				status.Count++
			}
		}
	}
	return &status
}

func (t *thumbs) setStatus(change func(*thumbsStatus)) {
	t.mutex.Lock()
	wasRunning := t.status.Running
	change(&t.status)
	inform := t.status.Running != wasRunning || !t.status.Running || time.Since(t.informed) > time.Second
	if inform {
		t.informed = time.Now()
	}
	t.mutex.Unlock()
	if inform {
		t.app.emit("thumbs", t.getStatus())
	}
}

func (t *thumbs) request() {
	t.mutex.Lock()
	t.held = time.Time{}
	t.mutex.Unlock()
	t.worker.request()
}

func (t *thumbs) cancel() {
	t.mutex.Lock()
	t.held = time.Now().Add(backupPause)
	t.mutex.Unlock()
	t.worker.stop()
}

// Preparing them.

type thumbJob struct {
	name string
	item Item
	// The same photo on the device, if there is one.
	local string
}

// All photos in the clouds, starting with the newest one, and whether that's
// certainly everything.
func (t *thumbs) find(ctx context.Context) ([]Item, map[string]string, bool) {
	h, err := t.app.home()
	if err != nil {
		return nil, nil, false
	}
	places := []string{}
	for _, group := range h.Commons {
		if group.Files != "" {
			places = append(places, group.Files)
		}
	}
	sources := t.app.state.get().Backup.Sources
	for _, p := range h.Places {
		if p.Kind == "cloud" || p.Kind == "vault" {
			places = append(places, p.ID)
		} else if camera := childID(p.ID, "DCIM"); p.Kind == "phone" && !slices.Contains(sources, camera) {
			if item, err := statLocal(camera); err == nil && item.Dir {
				sources = append(slices.Clone(sources), camera)
			}
		}
	}

	files, complete := t.app.allFiles(ctx, append(places, sources...), h.Hidden)
	locals := map[string]string{}
	var items []Item
	for _, item := range files {
		if !t.app.canPicture(item.Name) || item.Size <= 1 {
			continue
		}
		if isLocal(item.ID) {
			locals[thumbName(item.Name, item.Size, item.Modified)] = item.ID
		} else {
			items = append(items, item)
		}
	}
	slices.SortStableFunc(items, func(a, b Item) int { return cmp.Compare(b.Modified, a.Modified) })
	return items, locals, complete
}

// Everything in some folders that isn't hidden, and whether all of them could be
// read.
func (a *App) allFiles(ctx context.Context, places []string, excluded []string) ([]Item, bool) {
	changed := make(chan struct{}, len(places))
	s := newSearch(places, excluded, false, func() { changed <- struct{}{} })
	defer s.cancel()
	for range places {
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, false
		}
	}
	found := s.rb.Files(0)
	items := make([]Item, 0, found.Size())
	for i := range found.Size() {
		items = append(items, toItem(found.Get(i)))
	}
	return items, len(s.newResult().Failures) == 0
}

func (t *thumbs) run(ctx context.Context) bool {
	if !t.isOn() {
		return true
	}
	items, locals, complete := t.find(ctx)
	if ctx.Err() != nil {
		return false
	}
	wanted := map[string]bool{}
	var near, far []thumbJob
	for _, item := range items {
		name := thumbName(item.Name, item.Size, item.Modified)
		if wanted[name] {
			continue
		}
		wanted[name] = true
		isVideo := videoTypes[extension(item.Name)]
		if t.has(name) || !isVideo && item.Size > maxImageSize {
			continue
		}
		if local := locals[name]; local != "" {
			near = append(near, thumbJob{name, item, local})
		} else {
			far = append(far, thumbJob{name, item, ""})
		}
	}
	if complete {
		t.prune(wanted)
	}

	failures := []transferFailure{}
	waiting, left := t.prepare(ctx, near, far, &failures)
	t.setStatus(func(s *thumbsStatus) { *s = thumbsStatus{Waiting: waiting, Todo: left, Failures: failures} })
	return ctx.Err() == nil && complete && len(failures) == 0 && (waiting == "" || waiting == "full")
}

// Photos that were deleted don't need a picture anymore. New ones may not have
// been found yet.
func (t *thumbs) prune(wanted map[string]bool) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if t.load() != nil {
		return
	}
	for name, entry := range t.known {
		if !wanted[strings.TrimSuffix(name, coverSuffix)] && time.Since(entry.used) > thumbUsePrecision {
			t.forget(name)
		}
	}
}

// Something is always left for what is shown.
func (t *thumbs) isFull() bool {
	limit := t.app.state.get().Thumbs.bytes()
	t.mutex.Lock()
	defer t.mutex.Unlock()
	return t.used >= limit/100*85
}

// Returns why something is still missing and how much that is.
func (t *thumbs) prepare(ctx context.Context, near []thumbJob, far []thumbJob, failures *[]transferFailure) (string, int) {
	var done atomic.Int64
	todo := len(near) + len(far)
	if todo == 0 {
		return "", 0
	}
	if free := freeSpace(t.app.dir); free >= 0 && free < offlineSpace {
		return "full", todo
	}
	obstacle := func() string {
		t.mutex.Lock()
		held := time.Now().Before(t.held)
		t.mutex.Unlock()
		if held {
			return "paused"
		} else if t.isFull() {
			return "full"
		} else if !t.app.isUnmetered() {
			return "wifi"
		}
		return ""
	}
	if waiting := obstacle(); waiting == "paused" || waiting == "full" {
		return waiting, todo
	}

	if todo > thumbQuiet {
		t.app.host.Working("thumbs", true)
		defer t.app.host.Working("thumbs", false)
	}
	defer os.RemoveAll(t.temp)
	t.setStatus(func(s *thumbsStatus) { *s = thumbsStatus{Running: true, Todo: todo} })
	t.work(ctx, near, &done, failures)
	waiting := obstacle()
	if len(far) == 0 || waiting != "" || ctx.Err() != nil {
		return waiting, todo - int(done.Load())
	}
	// This only returns early if using the internet would cost something.
	paid, cancel := t.app.whileUnmetered(ctx)
	defer cancel()
	t.work(paid, far, &done, failures)
	left := todo - int(done.Load())
	if left > 0 {
		waiting = obstacle()
	}
	return waiting, left
}

func (t *thumbs) work(ctx context.Context, jobs []thumbJob, done *atomic.Int64, failures *[]transferFailure) {
	rb := rcbridge.RbNewTransfer()
	defer rb.Cancel()
	defer context.AfterFunc(ctx, rb.Cancel)()
	var next, failed atomic.Int64
	var mutex sync.Mutex
	var group sync.WaitGroup
	for range thumbLoaders {
		group.Go(func() {
			for ctx.Err() == nil && failed.Load() < thumbMaxFailures && !t.isFull() {
				i := int(next.Add(1)) - 1
				if i >= len(jobs) {
					return
				}
				if err := t.create(ctx, rb, jobs[i]); err != nil {
					if ctx.Err() == nil && !isNotFound(err) {
						failed.Add(1)
						mutex.Lock()
						message := friendly(err)
						if !slices.ContainsFunc(*failures, func(f transferFailure) bool { return f.Message == message }) {
							*failures = append(*failures, transferFailure{jobs[i].item.Name, message})
						}
						mutex.Unlock()
					}
					continue
				}
				failed.Store(0)
				done.Add(1)
				t.setStatus(func(s *thumbsStatus) { s.Done = int(done.Load()) })
			}
		})
	}
	group.Wait()
}

// Only returns an error if it makes sense to try it again.
func (t *thumbs) create(ctx context.Context, rb *rcbridge.RbTransfer, job thumbJob) error {
	defer t.lock(job.name)()
	if t.has(job.name) {
		return nil
	}
	a, source := t.app, job.local
	if source == "" && videoTypes[extension(job.item.Name)] {
		// Downloading all of it only for a picture would be a waste.
		source = job.item.ID
	} else if source == "" {
		path, err := a.fetchTo(rb, t.temp, job.item.ID)
		if err != nil {
			return err
		}
		defer os.Remove(path)
		source = filepath.ToSlash(path)
	}
	picture, err := a.newPicture(ctx, source, photoSize)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		t.put(job.name, []byte("-"))
		return nil
	}
	t.put(job.name, picture.Data)
	return nil
}

// Download a file to a new temporary one. The caller has to delete it.
func (a *App) fetchTo(rb *rcbridge.RbTransfer, dir string, id string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, randomID()+"."+extension(nameOf(id)))
	var err error
	if a.offline.isUsable(id) {
		err = a.offline.save(id, path)
	} else {
		err = rb.DownloadFile(id, path)
	}
	if err != nil {
		os.Remove(path)
	}
	return path, err
}
