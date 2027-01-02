// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"slices"
	"sync"
)

// Listing more folders at once is not faster.
const maxFavoriteLists = 4

// Everything that is needed for showing it before its folder was loaded.
type favorite struct {
	ID  string `json:"id"`
	Dir bool   `json:"dir"`
}

func (f favorite) item() Item {
	return Item{ID: f.ID, Name: nameOf(f.ID), Dir: f.Dir, Size: -1, Hidden: isHiddenName(nameOf(f.ID))}
}

type favoriteItem struct {
	Item
	Parent string `json:"parent"`
	// The folder was loaded, but this isn't in it anymore.
	Missing bool `json:"missing,omitempty"`
}

type favoriteList struct {
	Items    []favoriteItem    `json:"items"`
	Failures []transferFailure `json:"failures"`
}

func isAt(id string, dir string) bool {
	return sameID(id, dir) || isInside(id, dir)
}

// Only the ones that can be reached. The others are kept because a cloud can be
// connected again and a drive can be plugged in again.
func visibleFavorites(all []favorite, h *home) []Item {
	places := []string{}
	for _, place := range h.Places {
		places = append(places, place.ID)
	}
	for _, group := range h.Commons {
		if group.Files != "" {
			places = append(places, group.Files)
		}
	}

	items := []Item{}
	for _, f := range all {
		for _, place := range places {
			if isAt(f.ID, place) {
				items = append(items, f.item())
				break
			}
		}
	}
	return items
}

func (a *App) setFavorites(changes []favorite, add bool) ([]Item, error) {
	for _, f := range changes {
		if f.ID == "" || isRoot(f.ID) {
			return nil, errName
		}
	}
	a.state.change(func(s *stateData) {
		for _, f := range changes {
			s.removeFavorites(func(other string) bool { return sameID(other, f.ID) })
			if add {
				s.Favorites = append(s.Favorites, f)
			}
		}
	})
	a.shared.changed()
	h, err := a.home()
	if err != nil {
		return nil, err
	}
	return h.Favorites, nil
}

// Always creates a new slice because the old one may be in use.
func (s *stateData) removeFavorites(matches func(id string) bool) {
	left := []favorite{}
	for _, f := range s.Favorites {
		if !matches(f.ID) {
			left = append(left, f)
		}
	}
	s.Favorites = left
}

// Whether something is a favorite or contains one. This avoids writing the state
// for every single file that is moved or deleted.
func (a *App) hasFavorites(id string) bool {
	for _, f := range a.state.get().Favorites {
		if isAt(f.ID, id) {
			return true
		}
	}
	return false
}

// Favorites follow what they refer to.
func (a *App) favoritesMoved(from string, to string) {
	if !a.hasFavorites(from) {
		return
	}
	a.state.change(func(s *stateData) {
		var moved []favorite
		s.removeFavorites(func(id string) bool { return !isAt(id, from) && sameID(id, to) })
		for _, f := range s.Favorites {
			if sameID(f.ID, from) {
				f.ID = to
			} else if isInside(f.ID, from) {
				f.ID = childID(to, f.ID[len(childID(from, "")):])
			}
			moved = append(moved, f)
		}
		s.Favorites = moved
	})
	a.shared.changed()
}

func (a *App) favoritesDeleted(id string) {
	if a.hasFavorites(id) {
		a.state.change(func(s *stateData) {
			s.removeFavorites(func(other string) bool { return isAt(other, id) })
		})
		a.shared.changed()
	}
}

// Get the details of all favorites. Every folder is only listed once.
func (a *App) listFavorites(forgetFirst bool) (*favoriteList, error) {
	h, err := a.home()
	if err != nil {
		return nil, err
	}

	result := &favoriteList{Items: make([]favoriteItem, len(h.Favorites)), Failures: []transferFailure{}}
	byParent := map[string][]int{}
	for i, item := range h.Favorites {
		parent := parentID(item.ID)
		result.Items[i] = favoriteItem{Item: item, Parent: parent}
		byParent[parent] = append(byParent[parent], i)
	}

	var mutex sync.Mutex
	var group sync.WaitGroup
	slots := make(chan struct{}, maxFavoriteLists)
	for parent, indices := range byParent {
		group.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()

			if forgetFirst {
				forget(parent)
			}
			items, err := list(parent)
			if err != nil && !isNotFound(err) {
				mutex.Lock()
				defer mutex.Unlock()
				result.Failures = append(result.Failures, transferFailure{parent, friendly(err)})
				return
			}
			for _, i := range indices {
				found := false
				for _, item := range items {
					if sameID(item.ID, result.Items[i].ID) {
						result.Items[i].Item = item
						found = true
						break
					}
				}
				result.Items[i].Missing = !found
			}
		})
	}
	group.Wait()
	return result, nil
}

// The folders that the user has chosen for the page with the photos, see
// photochoice.js. They are changed if they are in what was moved or deleted.
func (a *App) photoFoldersChanged(at string, change func(id string) string) {
	for _, key := range []string{"photoFolders", "photoHidden"} {
		ids, _ := a.state.get().Prefs[key].([]any)
		if !slices.ContainsFunc(ids, func(id any) bool { text, _ := id.(string); return text != "" && isAt(text, at) }) {
			continue
		}
		changed := []any{}
		for _, value := range ids {
			id, _ := value.(string)
			if id != "" && isAt(id, at) {
				id = change(id)
			}
			if id != "" && !slices.Contains(changed, any(id)) {
				changed = append(changed, id)
			}
		}
		a.state.change(func(s *stateData) { s.Prefs[key] = changed })
	}
}
