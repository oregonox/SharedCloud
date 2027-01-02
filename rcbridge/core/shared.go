// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"rcbridge"
)

// Albums and favorites are the same on all devices. They are kept in a file next
// to the files of the first common folder, so they are encrypted in the same way.
//
// Devices can change something at the same time or without a connection. So the
// file doesn't only contain the current state, but also when every single thing
// was added or removed. Merging two versions always gives the same result, no
// matter which device does it or how often.

const (
	sharedName    = "albums.json.gz"
	sharedVersion = 1
	sharedLimit   = 64 << 20

	sharedInterval = 10 * time.Minute
	sharedRetry    = 5 * time.Minute
	// When looking for changes of other devices is useful.
	sharedFresh = 2 * time.Minute
	// Several things are often changed one after another.
	sharedDelay = 2 * time.Second
	// A cloud without a connection is tried for a long time.
	sharedTimeout = time.Minute
	// Removed things are remembered for devices that are rarely used.
	sharedMemory = 365 * 24 * time.Hour
)

// When something was added, changed, or removed.
type sharedTime struct {
	At   int64 `json:"at"`
	Gone bool  `json:"gone,omitempty"`
}

func (t sharedTime) compare(other sharedTime) int {
	if result := cmp.Compare(t.At, other.At); result != 0 || t.Gone == other.Gone {
		return result
	} else if t.Gone {
		return 1
	}
	return -1
}

type sharedFavorite struct {
	sharedTime
	Dir bool `json:"dir,omitempty"`
}

type sharedPhoto struct {
	sharedTime
	// Empty if it was only on a device. The others can still find a copy by its
	// name, size, and date.
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

func (p albumPhoto) key() string {
	return strconv.FormatInt(p.Size, 10) + "/" + strconv.FormatInt(p.Modified, 10) + "/" + p.Name
}

type sharedAlbum struct {
	sharedTime
	Name string `json:"name"`
	// The album with the same name that has the photos now.
	Into   string                 `json:"into,omitempty"`
	Photos map[string]sharedPhoto `json:"photos,omitempty"`
}

// None of the maps is ever changed because they may be in use.
type sharedData struct {
	Version   int                       `json:"version"`
	Favorites map[string]sharedFavorite `json:"favorites"`
	Albums    map[string]sharedAlbum    `json:"albums"`
}

type sharedState struct {
	// What is known about all devices.
	Data sharedData `json:"data"`
	// The favorites that were added to the list of this device. Others may refer
	// to a cloud that isn't connected here.
	Favorites []string `json:"favorites"`
	// How other devices call the accounts that were renamed here.
	Names map[string]string `json:"names"`
	// When everything was last the same in all clouds.
	Success int64 `json:"success"`
}

// Prefer the newer one, and always the same one if both are from the same time.
func newer[T any](a T, b T, compare func(T, T) int) T {
	result := compare(a, b)
	if result == 0 {
		first, _ := json.Marshal(a)
		second, _ := json.Marshal(b)
		result = bytes.Compare(first, second)
	}
	if result < 0 {
		return b
	}
	return a
}

func mergeMaps[T any](a map[string]T, b map[string]T, merge func(T, T) T) map[string]T {
	result := make(map[string]T, max(len(a), len(b)))
	maps.Copy(result, a)
	for key, value := range b {
		if other, ok := result[key]; ok {
			value = merge(other, value)
		}
		result[key] = value
	}
	return result
}

func mergePhotos(a map[string]sharedPhoto, b map[string]sharedPhoto) map[string]sharedPhoto {
	return mergeMaps(a, b, func(a sharedPhoto, b sharedPhoto) sharedPhoto {
		return newer(a, b, func(a sharedPhoto, b sharedPhoto) int { return a.compare(b.sharedTime) })
	})
}

func mergeShared(a sharedData, b sharedData) sharedData {
	return sharedData{
		Version: sharedVersion,
		Favorites: mergeMaps(a.Favorites, b.Favorites, func(a sharedFavorite, b sharedFavorite) sharedFavorite {
			return newer(a, b, func(a sharedFavorite, b sharedFavorite) int { return a.compare(b.sharedTime) })
		}),
		Albums: mergeMaps(a.Albums, b.Albums, func(a sharedAlbum, b sharedAlbum) sharedAlbum {
			photos := mergePhotos(a.Photos, b.Photos)
			a.Photos, b.Photos = nil, nil
			result := newer(a, b, func(a sharedAlbum, b sharedAlbum) int { return a.compare(b.sharedTime) })
			result.Photos = photos
			return result
		}),
	}
}

// Put albums with the same name together, and forget what was removed long ago.
// The result only depends on the data, so all devices do the same.
func (d sharedData) tidied(now time.Time) sharedData {
	before := now.Add(-sharedMemory).UnixMilli()
	isOld := func(t sharedTime) bool { return t.Gone && t.At < before }

	albums := maps.Clone(d.Albums)
	first := map[string]string{}
	ids := slices.Sorted(maps.Keys(albums))
	for _, id := range ids {
		album := albums[id]
		if album.Gone {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(album.Name))
		if other, ok := first[name]; ok {
			album.At, album.Gone, album.Into = album.At+1, true, other
			albums[id] = album
		} else {
			first[name] = id
		}
	}
	for _, id := range ids {
		album := albums[id]
		if !album.Gone || len(album.Photos) == 0 {
			continue
		}
		// Another device may have added something in the meantime.
		target := album.Into
		for range len(albums) {
			if !albums[target].Gone {
				break
			}
			target = albums[target].Into
		}
		if other, ok := albums[target]; ok && !other.Gone {
			other.Photos = mergePhotos(other.Photos, album.Photos)
			albums[target] = other
		}
		album.Photos = nil
		albums[id] = album
	}
	for id, album := range albums {
		if isOld(album.sharedTime) {
			delete(albums, id)
			continue
		}
		photos := maps.Clone(album.Photos)
		maps.DeleteFunc(photos, func(_ string, photo sharedPhoto) bool { return isOld(photo.sharedTime) })
		album.Photos = photos
		albums[id] = album
	}

	favorites := maps.Clone(d.Favorites)
	maps.DeleteFunc(favorites, func(_ string, f sharedFavorite) bool { return isOld(f.sharedTime) })
	return sharedData{sharedVersion, favorites, albums}
}

func (d sharedData) equals(other sharedData) bool {
	first, _ := json.Marshal(d)
	second, _ := json.Marshal(other)
	return bytes.Equal(first, second)
}

// Translates between the IDs of this device and the ones for all devices. The
// names of accounts can be different, and the original of a common folder can be
// in another cloud.
type sharedIDs struct {
	// The beginning of the IDs here and everywhere.
	local  map[string]string
	shared map[string]string
}

func newSharedIDs(configs map[string]remoteConfig, names map[string]string) sharedIDs {
	ids := sharedIDs{map[string]string{}, map[string]string{}}
	add := func(local string, shared string) {
		ids.shared[local] = shared
		if _, ok := ids.local[shared]; !ok {
			ids.local[shared] = local
		}
	}
	for _, group := range commonGroups(configs) {
		if main := group.main(); main != nil {
			add(main.files(), "commun/"+group.name)
		}
	}
	for _, remote := range slices.Sorted(maps.Keys(configs)) {
		if shared := sharedAccount(configs, names, remote); shared != "" {
			add(remote+":", shared)
		}
	}
	return ids
}

// Nothing if other devices can't know which account this is.
func sharedAccount(configs map[string]remoteConfig, names map[string]string, remote string) string {
	config := configs[remote]
	kind := config["type"]
	if kind == "" || isCommonMember(config) || strings.Contains(remote, testSuffix) {
		return ""
	}
	if id := config["drive_id"]; kind == typeKdrive && id != "" {
		return kind + "/#" + id
	} else if email := config["email"]; kind == typeFilen && email != "" {
		sum := sha256.Sum256([]byte(strings.ToLower(email)))
		return kind + "/#" + hex.EncodeToString(sum[:8])
	}
	if name, ok := names[remote]; ok {
		return kind + "/" + name
	}
	for other, name := range names {
		// Another account had this name before.
		if name == remote && other != remote && configs[other]["type"] == kind {
			return ""
		}
	}
	return kind + "/" + remote
}

func (ids sharedIDs) toShared(id string) string {
	if isLocal(id) {
		return ""
	}
	for local, shared := range ids.shared {
		if isInside(id, local) {
			return shared + ":" + id[len(childID(local, "")):]
		}
	}
	return ""
}

func (ids sharedIDs) toLocal(id string) string {
	prefix, path, _ := strings.Cut(id, ":")
	if local, ok := ids.local[prefix]; ok && path != "" {
		return childID(local, path)
	}
	return ""
}

// The time of a change that must win against what is known.
func (t sharedTime) next(now time.Time, gone bool) sharedTime {
	return sharedTime{max(now.UnixMilli(), t.At+1), gone}
}

// Find out what was changed on this device since the last time.
func (s *stateData) recordShared(ids sharedIDs, now time.Time) {
	old := s.Shared.Data
	favorites := maps.Clone(old.Favorites)
	if favorites == nil {
		favorites = map[string]sharedFavorite{}
	}
	current := map[string]bool{}
	for _, f := range s.Favorites {
		key := ids.toShared(f.ID)
		if key == "" {
			continue
		}
		current[key] = true
		if entry, ok := favorites[key]; !ok || entry.Gone {
			favorites[key] = sharedFavorite{entry.next(now, false), f.Dir}
		}
	}
	for _, key := range s.Shared.Favorites {
		// Without its cloud, nobody knows whether it was removed.
		if entry, ok := favorites[key]; ok && !entry.Gone && !current[key] && ids.toLocal(key) != "" {
			favorites[key] = sharedFavorite{entry.next(now, true), entry.Dir}
		}
	}

	albums := maps.Clone(old.Albums)
	if albums == nil {
		albums = map[string]sharedAlbum{}
	}
	known := map[string]bool{}
	for _, album := range s.Albums {
		known[album.ID] = true
		entry, ok := albums[album.ID]
		if !ok || entry.Gone || entry.Name != album.Name {
			entry.sharedTime, entry.Name, entry.Into = entry.next(now, false), album.Name, ""
		}
		photos := maps.Clone(entry.Photos)
		if photos == nil {
			photos = map[string]sharedPhoto{}
		}
		current := map[string]bool{}
		for _, photo := range album.Items {
			key := photo.key()
			current[key] = true
			if other, ok := photos[key]; !ok || other.Gone {
				photos[key] = sharedPhoto{other.next(now, false), ids.toShared(photo.ID), photo.Name, photo.Size, photo.Modified}
			}
		}
		for key, photo := range photos {
			if !photo.Gone && !current[key] {
				photo.sharedTime = photo.next(now, true)
				photos[key] = photo
			}
		}
		entry.Photos = photos
		albums[album.ID] = entry
	}
	for id, entry := range albums {
		if !entry.Gone && !known[id] {
			entry.sharedTime, entry.Photos = entry.next(now, true), nil
			albums[id] = entry
		}
	}
	s.Shared.Data = sharedData{sharedVersion, favorites, albums}
}

// Sorted by when they were added.
func sortedShared[T any](entries map[string]T, when func(T) sharedTime) []string {
	keys := []string{}
	for key, entry := range entries {
		if !when(entry).Gone {
			keys = append(keys, key)
		}
	}
	slices.SortFunc(keys, func(a string, b string) int {
		return cmp.Or(cmp.Compare(when(entries[a]).At, when(entries[b]).At), strings.Compare(a, b))
	})
	return keys
}

// Show what is known now. Everything that still exists stays as it is. Returns
// whether something is different.
func (s *stateData) applyShared(ids sharedIDs) bool {
	changed := false
	favorites := []favorite{}
	current := map[string]bool{}
	for _, f := range s.Favorites {
		key := ids.toShared(f.ID)
		if key != "" && s.Shared.Data.Favorites[key].Gone {
			changed = true
			continue
		}
		current[key] = true
		favorites = append(favorites, f)
	}
	applied := []string{}
	for _, key := range sortedShared(s.Shared.Data.Favorites, func(f sharedFavorite) sharedTime { return f.sharedTime }) {
		if id := ids.toLocal(key); id != "" && !current[key] {
			favorites = append(favorites, favorite{id, s.Shared.Data.Favorites[key].Dir})
			current[key], changed = true, true
		}
		if current[key] || slices.Contains(s.Shared.Favorites, key) {
			applied = append(applied, key)
		}
	}
	s.Favorites, s.Shared.Favorites = favorites, applied

	albums := []album{}
	known := map[string]bool{}
	apply := func(target album) {
		entry := s.Shared.Data.Albums[target.ID]
		if target.Name != entry.Name {
			target.Name, changed = entry.Name, true
		}
		photos := []albumPhoto{}
		current := map[string]bool{}
		for _, photo := range target.Items {
			key := photo.key()
			if other, ok := entry.Photos[key]; ok && !other.Gone {
				current[key] = true
				photos = append(photos, photo)
			} else {
				changed = true
			}
		}
		for _, key := range sortedShared(entry.Photos, func(p sharedPhoto) sharedTime { return p.sharedTime }) {
			if !current[key] {
				photo := entry.Photos[key]
				// IDs have to be unique, but this can't be a file.
				id := cmp.Or(ids.toLocal(photo.ID), ":"+key)
				photos = append(photos, albumPhoto{id, photo.Name, photo.Size, photo.Modified})
				changed = true
			}
		}
		target.Items = photos
		albums = append(albums, target)
	}
	for _, target := range s.Albums {
		if entry, ok := s.Shared.Data.Albums[target.ID]; ok && !entry.Gone {
			known[target.ID] = true
			apply(target)
		} else {
			changed = true
		}
	}
	for _, id := range sortedShared(s.Shared.Data.Albums, func(a sharedAlbum) sharedTime { return a.sharedTime }) {
		if !known[id] {
			changed = true
			apply(album{ID: id, Name: s.Shared.Data.Albums[id].Name})
		}
	}
	s.Albums = albums
	return changed
}

type shared struct {
	app    *App
	worker *worker

	mutex   sync.Mutex
	timer   *time.Timer
	problem string
}

func newShared(app *App) *shared {
	s := &shared{app: app}
	s.worker = newWorker(sharedInterval, sharedRetry, s.run)
	return s
}

// Something was changed on this device.
func (s *shared) changed() {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.timer == nil {
		s.timer = time.AfterFunc(sharedDelay, s.worker.request)
	} else {
		s.timer.Reset(sharedDelay)
	}
}

// Look for changes of other devices, unless that was done a moment ago.
func (s *shared) refresh() {
	if s.worker.isOld(sharedFresh) {
		s.worker.request()
	}
}

// Every device has to use the same folder, even if it can't be used right now.
func sharedGroup(configs map[string]remoteConfig) *commonGroup {
	for _, group := range commonGroups(configs) {
		if !group.deleting {
			return group
		}
	}
	return nil
}

var errNewerVersion = clearError("Un autre appareil utilise une version plus récente de MesDrives. Mettez aussi celle-ci à jour.")

func readShared(ctx context.Context, path string) (sharedData, error) {
	var data sharedData
	packed, err := rcbridge.RbDocRead(ctx, path, sharedLimit)
	if isNotFound(err) {
		return data, nil
	} else if err != nil {
		return data, err
	}
	var plain []byte
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	if err == nil {
		plain, err = io.ReadAll(io.LimitReader(reader, sharedLimit))
	}
	if err == nil {
		err = json.Unmarshal(plain, &data)
	}
	if err != nil {
		// It is damaged. This device writes what it knows, and so do the others.
		return sharedData{}, nil
	} else if data.Version > sharedVersion {
		return data, errNewerVersion
	}
	return data, nil
}

func writeShared(ctx context.Context, path string, data sharedData) error {
	plain, err := json.Marshal(data)
	if err != nil {
		return err
	}
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	if _, err := writer.Write(plain); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return rcbridge.RbDocWrite(ctx, path, packed.Bytes())
}

// Returns whether all clouds have the same as this device. There is one file in
// every cloud because the devices may use different ones.
func (s *shared) run(ctx context.Context) bool {
	configs, err := remoteConfigs()
	if err != nil {
		return false
	}
	group := sharedGroup(configs)
	if group == nil || group.main() == nil {
		s.setSuccess(0)
		s.setProblem(nil)
		return true
	}

	type copyInfo struct {
		path string
		data sharedData
		used bool
		err  error
	}
	var copies []*copyInfo
	clouds := group.clouds(configs)
	for _, member := range group.members {
		if member.main || slices.Contains(clouds, member.cloud) {
			copies = append(copies, &copyInfo{path: member.remote + ":"})
		}
	}
	// None of the clouds has to wait for the other ones.
	each := func(block func(ctx context.Context, c *copyInfo) error) {
		limited, cancel := context.WithTimeout(ctx, sharedTimeout)
		defer cancel()
		var waiting sync.WaitGroup
		for _, c := range copies {
			if c.err == nil {
				waiting.Go(func() {
					_, c.err = until(limited, func() (any, error) { return nil, block(limited, c) })
				})
			}
		}
		waiting.Wait()
	}

	type answer struct {
		data sharedData
		used bool
	}
	answers := make([]answer, len(copies))
	each(func(ctx context.Context, c *copyInfo) error {
		names, err := listNames(c.path)
		if isNotFound(err) || err == nil && !slices.Contains(names, commonFiles) {
			// It doesn't exist yet, or it was deleted by another device.
			return nil
		} else if err != nil {
			return err
		}
		data, err := readShared(ctx, c.path+commonSettings+"/"+sharedName)
		if err == nil {
			answers[slices.Index(copies, c)] = answer{data, true}
		}
		return err
	})
	if ctx.Err() != nil {
		return false
	}
	for i, c := range copies {
		if c.err == nil {
			c.data, c.used = answers[i].data, answers[i].used
		}
	}

	var merged sharedData
	changed := false
	s.app.state.change(func(state *stateData) {
		now := time.Now()
		ids := newSharedIDs(configs, state.Shared.Names)
		state.recordShared(ids, now)
		merged = state.Shared.Data
		for _, c := range copies {
			if c.used {
				merged = mergeShared(merged, c.data)
			}
		}
		merged = merged.tidied(now)
		state.Shared.Data = merged
		changed = state.applyShared(ids)
	})
	if changed {
		s.app.emit("shared", nil)
	}

	each(func(ctx context.Context, c *copyInfo) error {
		isEmpty := len(merged.Favorites)+len(merged.Albums) == 0 && c.data.Version == 0
		if !c.used || isEmpty || c.data.equals(merged) {
			return nil
		}
		return writeShared(ctx, c.path+commonSettings+"/"+sharedName, merged)
	})
	if ctx.Err() != nil {
		return false
	}
	var problem error
	done, used := true, false
	for _, c := range copies {
		if c.err != nil {
			done, problem = false, c.err
		}
		used = used || c.used
	}
	if !used && done {
		// None of the clouds has the folder yet, so nothing was stored.
		s.setSuccess(0)
	} else if done {
		s.setSuccess(time.Now().UnixMilli())
	}
	s.setProblem(problem)
	return done
}

func (s *shared) setSuccess(success int64) {
	if success != s.app.state.get().Shared.Success {
		s.app.state.change(func(state *stateData) { state.Shared.Success = success })
	}
}

func (s *shared) setProblem(err error) {
	if errors.Is(err, context.DeadlineExceeded) {
		err = clearError("Un des clouds ne répond pas.")
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.problem = friendly(err)
}

type sharedStatus struct {
	// The name of the common folder, or nothing if there is none.
	Folder  string `json:"folder"`
	Success int64  `json:"success"`
	Error   string `json:"error,omitempty"`
}

func (s *shared) status() (*sharedStatus, error) {
	configs, err := remoteConfigs()
	if err != nil {
		return nil, err
	}
	status := &sharedStatus{Success: s.app.state.get().Shared.Success}
	if group := sharedGroup(configs); group != nil && group.main() != nil {
		status.Folder = group.name
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	status.Error = s.problem
	return status, nil
}

// The user wants to have everything from the other devices now.
func (s *shared) now() (*sharedStatus, error) {
	s.worker.runNow()
	return s.status()
}

// Other devices still use the old name.
func (s *shared) cloudRenamed(configs map[string]remoteConfig, from string, to string) {
	s.app.state.change(func(state *stateData) {
		names := maps.Clone(state.Shared.Names)
		if names == nil {
			names = map[string]string{}
		}
		shared := sharedAccount(configs, names, from)
		delete(names, from)
		if _, name, ok := strings.Cut(shared, "/"); ok && !strings.HasPrefix(name, "#") && name != to {
			names[to] = name
		}
		state.Shared.Names = names
	})
}

// Do something with the folders while nothing is written into them.
func sharedPaused[T any](s *shared, block func() (T, error)) (value T, err error) {
	s.worker.paused(func() { value, err = block() })
	return value, err
}

func (s *shared) cloudRemoved(remote string) {
	s.app.state.change(func(state *stateData) {
		names := maps.Clone(state.Shared.Names)
		delete(names, remote)
		state.Shared.Names = names
	})
}
