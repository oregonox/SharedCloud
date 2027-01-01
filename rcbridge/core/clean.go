// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"rcbridge"
)

// Helps to get more free space: large files, files that are in the same place
// several times, and photos that are in a cloud too.

var (
	// Smaller ones don't need much space, and there would be far too many.
	minDoubleSize int64 = 100_000
	minLargeSize  int64 = 10_000_000
)

const (
	maxLarge        = 300
	maxDoubles      = 300
	maxCompareCloud = 1000
	maxCompareSize  = 500_000_000
	cleanLoaders    = 4
	freeLoaders     = 3
)

type doubleGroup struct {
	// The one that should be kept is first.
	Items []foundItem `json:"items"`
	// Whether the contents were compared. Encrypted folders have no checksums, so
	// only the names, sizes, and dates are the same there.
	Sure bool `json:"sure"`
}

func (g doubleGroup) wasted() int64 { return g.Items[0].Size * int64(len(g.Items)-1) }

type cleanStatus struct {
	// "search", "compare", or nothing at the end.
	Step string `json:"step"`
	Done int    `json:"done"`
	Todo int    `json:"todo"`

	Large    []foundItem       `json:"large"`
	Groups   []doubleGroup     `json:"groups"`
	Failures []transferFailure `json:"failures"`
}

type cleanRun struct {
	cancel context.CancelFunc
	search *search
	// Like the desktop and the downloads, which are not different backups.
	folders map[string]bool

	mutex  sync.Mutex
	status cleanStatus
}

func (r *cleanRun) get() cleanStatus {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return r.status
}

func (r *cleanRun) set(change func(*cleanStatus)) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	change(&r.status)
}

func (a *App) startCleaning(places []string) error {
	h, err := a.home()
	if err != nil {
		return err
	}
	a.stopCleaning()
	folders := map[string]bool{}
	for _, place := range h.Places {
		folders[place.ID] = place.Kind == "folder"
	}

	ctx, cancel := context.WithCancel(context.Background())
	r := &cleanRun{cancel: cancel, folders: folders, status: cleanStatus{
		Step: "search", Large: []foundItem{}, Groups: []doubleGroup{}, Failures: []transferFailure{}}}
	loaded := make(chan struct{}, len(places))
	r.search = newSearch(places, h.Hidden, true, func() { loaded <- struct{}{} })
	a.mutex.Lock()
	a.cleaning = r
	a.mutex.Unlock()

	go func() {
		defer r.search.cancel()
		for range places {
			select {
			case <-loaded:
			case <-ctx.Done():
				return
			}
		}
		r.run(ctx)
	}()
	return nil
}

func (a *App) stopCleaning() {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if a.cleaning != nil {
		a.cleaning.cancel()
		a.cleaning = nil
	}
}

func (a *App) cleaningStatus() (any, error) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if a.cleaning == nil {
		return nil, errCancelled
	}
	return a.cleaning.get(), nil
}

func (r *cleanRun) run(ctx context.Context) {
	found := r.search.rb.Files(min(minDoubleSize, minLargeSize))
	large := []foundItem{}
	type bucket struct {
		place int
		size  int64
	}
	buckets := map[bucket][]candidate{}
	for i := range found.Size() {
		entry := found.Get(i)
		item := foundItem{Item: toItem(entry), Parent: entry.Parent, Place: r.search.places[entry.Place]}
		if item.Size >= minLargeSize && len(large) < maxLarge {
			large = append(large, item)
		}
		if item.Size >= minDoubleSize {
			key := bucket{entry.Place, item.Size}
			if r.folders[item.Place] {
				key.place = -1
			}
			buckets[key] = append(buckets[key], candidate{foundItem: item, sum: entry.MD5})
		}
	}

	var todo [][]candidate
	count := 0
	for _, items := range buckets {
		if len(items) > 1 {
			todo = append(todo, items)
			count += len(items)
		}
	}
	// The ones that waste the most space first.
	slices.SortFunc(todo, func(a, b []candidate) int {
		return cmp.Or(cmp.Compare(b[0].Size*int64(len(b)), a[0].Size*int64(len(a))), cmp.Compare(a[0].ID, b[0].ID))
	})
	result := r.search.newResult()
	r.set(func(s *cleanStatus) {
		s.Step, s.Todo, s.Large, s.Failures = "compare", count, large, result.Failures
	})

	var requests atomic.Int64
	groups := make([][]doubleGroup, len(todo))
	var next atomic.Int64
	var group sync.WaitGroup
	for range cleanLoaders {
		group.Go(func() {
			for i := int(next.Add(1)) - 1; i < len(todo) && ctx.Err() == nil; i = int(next.Add(1)) - 1 {
				groups[i] = findDoubles(ctx, todo[i], &requests)
				r.set(func(s *cleanStatus) { s.Done += len(todo[i]) })
			}
		})
	}
	group.Wait()
	if ctx.Err() != nil {
		return
	}

	all := slices.Concat(groups...)
	slices.SortStableFunc(all, func(a, b doubleGroup) int { return cmp.Compare(b.wasted(), a.wasted()) })
	all = append([]doubleGroup{}, all[:min(maxDoubles, len(all))]...)
	r.set(func(s *cleanStatus) { s.Step, s.Groups = "", all })
}

type candidate struct {
	foundItem
	sum string
}

// Find the same files among files with the same size.
func findDoubles(ctx context.Context, items []candidate, requests *atomic.Int64) []doubleGroup {
	isDevice := isLocal(items[0].ID)
	hasHashes := isDevice || rcbridge.RbDocHasHashes(remoteOf(items[0].ID)+":")
	var unsure []candidate
	bySum := map[string][]foundItem{}

	if isDevice {
		items = onlyRealFiles(items)
		// Most files already differ at the beginning.
		starts := map[string][]candidate{}
		for _, item := range items {
			if sum, err := hashLocal(ctx, item.ID, 64*1024); err == nil {
				starts[sum] = append(starts[sum], item)
			}
		}
		items = nil
		for _, same := range starts {
			if len(same) > 1 {
				items = append(items, same...)
			}
		}
	}
	for _, item := range items {
		sum := item.sum
		if isDevice {
			sum, _ = hashLocal(ctx, item.ID, -1)
		} else if sum == "" && hasHashes && requests.Add(1) <= maxCompareCloud {
			sum, _ = rcbridge.RbDocHash(ctx, item.ID)
		}
		if sum != "" {
			bySum[sum] = append(bySum[sum], item.foundItem)
		} else if !isDevice {
			unsure = append(unsure, item)
		}
	}

	var groups []doubleGroup
	add := func(items []foundItem, sure bool) {
		if len(items) > 1 {
			slices.SortFunc(items, compareDoubles)
			groups = append(groups, doubleGroup{items, sure})
		}
	}
	for _, same := range bySum {
		add(same, true)
	}
	for len(unsure) > 0 {
		first := unsure[0]
		var same []foundItem
		unsure = slices.DeleteFunc(unsure, func(item candidate) bool {
			diff := item.Modified - first.Modified
			isSame := item.ID == first.ID || originalName(item.Name) == originalName(first.Name) &&
				first.Modified > 0 && diff < 2000 && diff > -2000
			if isSame {
				same = append(same, item.foundItem)
			}
			return isSame
		})
		add(same, false)
	}
	return groups
}

// Keep the one without a number, and the oldest one otherwise.
func compareDoubles(a, b foundItem) int {
	isCopy := func(item foundItem) int {
		if name := strings.ToLower(item.Name); originalName(name) != name || strings.Contains(name, " - copie") {
			return 1
		}
		return 0
	}
	return cmp.Or(cmp.Compare(isCopy(a), isCopy(b)), cmp.Compare(a.Modified, b.Modified),
		cmp.Compare(len(a.ID), len(b.ID)), cmp.Compare(a.ID, b.ID))
}

// Links are the same file, so deleting one of them doesn't help.
func onlyRealFiles(items []candidate) []candidate {
	var files []candidate
	for _, item := range items {
		current, err := statLocal(item.ID)
		if err != nil || current.link || current.Dir || current.Size != item.Size ||
			slices.ContainsFunc(files, func(other candidate) bool { return isSameLocalFile(other.ID, item.ID) }) {
			continue
		}
		files = append(files, item)
	}
	return files
}

// The whole file is read if the limit is negative.
func hashLocal(ctx context.Context, id string, limit int64) (string, error) {
	file, err := openLocal(id)
	if err != nil {
		return "", err
	}
	defer file.Close()
	var in io.Reader = file
	if limit >= 0 {
		in = io.LimitReader(file, limit)
	}
	hasher := sha256.New()
	buffer := make([]byte, 256*1024)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := in.Read(buffer)
		hasher.Write(buffer[:n])
		if err == io.EOF {
			return string(hasher.Sum(nil)), nil
		} else if err != nil {
			return "", err
		}
	}
}

// Photos that are in a cloud too.

type freeRequest struct {
	ID string `json:"id"`
	// Where the same photo was found.
	Copies []string `json:"copies"`
}

type freeResult struct {
	Freed    []string          `json:"freed"`
	Failures []transferFailure `json:"failures"`
}

// Delete photos from the device, but only if a copy is really in a cloud right
// now. They don't go to the trash of the app because that wouldn't free any
// space.
func (a *App) freePhotos(requests []freeRequest) freeResult {
	result := freeResult{[]string{}, []transferFailure{}}
	var mutex sync.Mutex
	var group sync.WaitGroup
	slots := make(chan struct{}, freeLoaders)
	for _, request := range requests {
		group.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			err := a.freePhoto(request)
			mutex.Lock()
			defer mutex.Unlock()
			if err != nil {
				result.Failures = append(result.Failures, transferFailure{nameOf(request.ID), friendly(err)})
			} else {
				result.Freed = append(result.Freed, request.ID)
			}
		})
	}
	group.Wait()
	a.changed(result.Freed...)
	return result
}

func (a *App) freePhoto(request freeRequest) error {
	if !isLocal(request.ID) {
		return errNotFound
	}
	if err := a.checkNotPlace(request.ID); err != nil {
		return err
	}
	before, err := statLocal(request.ID)
	if err != nil {
		return err
	}
	if before.Dir || before.link || before.Size <= 0 {
		return errNotFound
	}

	maxDownload, notCompared := int64(maxCompareSize), clearError("Ce fichier est trop gros pour être vérifié dans ce cloud.")
	if !a.isUnmetered() {
		maxDownload, notCompared = 0, clearError("Il faut télécharger la copie pour la vérifier. Réessayez en Wi-Fi.")
	}
	var problem error = clearError("La copie du cloud n'est pas identique.")
	for _, id := range request.Copies {
		if isLocal(id) {
			continue
		}
		same, err := rcbridge.RbDocIsCopy(context.Background(), id, before.Size, maxDownload, func() (io.ReadCloser, error) { return openLocal(request.ID) })
		if errors.Is(err, rcbridge.ErrNotCompared) {
			problem = notCompared
		} else if err != nil {
			problem = err
		}
		if err != nil || !same {
			continue
		}
		after, err := statLocal(request.ID)
		if err != nil {
			return err
		}
		if after.Size != before.Size || after.Modified != before.Modified {
			return clearError("Ce fichier vient de changer.")
		}
		if err := a.remove(request.ID); err != nil {
			return err
		}
		// It is still the same photo.
		a.favoritesMoved(request.ID, id)
		a.wasDeleted(request.ID)
		return nil
	}
	return problem
}
