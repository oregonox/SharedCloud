// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Searching in the text of documents. This only works for folders that the user
// has chosen because every document has to be downloaded once. Their texts are
// kept on the device, and they are encrypted because some of the folders are too.

const (
	contentList = "liste.bin"

	contentLoaders = 3
	// More results aren't useful.
	contentLimit = 200
	// Texts that are kept in the memory while searching.
	contentCacheSize = 32 << 20

	contentCheckInterval = 15 * time.Minute
	contentRetryInterval = 5 * time.Minute
	contentFreshTime     = 10 * time.Minute
	// Something is wrong with the connection.
	contentMaxFailures = 4
)

type contentDoc struct {
	ID string `json:"id"`
	// These show whether it was changed.
	Size     int64 `json:"size"`
	Modified int64 `json:"modified"`
	// The file with the text. It is empty if there is none.
	Text string `json:"text,omitempty"`
	// Whether the document can't be read at all.
	Failed bool `json:"failed,omitempty"`
}

type contentStatus struct {
	Folders []string `json:"folders"`
	Reading bool     `json:"reading"`
	// How many documents were read since this was started, and how many there are.
	Done int `json:"done"`
	Todo int `json:"todo"`
	// How many documents can be searched, how many have no text, and how many are
	// broken, protected, or too large.
	Documents int `json:"documents"`
	Empty     int `json:"empty"`
	Failed    int `json:"failed"`
	// Whether something is only read as soon as there is Wi-Fi.
	Waiting  bool              `json:"waiting"`
	Failures []transferFailure `json:"failures"`
}

type contents struct {
	app *App
	dir string

	wake    chan struct{}
	closing chan struct{}
	ended   chan struct{}
	started atomic.Bool
	// Increased if the current run has to start again.
	version atomic.Int64
	// Only the newest search is interesting.
	searches atomic.Int64
	// Reading a document can need a lot of memory.
	parsing sync.Mutex

	mutex  sync.Mutex
	gcm    cipher.AEAD
	docs   map[string]contentDoc
	stored time.Time
	// When everything was last up to date.
	checked  time.Time
	status   contentStatus
	informed time.Time
	// Documents that could not be downloaded. They are only tried again after
	// starting the app because there may be a lot of them.
	skipped map[string]contentDoc

	cacheMutex sync.Mutex
	cache      map[string]string
	cacheSize  int
}

func newContents(app *App) *contents {
	return &contents{
		app:     app,
		dir:     filepath.Join(app.dir, "contenu"),
		wake:    make(chan struct{}, 1),
		closing: make(chan struct{}),
		ended:   make(chan struct{}),
		skipped: map[string]contentDoc{},
		cache:   map[string]string{},
	}
}

// The files.

// The mutex must be held.
func (c *contents) load() error {
	if c.gcm != nil {
		return nil
	}
	password, err := c.app.configPassword()
	if err != nil {
		return err
	}
	key, err := hkdf.Key(sha256.New, []byte(password), nil, "MesDrives contenu", 32)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return err
	}
	c.gcm, c.docs = gcm, map[string]contentDoc{}

	// Whatever was being read when the app was closed.
	os.RemoveAll(c.tempDir())
	var docs []contentDoc
	if data, err := c.read(gcm, contentList); err == nil {
		err = json.Unmarshal(data, &docs)
	} else if !os.IsNotExist(err) {
		// It belongs to another configuration, so it can only be created again.
		os.RemoveAll(c.dir)
	}
	names := map[string]bool{contentList: true}
	for _, doc := range docs {
		c.docs[doc.ID] = doc
		names[doc.Text] = true
	}
	// The app may have been closed before the list was written.
	entries, _ := os.ReadDir(c.dir)
	for _, entry := range entries {
		if !names[entry.Name()] {
			os.RemoveAll(filepath.Join(c.dir, entry.Name()))
		}
	}
	return nil
}

func (c *contents) tempDir() string { return filepath.Join(c.dir, "tmp") }

func (c *contents) write(name string, data []byte) error {
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	writer.Write(data)
	if err := writer.Close(); err != nil {
		return err
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return err
	}
	return writeFile(filepath.Join(c.dir, name), c.gcm.Seal(nil, nil, packed.Bytes(), []byte(name)))
}

func (c *contents) read(gcm cipher.AEAD, name string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(c.dir, name))
	if err != nil {
		return nil, err
	}
	if data, err = gcm.Open(nil, nil, data, []byte(name)); err != nil {
		return nil, err
	}
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(reader)
}

// The mutex must be held.
func (c *contents) store() {
	docs := make([]contentDoc, 0, len(c.docs))
	for _, doc := range c.docs {
		docs = append(docs, doc)
	}
	if data, err := json.Marshal(docs); err == nil {
		c.write(contentList, data)
	}
	c.stored = time.Now()
}

// The mutex must be held.
func (c *contents) forget(id string) {
	if doc, ok := c.docs[id]; ok {
		delete(c.docs, id)
		if doc.Text != "" {
			os.Remove(filepath.Join(c.dir, doc.Text))
		}
	}
}

// Delete everything, also if it can't be read anymore.
func (c *contents) reset() {
	c.version.Add(1)
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.gcm, c.docs = nil, nil
	os.RemoveAll(c.dir)
	c.clearCache()
}

// The folders.

func (c *contents) folders() []string { return c.app.state.get().Contents }

func isInAny(id string, folders []string) bool {
	return slices.ContainsFunc(folders, func(dir string) bool { return isAt(id, dir) })
}

func (c *contents) set(id string, add bool) (any, error) {
	if id == "" {
		return nil, errNotFound
	}
	c.app.state.change(func(s *stateData) {
		folders := []string{}
		for _, folder := range s.Contents {
			// The new one includes everything in it.
			if !sameID(folder, id) && !(add && isInside(folder, id)) {
				folders = append(folders, folder)
			}
		}
		if add && !isInAny(id, folders) {
			folders = append(folders, id)
		}
		s.Contents = folders
	})
	if err := c.prune(); err != nil {
		return nil, err
	}
	c.restart()
	return c.getStatus()
}

// Delete the texts that are not needed anymore.
func (c *contents) prune() error {
	folders := c.folders()
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if len(folders) == 0 {
		if _, err := os.Stat(c.dir); os.IsNotExist(err) {
			return nil
		}
	}
	if err := c.load(); err != nil {
		return err
	}
	changed := false
	for id := range c.docs {
		if !isInAny(id, folders) {
			c.forget(id)
			changed = true
		}
	}
	if len(folders) == 0 {
		return os.RemoveAll(c.dir)
	}
	if changed {
		c.store()
	}
	return nil
}

// Whether a folder has something to do with the chosen ones.
func (c *contents) concerns(id string) bool {
	return slices.ContainsFunc(c.folders(), func(dir string) bool { return isAt(id, dir) || isInside(dir, id) })
}

func (c *contents) moved(from string, to string) {
	if !c.concerns(from) && !c.concerns(to) {
		return
	}
	rename := func(id string) string { return renamedID(id, from, to) }
	c.app.state.change(func(s *stateData) {
		folders := []string{}
		for _, folder := range s.Contents {
			folders = append(folders, rename(folder))
		}
		s.Contents = folders
	})

	c.mutex.Lock()
	if c.load() == nil {
		for id, doc := range c.docs {
			if renamed := rename(id); renamed != id {
				delete(c.docs, id)
				c.forget(renamed)
				doc.ID = renamed
				c.docs[renamed] = doc
			}
		}
		c.store()
	}
	c.mutex.Unlock()
	c.prune()
	c.restart()
}

func (c *contents) deleted(id string) {
	if !c.concerns(id) {
		return
	}
	c.app.state.change(func(s *stateData) {
		s.Contents = slices.DeleteFunc(slices.Clone(s.Contents), func(folder string) bool { return isAt(folder, id) })
	})
	c.mutex.Lock()
	if c.load() == nil {
		for other := range c.docs {
			if isAt(other, id) {
				c.forget(other)
			}
		}
		c.store()
	}
	c.mutex.Unlock()
	c.prune()
}

// Something in these folders is different now.
func (c *contents) changed(ids ...string) {
	if slices.ContainsFunc(ids, c.concerns) {
		c.request()
	}
}

// Reading the documents.

func (c *contents) request() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *contents) restart() {
	c.version.Add(1)
	c.request()
}

// Called when the user opens the app.
func (c *contents) check() {
	c.mutex.Lock()
	fresh := time.Since(c.checked) < contentFreshTime
	c.mutex.Unlock()
	if !fresh {
		c.request()
	}
}

func (c *contents) start() {
	c.started.Store(true)
	go c.loop()
}

func (c *contents) loop() {
	defer close(c.ended)
	c.request()
	for {
		interval := contentCheckInterval
		c.mutex.Lock()
		if time.Since(c.checked) > contentCheckInterval {
			interval = contentRetryInterval
		}
		c.mutex.Unlock()

		timer := time.NewTimer(interval)
		select {
		case <-c.closing:
			timer.Stop()
			return
		case <-c.wake:
		case <-timer.C:
		}
		timer.Stop()
		c.run()
	}
}

func (c *contents) close() {
	c.version.Add(1)
	close(c.closing)
}

// Wait until nothing is running anymore after closing it.
func (c *contents) wait() {
	if c.started.Load() {
		<-c.ended
	}
}

func (c *contents) setStatus(change func(*contentStatus)) {
	c.mutex.Lock()
	change(&c.status)
	inform := !c.status.Reading || time.Since(c.informed) > 500*time.Millisecond
	if inform {
		c.informed = time.Now()
	}
	c.mutex.Unlock()
	if inform {
		if status, err := c.getStatus(); err == nil {
			c.app.emit("contents", status)
		}
	}
}

func (c *contents) getStatus() (*contentStatus, error) {
	folders := c.folders()
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if len(folders) > 0 {
		if err := c.load(); err != nil {
			return nil, err
		}
	}
	status := c.status
	status.Folders = append([]string{}, folders...)
	status.Failures = append([]transferFailure{}, status.Failures...)
	status.Documents, status.Empty, status.Failed = 0, 0, 0
	for _, doc := range c.docs {
		switch {
		case doc.Text != "":
			status.Documents++
		case doc.Failed:
			status.Failed++
		default:
			status.Empty++
		}
	}
	return &status, nil
}

func (c *contents) run() {
	version := c.version.Load()
	isCurrent := func() bool { return c.version.Load() == version }
	folders := c.folders()
	if c.prune() != nil {
		return
	}
	if len(folders) == 0 {
		c.setStatus(func(s *contentStatus) { *s = contentStatus{} })
		return
	}
	h, err := c.app.home()
	if err != nil {
		return
	}
	configs, err := remoteConfigs()
	if err != nil {
		return
	}
	for _, id := range folders {
		if _, ok := configs[remoteOf(id)]; !isLocal(id) && !ok {
			// Nobody can open these documents anymore.
			c.deleted(id)
		}
	}
	folders = c.folders()

	waiting := false
	if !c.app.isUnmetered() {
		folders = slices.DeleteFunc(slices.Clone(folders), func(id string) bool {
			waiting = waiting || !isLocal(id)
			return !isLocal(id)
		})
	}
	c.setStatus(func(s *contentStatus) {
		*s = contentStatus{Reading: true, Waiting: waiting, Failures: s.Failures}
	})

	found, failures := c.find(folders, h.Hidden, isCurrent)
	if !isCurrent() {
		return
	}
	todo := c.compare(folders, found, failures)
	c.setStatus(func(s *contentStatus) { s.Todo, s.Failures = len(todo), failures })

	complete := c.readAll(todo, isCurrent) && !waiting && len(failures) == 0
	c.mutex.Lock()
	if c.gcm != nil {
		c.store()
	}
	if complete {
		c.checked = time.Now()
	}
	c.mutex.Unlock()
	c.setStatus(func(s *contentStatus) { s.Reading, s.Done, s.Todo = false, 0, 0 })
}

// Get all documents in some folders.
func (c *contents) find(folders []string, hidden []string, isCurrent func() bool) ([]foundItem, []transferFailure) {
	if len(folders) == 0 {
		return nil, []transferFailure{}
	}
	changed := make(chan struct{}, len(folders))
	s := newSearch(folders, hidden, false, func() { changed <- struct{}{} })
	defer s.cancel()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for s.newResult().Loading {
		select {
		case <-changed:
		case <-ticker.C:
		}
		if !isCurrent() {
			return nil, nil
		}
	}
	result := s.findTypes(documentExtensions(), true)
	return result.Items, result.Failures
}

// Forget what was deleted and return what has to be read.
func (c *contents) compare(folders []string, found []foundItem, failures []transferFailure) []Item {
	complete := slices.DeleteFunc(slices.Clone(folders), func(id string) bool {
		return slices.ContainsFunc(failures, func(f transferFailure) bool { return f.Name == id })
	})
	exists := map[string]bool{}
	var todo []Item

	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.docs == nil {
		return nil
	}
	for _, item := range found {
		// Word creates these while a document is open.
		if strings.HasPrefix(item.Name, "~$") {
			continue
		}
		exists[item.ID] = true
		isSame := func(doc contentDoc, ok bool) bool {
			return ok && doc.Size == item.Size && doc.Modified == item.Modified
		}
		doc, ok := c.docs[item.ID]
		skipped, wasSkipped := c.skipped[item.ID]
		if !isSame(doc, ok) && !isSame(skipped, wasSkipped) {
			todo = append(todo, item.Item)
		}
	}
	if len(found) < photosLimit {
		for id := range c.docs {
			if !exists[id] && isInAny(id, complete) {
				c.forget(id)
			}
		}
	}
	c.store()
	return todo
}

// Returns whether nothing is missing.
func (c *contents) readAll(todo []Item, isCurrent func() bool) bool {
	if err := os.MkdirAll(c.tempDir(), 0o700); err != nil {
		return false
	}
	defer os.RemoveAll(c.tempDir())

	next := make(chan Item)
	var failures atomic.Int64
	var metered, incomplete atomic.Bool
	var group sync.WaitGroup
	for range contentLoaders {
		group.Go(func() {
			for item := range next {
				if err := c.readOne(item); err == nil {
					failures.Store(0)
				} else {
					incomplete.Store(true)
					failures.Add(1)
				}
				c.setStatus(func(s *contentStatus) { s.Done++ })
			}
		})
	}
	for _, item := range todo {
		if !isCurrent() || failures.Load() >= contentMaxFailures {
			incomplete.Store(true)
			break
		}
		if !isLocal(item.ID) && (metered.Load() || !c.app.isUnmetered()) {
			if !metered.Swap(true) {
				c.setStatus(func(s *contentStatus) { s.Waiting = true })
			}
			incomplete.Store(true)
			continue
		}
		next <- item
	}
	close(next)
	group.Wait()
	return !incomplete.Load()
}

// This only fails if the document can't be downloaded right now.
func (c *contents) readOne(item Item) error {
	doc := contentDoc{ID: item.ID, Size: item.Size, Modified: item.Modified}
	text := ""
	if item.Size > maxDocumentSize {
		doc.Failed = true
	} else {
		path := filepath.Join(c.tempDir(), randomID())
		defer os.Remove(path)
		if err := c.app.fetch(item.ID, path); err != nil {
			if isNotFound(err) {
				return nil
			}
			c.mutex.Lock()
			c.skipped[item.ID] = doc
			c.mutex.Unlock()
			return err
		}
		c.parsing.Lock()
		var err error
		text, err = guarded(func() (string, error) { return readDocumentText(path, item.Name) })
		c.parsing.Unlock()
		doc.Failed = err != nil
	}

	folders := c.folders()
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.gcm == nil || !isInAny(item.ID, folders) {
		// The user doesn't want this anymore.
		return nil
	}
	if text != "" {
		doc.Text = randomID() + ".bin"
		if err := c.write(doc.Text, []byte(text)); err != nil {
			return err
		}
	}
	c.forget(item.ID)
	c.docs[item.ID] = doc
	if time.Since(c.stored) > 10*time.Second {
		c.store()
	}
	return nil
}

// Searching.

type foundContent struct {
	foundItem
	Snippet snippet `json:"snippet"`
}

type contentResult struct {
	Items []foundContent `json:"items"`
	Total int            `json:"total"`
}

func (c *contents) folded(gcm cipher.AEAD, name string) (string, error) {
	c.cacheMutex.Lock()
	text, ok := c.cache[name]
	c.cacheMutex.Unlock()
	if ok {
		return text, nil
	}
	data, err := c.read(gcm, name)
	if err != nil {
		return "", err
	}
	text = foldText(string(data))
	c.cacheMutex.Lock()
	defer c.cacheMutex.Unlock()
	if _, ok := c.cache[name]; !ok && c.cacheSize+len(text) <= contentCacheSize {
		c.cache[name] = text
		c.cacheSize += len(text)
	}
	return text, nil
}

func (c *contents) clearCache() {
	c.cacheMutex.Lock()
	defer c.cacheMutex.Unlock()
	c.cache, c.cacheSize = map[string]string{}, 0
}

// Find the documents that contain all words, starting with the newest one.
func (c *contents) search(query string, places []string, hidden bool) (*contentResult, error) {
	own := c.searches.Add(1)
	result := &contentResult{Items: []foundContent{}}
	q := newTextQuery(query)
	folders := c.folders()
	if !q.isValid() || len(folders) == 0 {
		return result, nil
	}

	c.mutex.Lock()
	if err := c.load(); err != nil {
		c.mutex.Unlock()
		return nil, err
	}
	gcm := c.gcm
	docPlaces := map[string]string{}
	var docs []contentDoc
	for id, doc := range c.docs {
		if doc.Text == "" {
			continue
		}
		place, ok := "", false
		for _, dir := range places {
			if isAt(id, dir) && (!ok || len(dir) > len(place)) {
				place, ok = dir, true
			}
		}
		// The place itself may be in a hidden folder.
		if ok && (hidden || !strings.Contains("/"+id[min(len(place), len(id)):], "/.")) {
			docPlaces[id] = place
			docs = append(docs, doc)
		}
	}
	c.mutex.Unlock()
	slices.SortFunc(docs, func(a, b contentDoc) int {
		if a.Modified != b.Modified {
			return int(max(-1, min(1, b.Modified-a.Modified)))
		}
		return strings.Compare(a.ID, b.ID)
	})

	matches := make([]bool, len(docs))
	var next atomic.Int64
	var group sync.WaitGroup
	for range min(4, runtime.NumCPU()) {
		group.Go(func() {
			for i := int(next.Add(1)) - 1; i < len(docs) && c.searches.Load() == own; i = int(next.Add(1)) - 1 {
				// Texts that were deleted in the meantime don't match.
				text, err := c.folded(gcm, docs[i].Text)
				matches[i] = err == nil && q.matches(text)
			}
		})
	}
	group.Wait()
	if c.searches.Load() != own {
		return nil, errCancelled
	}

	for i, doc := range docs {
		if !matches[i] {
			continue
		}
		if result.Total++; len(result.Items) >= contentLimit {
			continue
		}
		data, err := c.read(gcm, doc.Text)
		if err != nil {
			result.Total--
			continue
		}
		name := nameOf(doc.ID)
		result.Items = append(result.Items, foundContent{
			foundItem: foundItem{
				Item:   Item{ID: doc.ID, Name: name, Size: doc.Size, Modified: doc.Modified, Hidden: isHiddenName(name)},
				Parent: parentID(doc.ID), Place: docPlaces[doc.ID],
			},
			Snippet: q.snippet(string(data)),
		})
	}
	return result, nil
}

// Everything that has to follow when files are changed by the app.

func (a *App) moved(from string, to string) {
	a.favoritesMoved(from, to)
	a.photoFoldersChanged(from, func(id string) string { return renamedID(id, from, to) })
	a.contents.moved(from, to)
	a.backup.moved(from, to)
	a.offline.moved(from, to)
	a.google.moved(from, to)
	a.albumsMoved(from, to)
	a.linksMoved(from, to)
}

func (a *App) deleted(id string) {
	a.favoritesDeleted(id)
	a.photoFoldersChanged(id, func(string) string { return "" })
	a.contents.deleted(id)
	a.backup.deleted(id)
	a.offline.deleted(id)
	a.linksDeleted(id)
}

// The files are still there, but nobody can open them here anymore.
func (a *App) disconnected(remote string) {
	a.contents.deleted(remote + ":")
	// Encrypted folders in it.
	a.contents.restart()
	a.offline.deleted(remote + ":")
}

func (a *App) changed(ids ...string) {
	a.common.changed(ids...)
	a.contents.changed(ids...)
	a.offline.changed(ids...)
}
