// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package rcbridge

import (
	"cmp"
	"context"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"unicode"

	rfs "github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/fspath"
	"github.com/rclone/rclone/fs/hash"
	"github.com/rclone/rclone/fs/walk"
	"golang.org/x/text/unicode/norm"
)

// RbSearchItem is a file or a folder that was found.
type RbSearchItem struct {
	// Which call has added it.
	Place int
	// The document, the local path, or whatever was passed to Add.
	Doc    string
	Parent string
	Name   string
	IsDir  bool
	// These are unknown for local files, which are fast to look up.
	Size    int64
	ModTime int64
	// Only if the cloud sends it together with the name.
	MD5 string

	folded string
	hidden bool
}

// RbSearchResult contains the found items in no particular order.
type RbSearchResult struct {
	// This can be higher than the number of items.
	Total int
	items []*RbSearchItem
}

func (r *RbSearchResult) Size() int {
	return len(r.items)
}

func (r *RbSearchResult) Get(index int) *RbSearchItem {
	return r.items[index]
}

// RbSearch keeps the names of all files in some places in memory, so that the
// result can be updated while typing. Everything can be used concurrently.
type RbSearch struct {
	// Set this before loading anything if the checksums are needed.
	WithHashes bool

	ctx    context.Context
	cancel context.CancelFunc

	mutex    sync.Mutex
	items    []*RbSearchItem
	excluded []string
}

// RbNewSearch creates an empty search.
func RbNewSearch() *RbSearch {
	ctx, cancel := context.WithCancel(context.Background())
	return &RbSearch{ctx: ctx, cancel: cancel}
}

// Cancel stops loading and frees the memory.
func (s *RbSearch) Cancel() {
	s.cancel()

	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.items = nil
}

// Exclude ignores a folder. This must be called before loading anything.
func (s *RbSearch) Exclude(doc string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.excluded = append(s.excluded, doc)
}

// Create an item without copying parts of its path.
func newSearchItem(place int, doc string, name string) *RbSearchItem {
	parent := doc[:len(doc)-len(name)]
	if len(parent) > 1 {
		parent = strings.TrimSuffix(parent, "/")
	}

	return &RbSearchItem{
		Place:  place,
		Doc:    doc,
		Parent: parent,
		Name:   doc[len(doc)-len(name):],
		Size:   -1,
	}
}

// Ignore differences that nobody wants to think about when searching.
func foldName(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFKD.String(name))
}

func isInside(doc string, parent string) bool {
	if strings.HasSuffix(parent, ":") || strings.HasSuffix(parent, "/") {
		return strings.HasPrefix(doc, parent)
	}
	return doc == parent || strings.HasPrefix(doc, parent+"/")
}

func hasHiddenPart(relative string) bool {
	return strings.HasPrefix(relative, ".") || strings.Contains(relative, "/.")
}

func (s *RbSearch) add(items []*RbSearchItem) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	if err := s.ctx.Err(); err != nil {
		return err
	}

next:
	for _, item := range items {
		for _, excluded := range s.excluded {
			if isInside(item.Doc, excluded) {
				continue next
			}
		}
		item.folded = foldName(item.Name)
		if item.folded == item.Name {
			// Free the second copy.
			item.folded = item.Name
		}
		s.items = append(s.items, item)
	}
	return nil
}

// Add a single item, for places that can't be loaded by this class.
func (s *RbSearch) Add(place int, doc string, parent string, name string, isDir bool, size int64, modTimeMs int64, hidden bool) bool {
	return s.add([]*RbSearchItem{{
		Place:   place,
		Doc:     doc,
		Parent:  parent,
		Name:    name,
		IsDir:   isDir,
		Size:    size,
		ModTime: modTimeMs,
		hidden:  hidden || strings.HasPrefix(name, "."),
	}}) == nil
}

// Remove an item with everything in it.
func (s *RbSearch) Remove(doc string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	var remaining []*RbSearchItem
	for _, item := range s.items {
		if !isInside(item.Doc, doc) {
			remaining = append(remaining, item)
		}
	}
	s.items = remaining
}

func (s *RbSearch) loadRemote(place int, doc string) (err error) {
	defer recoverAsError(&err)

	remote, dir, err := fspath.SplitFs(doc)
	if err != nil {
		return err
	}
	f, err := getFs(remote)
	if err != nil {
		return err
	}
	slowModTime := f.Features().SlowModTime
	// All known clouds with this type of checksum have it in their listings.
	hashes := s.WithHashes && !f.Features().SlowHash && f.Hashes().Contains(hash.MD5)

	// This uses only a few requests if the cloud supports it.
	return walk.ListR(s.ctx, f, dir, true, -1, walk.ListAll, func(entries rfs.DirEntries) error {
		items := make([]*RbSearchItem, 0, len(entries))

		for _, entry := range entries {
			item := newSearchItem(
				place, fspath.JoinRootPath(remote, entry.Remote()), path.Base(entry.Remote()))
			item.hidden = hasHiddenPart(
				strings.TrimPrefix(strings.TrimPrefix(entry.Remote(), dir), "/"))
			if _, ok := entry.(rfs.Directory); ok {
				item.IsDir = true
			} else {
				item.Size = entry.Size()
				if o, ok := entry.(rfs.Object); ok && hashes {
					item.MD5, _ = o.Hash(s.ctx, hash.MD5)
				}
			}
			if !slowModTime {
				item.ModTime = entry.ModTime(s.ctx).UnixMilli()
			}
			items = append(items, item)
		}

		return s.add(items)
	})
}

// LoadRemote adds everything in a folder of a remote. What was already found is
// kept on failure.
func (s *RbSearch) LoadRemote(place int, doc string, errOut *RbError) bool {
	if err := s.loadRemote(place, doc); err != nil {
		assignError(errOut, err, syscall.EIO)
		return false
	}

	return true
}

func (s *RbSearch) loadLocal(place int, root string) error {
	return filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			if file == root {
				return err
			}
			// Some folders are always inaccessible.
			return nil
		} else if file == root {
			return nil
		}

		item := newSearchItem(place, file, entry.Name())
		item.IsDir = entry.IsDir()
		item.hidden = hasHiddenPart(strings.TrimPrefix(file[len(root):], "/"))
		return s.add([]*RbSearchItem{item})
	})
}

// LoadLocal adds everything in a folder on the device.
func (s *RbSearch) LoadLocal(place int, root string, errOut *RbError) bool {
	if err := s.loadLocal(place, root); err != nil {
		assignError(errOut, err, syscall.EIO)
		return false
	}

	return true
}

// FindTypes returns the newest files that have one of the extensions, which are
// in lowercase.
func (s *RbSearch) FindTypes(extensions []string, hidden bool, limit int) *RbSearchResult {
	types := map[string]bool{}
	for _, extension := range extensions {
		types["."+extension] = true
	}

	s.mutex.Lock()
	defer s.mutex.Unlock()
	found := map[string]struct{}{}
	result := &RbSearchResult{}
	for _, item := range s.items {
		if item.IsDir || item.hidden && !hidden || !types[path.Ext(item.folded)] {
			continue
		}
		if _, ok := found[item.Doc]; !ok {
			found[item.Doc] = struct{}{}
			result.items = append(result.items, item)
		}
	}
	slices.SortFunc(result.items, func(a, b *RbSearchItem) int {
		return cmp.Or(cmp.Compare(b.ModTime, a.ModTime), cmp.Compare(a.Doc, b.Doc))
	})
	result.Total = len(result.items)
	result.items = result.items[:min(limit, len(result.items))]
	return result
}

// Files returns all files that aren't smaller than a size, starting with the
// largest one.
func (s *RbSearch) Files(minSize int64) *RbSearchResult {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	found := map[string]struct{}{}
	result := &RbSearchResult{}
	for _, item := range s.items {
		if item.IsDir || item.hidden || item.Size < minSize {
			continue
		}
		// Google Drive allows several files with the same name in a folder, but
		// only one of them can be used.
		if _, ok := found[item.Doc]; !ok {
			found[item.Doc] = struct{}{}
			result.items = append(result.items, item)
		}
	}
	slices.SortFunc(result.items, func(a, b *RbSearchItem) int {
		return cmp.Or(cmp.Compare(b.Size, a.Size), cmp.Compare(a.Doc, b.Doc))
	})
	result.Total = len(result.items)
	return result
}

// Find returns the items whose names contain all words. Upper case, accents, and
// the order of the words don't matter. Google Drive allows several files with the
// same name in a folder. Only one of them can be used, so they count as one.
func (s *RbSearch) Find(query string, hidden bool, limit int) *RbSearchResult {
	result := &RbSearchResult{}
	words := strings.Fields(foldName(query))
	if len(words) == 0 {
		return result
	}

	s.mutex.Lock()
	defer s.mutex.Unlock()
	found := map[string]struct{}{}

next:
	for _, item := range s.items {
		if item.hidden && !hidden {
			continue
		}
		for _, word := range words {
			if !strings.Contains(item.folded, word) {
				continue next
			}
		}

		if _, ok := found[item.Doc]; ok {
			continue
		}
		found[item.Doc] = struct{}{}

		result.Total++
		if len(result.items) < limit {
			result.items = append(result.items, item)
		}
	}

	return result
}
