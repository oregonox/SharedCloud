// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Albums only remember which photos are in them. The interface also finds a photo
// by its name, size, and date. So it stays in the album if it is moved or if only
// the copy in the cloud is left.
type album struct {
	ID    string       `json:"id"`
	Name  string       `json:"name"`
	Items []albumPhoto `json:"items"`
}

type albumPhoto struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

func (a *App) albums() []album {
	albums := append([]album{}, a.state.get().Albums...)
	slices.SortStableFunc(albums, func(a, b album) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return albums
}

// Returns the new list. The function must not change any slices because the old
// ones may be in use.
func (a *App) changeAlbums(change func([]album) ([]album, error)) ([]album, error) {
	var err error
	a.state.change(func(s *stateData) {
		var albums []album
		if albums, err = change(slices.Clone(s.Albums)); err == nil {
			s.Albums = albums
		}
	})
	a.shared.changed()
	return a.albums(), err
}

func checkAlbumName(albums []album, name string, except string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 100 {
		return "", clearError("Donnez un nom à l'album, de 100 caractères au plus.")
	}
	for _, other := range albums {
		if other.ID != except && strings.EqualFold(other.Name, name) {
			return "", clearError("Un album porte déjà ce nom.")
		}
	}
	return name, nil
}

func (a *App) createAlbum(name string, photos []albumPhoto) ([]album, error) {
	return a.changeAlbums(func(albums []album) ([]album, error) {
		name, err := checkAlbumName(albums, name, "")
		id := fmt.Sprint(time.Now().UnixMilli())
		for slices.ContainsFunc(albums, func(other album) bool { return other.ID == id }) {
			id += "0"
		}
		return append(albums, album{id, name, addPhotos(nil, photos)}), err
	})
}

func addPhotos(old []albumPhoto, added []albumPhoto) []albumPhoto {
	photos := append([]albumPhoto{}, old...)
	known := map[string]bool{}
	for _, photo := range photos {
		known[photo.ID] = true
	}
	for _, photo := range added {
		if photo.ID != "" && !known[photo.ID] {
			known[photo.ID] = true
			photos = append(photos, photo)
		}
	}
	return photos
}

// Change a single album.
func (a *App) changeAlbum(id string, change func([]album, *album) error) ([]album, error) {
	return a.changeAlbums(func(albums []album) ([]album, error) {
		index := slices.IndexFunc(albums, func(other album) bool { return other.ID == id })
		if index < 0 {
			return nil, clearError("Cet album n'existe plus.")
		}
		err := change(albums, &albums[index])
		return albums, err
	})
}

func (a *App) renameAlbum(id string, name string) ([]album, error) {
	return a.changeAlbum(id, func(albums []album, target *album) error {
		name, err := checkAlbumName(albums, name, id)
		if err == nil {
			target.Name = name
		}
		return err
	})
}

func (a *App) deleteAlbum(id string) ([]album, error) {
	return a.changeAlbums(func(albums []album) ([]album, error) {
		return slices.DeleteFunc(albums, func(other album) bool { return other.ID == id }), nil
	})
}

func (a *App) updateAlbum(id string, added []albumPhoto, removed []string) ([]album, error) {
	return a.changeAlbum(id, func(_ []album, target *album) error {
		photos := addPhotos(target.Items, added)
		target.Items = slices.DeleteFunc(photos, func(photo albumPhoto) bool { return slices.Contains(removed, photo.ID) })
		return nil
	})
}

func (a *App) albumsMoved(from string, to string) {
	isIn := func(photo albumPhoto) bool { return isAt(photo.ID, from) }
	if !slices.ContainsFunc(a.state.get().Albums, func(album album) bool { return slices.ContainsFunc(album.Items, isIn) }) {
		return
	}
	a.changeAlbums(func(albums []album) ([]album, error) {
		for i := range albums {
			photos := slices.Clone(albums[i].Items)
			for j, photo := range photos {
				if isIn(photo) {
					photos[j].ID = renamedID(photo.ID, from, to)
					photos[j].Name = nameOf(photos[j].ID)
				}
			}
			albums[i].Items = photos
		}
		return albums, nil
	})
}
