// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const (
	dateLoaders = 4
	// Something is wrong with the connection or with the cloud.
	dateMaxFailures = 4
	dateTimeout     = 30 * time.Second
	// Files that were deleted are never removed from the list, so start again
	// when there are too many.
	maxDates = 200_000
)

// Remembers when photos were taken, so that every file is only read once.
type dates struct {
	app  *App
	path string

	mutex sync.Mutex
	// This is -1 if there is no date in the file.
	known map[string]int64
	dirty bool
}

func newDates(app *App) *dates {
	return &dates{app: app, path: filepath.Join(app.dir, "dates.json")}
}

// Copies of a photo have the same key. The names may come from an encrypted
// folder, so they must not be readable.
func dateKey(name string, size int64, modified int64) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s/%d/%d", originalName(name), size, modified/1000))
	return base64.RawStdEncoding.EncodeToString(sum[:12])
}

// The mutex must be held.
func (d *dates) load() {
	if d.known == nil {
		if data, err := os.ReadFile(d.path); err == nil {
			json.Unmarshal(data, &d.known)
		}
		if d.known == nil || len(d.known) > maxDates {
			d.known = map[string]int64{}
		}
	}
}

// Fill in what is known without reading any files. What is still 0 is unknown.
func (d *dates) fill(items []foundItem) {
	zone := d.app.zone()
	d.mutex.Lock()
	defer d.mutex.Unlock()
	d.load()
	for i := range items {
		item := &items[i]
		if item.Taken = takenFromName(item.Name, item.Modified, zone); item.Taken == 0 {
			item.Taken = d.known[dateKey(item.Name, item.Size, item.Modified)]
		}
	}
}

type datesResult struct {
	Dates map[string]int64 `json:"dates"`
	// "wifi" or "failed" if it makes no sense to ask for more.
	Stopped string `json:"stopped"`
}

// Read the dates of some files.
func (d *dates) read(items []Item) datesResult {
	result := datesResult{Dates: map[string]int64{}}
	zone := d.app.zone()
	isMetered := !d.app.isUnmetered()

	var mutex sync.Mutex
	var group sync.WaitGroup
	var next, failed atomic.Int64
	for range dateLoaders {
		group.Go(func() {
			for i := int(next.Add(1)) - 1; i < len(items) && failed.Load() < dateMaxFailures; i = int(next.Add(1)) - 1 {
				item := items[i]
				if !isLocal(item.ID) && isMetered {
					mutex.Lock()
					result.Stopped = "wifi"
					mutex.Unlock()
					continue
				}
				ctx, cancel := context.WithTimeout(context.Background(), dateTimeout)
				taken, err := d.app.readTaken(ctx, item.ID, zone)
				cancel()
				if err != nil {
					// A single file on the device doesn't say anything about others.
					if !isLocal(item.ID) && !isNotFound(err) {
						failed.Add(1)
					}
					continue
				}
				failed.Store(0)
				if taken == 0 {
					taken = -1
				}
				mutex.Lock()
				result.Dates[item.ID] = taken
				mutex.Unlock()
			}
		})
	}
	group.Wait()
	if failed.Load() >= dateMaxFailures {
		result.Stopped = "failed"
	}

	d.mutex.Lock()
	defer d.mutex.Unlock()
	d.load()
	for _, item := range items {
		if taken, ok := result.Dates[item.ID]; ok {
			d.known[dateKey(item.Name, item.Size, item.Modified)] = taken
			d.dirty = true
		}
	}
	return result
}

// Remember when a photo was taken without reading it again. This is 0 if its file
// doesn't say anything about it.
func (d *dates) remember(item Item, taken int64) {
	if taken == 0 {
		taken = -1
	}
	d.mutex.Lock()
	defer d.mutex.Unlock()
	d.load()
	d.known[dateKey(item.Name, item.Size, item.Modified)] = taken
	d.dirty = true
}

func (d *dates) store() {
	d.mutex.Lock()
	defer d.mutex.Unlock()
	if !d.dirty {
		return
	}
	if data, err := json.Marshal(d.known); err == nil && writeFile(d.path, data) == nil {
		d.dirty = false
	}
}
