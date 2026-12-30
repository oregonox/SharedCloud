// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"rcbridge"
)

// What to do with files that already exist in the target folder.
type conflictMode string

const (
	keepBoth conflictMode = "both"
	replace  conflictMode = "replace"
	skip     conflictMode = "skip"
)

type transferRequest struct {
	Sources []string `json:"sources"`
	Target  string   `json:"target"`
	Move    bool     `json:"move"`
	// Empty if there are no conflicts, as far as the user knows.
	Conflict conflictMode `json:"conflict"`
}

func (r *transferRequest) parents() []string {
	var parents []string
	seen := map[string]bool{}
	for _, source := range r.Sources {
		if parent := parentID(source); !seen[parent] {
			seen[parent] = true
			parents = append(parents, parent)
		}
	}
	return parents
}

type transferFailure struct {
	Name    string `json:"name"`
	Message string `json:"message"`
}

type transferResult struct {
	Files     int               `json:"files"`
	Skipped   int               `json:"skipped"`
	Failures  []transferFailure `json:"failures"`
	Cancelled bool              `json:"cancelled"`
}

type transferProgress struct {
	Name       string `json:"name"`
	Files      int    `json:"files"`
	TotalFiles int    `json:"totalFiles"`
	Bytes      int64  `json:"bytes"`
	TotalBytes int64  `json:"totalBytes"`
}

type node struct {
	item     Item
	children []node
	err      error
}

// Copies or moves files between any places.
//
// When moving, a source is only deleted once its copy is complete and verified.
// Folders are only deleted if there is nothing left in them.
type transfer struct {
	request transferRequest
	rb      *rcbridge.RbTransfer
	// Called when something in a cloud was moved without copying it.
	onRenamed func(old string, new string)
	// Called for everything that was moved, no matter how.
	onMoved func(old string, new string)
	// Whether other apps are still saving to a cloud.
	isUploading func(remote string) bool

	cancelled atomic.Bool
	mutex     sync.Mutex
	progress  transferProgress
	size      int64
	local     int64
	start     int64

	result transferResult
	// The sources can be in different folders and have the same name. They must
	// never replace each other.
	written map[string]bool
}

func newTransfer(request transferRequest) *transfer {
	return &transfer{
		request: request,
		rb:      rcbridge.RbNewTransfer(),
		written: map[string]bool{},
		result:  transferResult{Failures: []transferFailure{}},
	}
}

// This can be called at any time.
func (t *transfer) cancel() {
	t.cancelled.Store(true)
	t.rb.Cancel()
}

// This can be called at any time.
func (t *transfer) getProgress() transferProgress {
	t.mutex.Lock()
	defer t.mutex.Unlock()

	progress := t.progress
	// Failed attempts are counted too, so this has to be limited.
	progress.Bytes += max(0, min(t.rb.Bytes()-t.start+t.local, t.size))
	return progress
}

func (t *transfer) update(change func()) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	change()
}

func (t *transfer) fail(name string, err error) {
	// Cancelling makes the current operation fail.
	if !t.cancelled.Load() {
		t.result.Failures = append(t.result.Failures, transferFailure{name, friendly(err)})
	}
}

// Run the whole transfer. Problems with a file do not prevent the other ones
// from working.
func (t *transfer) run() transferResult {
	defer func() {
		t.rb.Cancel()
		forget(t.request.Target)
		for _, parent := range t.request.parents() {
			forget(parent)
		}
	}()

	items, err := list(t.request.Target)
	if err != nil {
		t.fail(nameOf(t.request.Target), err)
		return t.finish()
	}
	existing := newTargetNames(t.request.Target, items)
	if err := t.checkReady(); err != nil {
		t.fail("", err)
		return t.finish()
	}

	var nodes []node
	for _, id := range t.request.Sources {
		if t.cancelled.Load() {
			break
		}

		source, err := t.stat(id)
		if err == nil {
			err = checkTarget(source.ID, t.request.Target, t.request.Move)
		}
		if err == nil {
			var moved bool
			if moved, err = t.moveDirectly(source, existing); moved {
				continue
			}
		}
		if err != nil {
			t.fail(nameOf(id), err)
			continue
		}
		nodes = append(nodes, t.plan(source))
	}

	for _, n := range nodes {
		t.transferNode(n, t.request.Target, existing)
	}

	return t.finish()
}

// Files that were changed by another app may still be uploading. They would be
// transferred in their old version, which would then be the only one left when
// moving.
func (t *transfer) checkReady() error {
	if t.isUploading == nil {
		return nil
	}
	for _, id := range t.request.Sources {
		if !isLocal(id) && t.isUploading(remoteOf(id)) {
			return errUploading
		}
	}
	return nil
}

func (t *transfer) finish() transferResult {
	t.result.Cancelled = t.cancelled.Load()
	return t.result
}

// Copying a folder into itself makes no sense.
func checkTarget(source string, target string, move bool) error {
	if sameID(source, target) || isInside(target, source) {
		return errIntoItself
	}
	if move && sameID(parentID(source), target) {
		return errAlreadyHere
	}
	return nil
}

func (t *transfer) stat(id string) (Item, error) {
	if isRoot(id) {
		return Item{}, errName
	}
	if isLocal(id) {
		return statLocal(id)
	}

	items, err := listCloud(parentID(id))
	if err != nil {
		return Item{}, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}
	return Item{}, errNotFound
}

func (t *transfer) plan(item Item) node {
	t.update(func() { t.progress.Name = item.Name })

	if item.link && item.Dir {
		return node{item: item, err: errLink}
	}
	if !item.Dir {
		t.update(func() {
			t.progress.TotalFiles++
			t.progress.TotalBytes += max(item.Size, 0)
		})
		return node{item: item}
	}
	if t.cancelled.Load() {
		return node{item: item, err: errCancelled}
	}

	items, err := list(item.ID)
	n := node{item: item, err: err}
	for _, child := range items {
		n.children = append(n.children, t.plan(child))
	}
	return n
}

func (t *transfer) targetName(item Item, existing *targetNames) string {
	name := existing.convert(item.Name)
	conflicting := existing.find(name)

	if t.request.Conflict == keepBoth || conflicting != nil && t.written[conflicting.ID] {
		return existing.unique(name, item.Dir)
	}
	return name
}

// Move without copying the contents. This returns false if it isn't possible.
func (t *transfer) moveDirectly(source Item, existing *targetNames) (bool, error) {
	target := t.request.Target
	if !t.request.Move || isLocal(source.ID) != isLocal(target) {
		return false, nil
	}

	name := existing.convert(source.Name)
	if t.request.Conflict == keepBoth {
		name = existing.unique(name, source.Dir)
	} else if existing.find(name) != nil {
		return false, nil
	}
	targetID := childID(target, name)

	t.update(func() { t.progress.Name = source.Name })

	if isLocal(source.ID) {
		err := moveLocal(source.ID, targetID)
		if err == errNotDirectly || isOtherVolume(err) {
			return false, nil
		} else if err != nil {
			return false, err
		}
	} else {
		if remoteOf(source.ID) != remoteOf(target) {
			return false, nil
		}
		var rbErr rcbridge.RbError
		if !t.rb.Move(source.ID, targetID, &rbErr) {
			return false, rbErr.AsError()
		}
		if t.onRenamed != nil {
			t.onRenamed(source.ID, targetID)
		}
	}
	t.moved(source.ID, targetID)

	source.ID, source.Name = targetID, name
	existing.add(source)
	t.written[targetID] = true
	t.result.Files++
	return true, nil
}

// Returns whether everything was transferred.
func (t *transfer) transferNode(n node, parent string, existing *targetNames) bool {
	if t.cancelled.Load() {
		return false
	}

	t.update(func() { t.progress.Name = n.item.Name })

	var complete bool
	err := n.err
	if err == nil {
		if n.item.Dir {
			complete, err = t.transferDir(n, parent, existing)
		} else {
			complete, err = t.transferFile(n.item, parent, existing)
		}
	}
	if err != nil {
		t.fail(n.item.Name, err)
		complete = false
	}

	if !n.item.Dir {
		t.update(func() {
			t.size, t.local, t.start = 0, 0, t.rb.Bytes()
			t.progress.Bytes += max(n.item.Size, 0)
			t.progress.Files++
		})
	}
	return complete
}

func (t *transfer) transferDir(n node, parent string, existing *targetNames) (bool, error) {
	name := t.targetName(n.item, existing)

	var target Item
	var items []Item
	var err error
	if conflicting := existing.find(name); conflicting == nil {
		if target, err = createDir(parent, name); err != nil {
			return false, err
		}
		existing.add(target)
		t.written[target.ID] = true
	} else if !conflicting.Dir {
		return false, errTypeConflict
	} else {
		target = *conflicting
		if items, err = list(target.ID); err != nil {
			return false, err
		}
	}

	complete := true
	children := newTargetNames(target.ID, items)
	for _, child := range n.children {
		complete = t.transferNode(child, target.ID, children) && complete
	}
	forget(target.ID)

	if t.request.Move && complete && !t.cancelled.Load() {
		forget(n.item.ID)

		// Something may have been added in the meantime.
		remaining, err := list(n.item.ID)
		if err != nil {
			return false, err
		} else if len(remaining) > 0 {
			return false, nil
		}
		if err := t.removeSource(n.item); err != nil {
			return false, err
		}
		t.moved(n.item.ID, target.ID)
		return true, nil
	}
	return complete, nil
}

func (t *transfer) moved(old string, new string) {
	if t.onMoved != nil {
		t.onMoved(old, new)
	}
}

// The contents have already been transferred and folders are empty.
func (t *transfer) removeSource(item Item) error {
	if isLocal(item.ID) {
		return removeLocal(item.ID)
	}
	return removeFromCloud(item.ID)
}

func (t *transfer) transferFile(item Item, parent string, existing *targetNames) (bool, error) {
	name := t.targetName(item, existing)
	conflicting := existing.find(name)
	if conflicting != nil {
		if t.request.Conflict == skip {
			t.result.Skipped++
			return false, nil
		} else if conflicting.Dir {
			return false, errTypeConflict
		} else if t.request.Conflict != replace {
			// It has appeared since the user was asked.
			return false, errExists
		} else if sameID(conflicting.ID, item.ID) {
			return false, errSameFile
		}
		// Keep the exact name of the file that is replaced.
		name = conflicting.Name
	}
	target := childID(parent, name)

	t.update(func() {
		t.start = t.rb.Bytes()
		t.size = max(item.Size, 0)
	})

	var err error
	switch {
	case isLocal(target):
		err = t.save(item, parent, target, conflicting != nil)
	case isLocal(item.ID):
		err = t.upload(item, target)
	default:
		var rbErr rcbridge.RbError
		if !t.rb.Copy(item.ID, target, &rbErr) {
			err = rbErr.AsError()
			if errors.Is(err, syscall.EINVAL) {
				err = errSameFile
			}
		}
	}
	if err != nil {
		return false, err
	}

	existing.add(Item{ID: target, Name: name})
	t.written[target] = true
	t.result.Files++

	if t.request.Move {
		if isLocal(item.ID) {
			// Another program may have written to it in the meantime.
			current, err := statLocal(item.ID)
			if err != nil {
				return false, err
			} else if current.Size != item.Size || current.Modified != item.Modified {
				return false, errChanged
			}
		}
		if err := t.removeSource(item); err != nil {
			return false, err
		}
		t.moved(item.ID, target)
	}
	return true, nil
}

func (t *transfer) upload(item Item, target string) error {
	in, err := openLocal(item.ID)
	if err != nil {
		return err
	}
	defer in.Close()
	return t.rb.UploadFrom(in, target, item.Modified)
}

// Save to the device. This uses a temporary name, so there is never an
// incomplete file with the final name, and an existing file is only replaced
// once the new one is complete.
func (t *transfer) save(item Item, parent string, target string, replaces bool) (err error) {
	temp := childID(parent, tempName())
	if replaces && isLocal(item.ID) && isSameLocalFile(item.ID, target) {
		return errSameFile
	}

	created := false
	defer func() {
		if err != nil && created {
			removeLocal(temp)
		}
	}()
	out, err := createLocal(temp)
	if err != nil {
		return err
	}
	created = true
	if isLocal(item.ID) {
		err = t.copyLocal(item.ID, out)
	} else {
		err = t.rb.DownloadTo(item.ID, out)
	}
	if err != nil {
		return err
	}
	if t.cancelled.Load() {
		return errCancelled
	}

	if isDocument(target) {
		return t.finishDocument(temp, target, replaces)
	}
	path := filepath.FromSlash(target)
	if item.Modified > 0 {
		setModified(filepath.FromSlash(temp), item.Modified)
	}
	if !replaces {
		if _, err := os.Lstat(path); err == nil {
			return errExists
		}
	}
	// Existing files are replaced in a single step.
	return os.Rename(filepath.FromSlash(temp), path)
}

// Give a complete file its name. The old one is still there if anything goes
// wrong.
func (t *transfer) finishDocument(temp string, target string, replaces bool) error {
	if !replaces {
		return moveLocal(temp, target)
	}

	backup := childID(parentID(target), tempName())
	if err := moveLocal(target, backup); err != nil {
		return err
	}
	if err := moveLocal(temp, target); err != nil {
		if restoreErr := moveLocal(backup, target); restoreErr != nil {
			return fmt.Errorf("%w (%s)", err, nameOf(backup))
		}
		return err
	}
	return removeLocal(backup)
}

func tempName() string {
	return tempPrefix + randomID() + tempSuffix
}

// The target is always closed.
func (t *transfer) copyLocal(source string, out *os.File) error {
	written, size, err := func() (int64, int64, error) {
		in, err := openLocal(source)
		if err != nil {
			return 0, 0, err
		}
		defer in.Close()
		info, err := in.Stat()
		if err != nil {
			return 0, 0, err
		}
		size := int64(-1)
		if info.Mode().IsRegular() {
			size = info.Size()
		}
		written, err := io.Copy(&countingWriter{t, out}, in)
		return written, size, err
	}()
	if err == nil {
		err = rcbridge.SyncFile(out)
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil && size >= 0 && written != size {
		return fmt.Errorf("expected %d bytes, but received %d", size, written)
	}
	return err
}

type countingWriter struct {
	t   *transfer
	out io.Writer
}

func (w *countingWriter) Write(data []byte) (int, error) {
	if w.t.cancelled.Load() {
		return 0, errCancelled
	}
	n, err := w.out.Write(data)
	w.t.update(func() { w.t.local += int64(n) })
	return n, err
}

// What exists in a target folder.
type targetNames struct {
	local bool
	items map[string]*Item
}

func newTargetNames(dir string, items []Item) *targetNames {
	names := &targetNames{local: isLocal(dir), items: map[string]*Item{}}
	for _, item := range items {
		names.add(item)
	}
	return names
}

// Clouds distinguish between uppercase and lowercase, but the device does not.
func (n *targetNames) key(name string) string {
	if n.local {
		return strings.ToLower(name)
	}
	return name
}

func (n *targetNames) convert(name string) string {
	if n.local {
		return toLocalName(name)
	}
	return name
}

func (n *targetNames) find(name string) *Item {
	return n.items[n.key(name)]
}

func (n *targetNames) unique(name string, isDir bool) string {
	return uniqueFileName(name, isDir, func(name string) bool { return n.find(name) != nil })
}

func (n *targetNames) add(item Item) {
	n.items[n.key(item.Name)] = &item
}

// Count what already exists in the target folder.
func countConflicts(request transferRequest) (int, error) {
	items, err := list(request.Target)
	if err != nil {
		return 0, err
	}
	names := map[string]bool{}
	for _, item := range items {
		names[strings.ToLower(item.Name)] = true
	}

	count := 0
	for _, source := range request.Sources {
		if err := checkTarget(source, request.Target, request.Move); err != nil {
			return 0, err
		}
		// A copy in the same folder always gets a new name.
		if sameID(parentID(source), request.Target) {
			continue
		}
		name := nameOf(source)
		if isLocal(request.Target) {
			name = toLocalName(name)
		}
		if names[strings.ToLower(name)] {
			count++
		}
	}
	return count, nil
}
