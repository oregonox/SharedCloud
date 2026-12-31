// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// Package core is everything that the apps for Android and Windows have in
// common: the interface in the ui folder and what it can do. Everything that
// depends on the system is behind Host.
package core

import (
	"embed"
	"encoding/json"
	"io/fs"
	"time"
)

//go:embed ui
var uiFiles embed.FS

func openUI() fs.FS {
	files, err := fs.Sub(uiFiles, "ui")
	if err != nil {
		// Can't fail.
		panic(err)
	}
	return files
}

// Host is what every system does in its own way. All functions can be called
// from any thread and may block. Only simple types are possible because the one
// for Android is written in Kotlin. Messages of errors are shown to the user.
type Host interface {
	// Device describes the system as JSON, see the device type. It is also passed
	// to the interface, so it can contain more than that.
	Device() (string, error)
	// ConfigPassword returns the password of the configuration if the host has
	// already loaded it. It is empty if the app has to do that by itself.
	ConfigPassword() (string, error)
	// ConfigChanged is called after an account was changed.
	ConfigChanged()

	// Event informs the interface about something. The data is JSON.
	Event(name string, data string)
	// Working is called when something starts or ends that must not be
	// interrupted: "transfer", "connect", "backup", or "offline".
	Working(kind string, active bool)
	// SyncWanted is called when the common folder has to be updated. Only hosts
	// that have loaded the configuration by themselves have to call SyncCommon.
	SyncWanted()
	// IsUploading returns whether other apps are still saving to an account.
	IsUploading(remote string) bool

	// Protect encrypts something, so that only this user can decrypt it.
	Protect(data []byte) ([]byte, error)
	Unprotect(data []byte) ([]byte, error)

	// Delete a local file or folder with everything in it. It is moved to the
	// trash if there is one.
	Delete(path string) error
	// Open a file with another app. The path is empty if the file is not local.
	// The user can choose the app if choose is set.
	Open(id string, path string, choose bool) error
	OpenURL(url string) error
	// Pick lets the user choose files. This returns their IDs as JSON.
	Pick(title string, multiple bool) (string, error)
	// Save lets the user choose where a copy of a file is saved. This returns
	// false if the user doesn't want that anymore.
	Save(path string, title string, name string) (bool, error)
	// CopySecret must keep the text out of the history and remove it later.
	CopySecret(text string) error
	HideFromScreenshots(hide bool)
	// Picture returns a small version of an image or a video as a JPEG or PNG.
	// This is only used if the device says that it can do that.
	Picture(id string, size int) ([]byte, error)

	// Call is for everything that only exists on one system. The input and the
	// output are JSON.
	Call(method string, input string) (string, error)
}

// Documents gives access to folders without a path, which are the ones that the
// user has chosen on Android. Their IDs look like the ones of network shares:
// "//<folder>/<number>/name/name".
type Documents interface {
	// List returns the items in a folder as JSON.
	List(id string) (string, error)
	// Stat returns a single item as JSON.
	Stat(id string) (string, error)
	CreateDir(id string) error
	// OpenRead and Create return a file descriptor that belongs to the caller.
	OpenRead(id string) (int, error)
	Create(id string) (int, error)
	// Rename only changes the name. The new one must not exist yet.
	Rename(id string, name string) error
	// Delete also deletes everything in a folder.
	Delete(id string) error
}

const platformAndroid = "android"

type device struct {
	Platform string `json:"platform"`
	Version  string `json:"version"`
	// Folders and drives.
	Places []place `json:"places"`
	// Whether Host.Picture works.
	Pictures bool `json:"pictures"`
	// The name of the time zone, unless Go knows it.
	Zone string `json:"zone"`
}

func (a *App) zone() *time.Location {
	if d, _, err := a.device(); err == nil && d.Zone != "" {
		if zone, err := time.LoadLocation(d.Zone); err == nil {
			return zone
		}
	}
	return time.Local
}

func (a *App) device() (device, json.RawMessage, error) {
	var d device
	data, err := a.host.Device()
	if err == nil {
		err = json.Unmarshal([]byte(data), &d)
	}
	return d, json.RawMessage(data), err
}

func (a *App) emit(event string, data any) {
	if message, err := json.Marshal(data); err == nil {
		a.host.Event(event, string(message))
	}
}

func (a *App) pick(title string, multiple bool) ([]string, error) {
	data, err := a.host.Pick(title, multiple)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	return ids, json.Unmarshal([]byte(data), &ids)
}
