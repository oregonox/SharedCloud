// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"sync"

	"rcbridge"
)

// Nobody looks through more than this.
const (
	searchLimit = 1000
	photosLimit = 20000
)

type foundItem struct {
	Item
	Parent string `json:"parent"`
	Place  string `json:"place"`
	// When a photo was taken. This is 0 if it is unknown and -1 if the file
	// doesn't say anything about it.
	Taken int64 `json:"taken,omitempty"`
}

type searchResult struct {
	Items    []foundItem       `json:"items"`
	Total    int               `json:"total"`
	Loading  bool              `json:"loading"`
	Failures []transferFailure `json:"failures"`
}

// The names of all files in some places. They are only loaded once, so that the
// result can be updated while typing.
type search struct {
	rb     *rcbridge.RbSearch
	places []string

	mutex    sync.Mutex
	pending  int
	failures []transferFailure
}

func newSearch(places []string, excluded []string, withHashes bool, changed func()) *search {
	s := &search{
		rb:       rcbridge.RbNewSearch(),
		places:   places,
		pending:  len(places),
		failures: []transferFailure{},
	}
	s.rb.WithHashes = withHashes
	for _, doc := range excluded {
		// A whole cloud may be encrypted.
		if !isRoot(doc) {
			s.rb.Exclude(doc)
		}
	}

	for i, place := range places {
		go func() {
			var err error
			if isLocal(place) {
				err = s.loadLocal(i, place)
			} else {
				var rbErr rcbridge.RbError
				if !s.rb.LoadRemote(i, place, &rbErr) {
					err = rbErr.AsError()
				}
			}

			s.mutex.Lock()
			s.pending--
			if err != nil {
				s.failures = append(s.failures, transferFailure{place, friendly(err)})
			}
			s.mutex.Unlock()
			changed()
		}()
	}
	return s
}

func (s *search) loadLocal(place int, root string) error {
	type folder struct {
		id     string
		hidden bool
	}
	folders := []folder{{root, false}}

	for len(folders) > 0 {
		dir := folders[len(folders)-1]
		folders = folders[:len(folders)-1]

		items, err := listLocal(dir.id)
		if err != nil {
			if dir.id == root {
				return err
			}
			// Some folders are always inaccessible.
			continue
		}
		for _, item := range items {
			hidden := dir.hidden || item.Hidden
			if !s.rb.Add(place, item.ID, dir.id, item.Name, item.Dir, item.Size, item.Modified, hidden) {
				return errCancelled
			}
			// Links could lead back to the same folder.
			if item.Dir && !item.link {
				folders = append(folders, folder{item.ID, hidden})
			}
		}
	}
	return nil
}

func (s *search) newResult() searchResult {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return searchResult{
		Items:    []foundItem{},
		Loading:  s.pending > 0,
		Failures: append([]transferFailure{}, s.failures...),
	}
}

func toItem(entry *rcbridge.RbSearchItem) Item {
	return Item{
		ID:       entry.Doc,
		Name:     entry.Name,
		Dir:      entry.IsDir,
		Size:     entry.Size,
		Modified: entry.ModTime,
		Hidden:   isHiddenName(entry.Name),
	}
}

// All files with these extensions, starting with the newest one.
func (s *search) findTypes(extensions []string, hidden bool) searchResult {
	result := s.newResult()
	found := s.rb.FindTypes(extensions, hidden, photosLimit)
	result.Total = found.Total
	for i := range found.Size() {
		entry := found.Get(i)
		result.Items = append(result.Items, foundItem{Item: toItem(entry), Parent: entry.Parent, Place: s.places[entry.Place]})
	}
	return result
}

func (s *search) find(query string, hidden bool) searchResult {
	// The last files may be added at any time, so check this before searching.
	result := s.newResult()

	found := s.rb.Find(query, hidden, searchLimit)
	result.Total = found.Total
	for i := range found.Size() {
		entry := found.Get(i)
		item := foundItem{Parent: entry.Parent, Place: s.places[entry.Place]}

		if isLocal(entry.Doc) {
			current, err := statLocal(entry.Doc)
			if err != nil {
				// It was deleted in the meantime.
				result.Total--
				continue
			}
			item.Item = current
		} else {
			item.Item = toItem(entry)
		}
		result.Items = append(result.Items, item)
	}
	return result
}

func (s *search) cancel() {
	s.rb.Cancel()
}
