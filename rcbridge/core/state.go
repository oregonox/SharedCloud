// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"sync"
)

type commonState struct {
	Dirty bool `json:"dirty"`
	// When something was changed the last time.
	Changed int64 `json:"changed"`
	// When all copies were last checked.
	LastRun int64             `json:"lastRun"`
	Success map[string]int64  `json:"success"`
	Errors  map[string]string `json:"errors"`
}

type stateData struct {
	// What the interface wants to remember, like the order of the files.
	Prefs     map[string]any `json:"prefs"`
	Favorites []favorite     `json:"favorites"`
	// Folders whose documents can be searched, see contents.go.
	Contents []string `json:"contents"`
	// Files and folders that are kept on the device, see offline.go.
	Offline       []favorite  `json:"offline"`
	OfflineMobile bool        `json:"offlineMobile"`
	Backup        backupState `json:"backup"`
	Common        commonState `json:"common"`
	Albums        []album     `json:"albums"`
	Thumbs        thumbsState `json:"thumbs"`
	// What all devices have in common, see shared.go.
	Shared sharedState `json:"shared"`
	// See links.go.
	Links []link `json:"links"`
	// What comes from Google Photos, see takeout.go.
	Google googleState `json:"google"`
}

func newCommonState() commonState {
	return commonState{Success: map[string]int64{}, Errors: map[string]string{}}
}

// Everything that isn't secret and is not a part of the rclone configuration.
type state struct {
	path  string
	mutex sync.Mutex
	data  stateData
}

func loadState(path string) *state {
	s := &state{path: path}
	if data, err := os.ReadFile(path); err == nil {
		// Nothing in here is important enough for failing.
		json.Unmarshal(data, &s.data)
	}
	if s.data.Prefs == nil {
		s.data.Prefs = map[string]any{}
	}
	if s.data.Common.Success == nil {
		s.data.Common.Success = map[string]int64{}
	}
	if s.data.Common.Errors == nil {
		s.data.Common.Errors = map[string]string{}
	}
	return s
}

func (s *state) get() stateData {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	data := s.data
	data.Prefs = maps.Clone(data.Prefs)
	data.Favorites = slices.Clone(data.Favorites)
	data.Albums = slices.Clone(data.Albums)
	data.Contents = slices.Clone(data.Contents)
	data.Offline = slices.Clone(data.Offline)
	data.Links = slices.Clone(data.Links)
	data.Backup.Sources = slices.Clone(data.Backup.Sources)
	data.Google.Bad = slices.Clone(data.Google.Bad)
	data.Common.Success = maps.Clone(data.Common.Success)
	data.Common.Errors = maps.Clone(data.Common.Errors)
	return data
}

func (s *state) change(change func(*stateData)) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	change(&s.data)
	if data, err := json.MarshalIndent(s.data, "", "  "); err == nil {
		writeFile(s.path, data)
	}
}

// Never leave an incomplete file behind.
func writeFile(path string, data []byte) error {
	temp := path + ".tmp"
	file, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temp, path)
	}
	if err != nil {
		os.Remove(temp)
	}
	return err
}
