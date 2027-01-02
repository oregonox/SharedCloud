// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// Package fakehost replaces the system for the tests. Nothing in here is
// secure.
package fakehost

import (
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

var errOutside = errors.New("not a test file")

// Host implements core.Host. All files must be in Root.
type Host struct {
	Root string
	// "windows" or "android".
	Platform string
	// Not empty if the host has loaded the configuration by itself.
	Password string
	// Whether there is access to all files. Only for Android.
	Access bool
	// The folders that the user has chosen. Only for Android.
	Docs *Documents
	Emit func(name string, data string)
	// What the user chooses next.
	Next func() []string
	// Where the user wants to save something.
	Target func() string
	// What would have been started or shared.
	Started chan string
	// How often the common folder should have been updated.
	Wanted chan struct{}

	// What has to be done while the app is closed.
	Background string

	mutex    sync.Mutex
	working  map[string]int
	wifiOnly bool
	metered  bool
	// Accounts that other apps are still saving to.
	Uploading map[string]bool
}

func New(root string, platform string) *Host {
	host := &Host{
		Root:      filepath.ToSlash(filepath.Clean(root)),
		Platform:  platform,
		Emit:      func(string, string) {},
		Next:      func() []string { return nil },
		Target:    func() string { return "" },
		Started:   make(chan string, 100),
		Wanted:    make(chan struct{}, 100),
		working:   map[string]int{},
		Uploading: map[string]bool{},
	}
	if platform == "android" {
		host.Access = true
		host.Docs = &Documents{Root: host.Root, Folders: map[string]string{}}
	}
	return host
}

type place map[string]any

func (h *Host) places() []place {
	places := []place{}
	if h.Platform == "android" {
		h.mutex.Lock()
		defer h.mutex.Unlock()
		if h.Access {
			places = append(places, place{"id": h.Root, "name": "Téléphone", "kind": "phone", "open": true})
		}
		for _, id := range h.Docs.ids() {
			places = append(places, place{"id": id, "name": id[strings.LastIndex(id, "/")+1:], "kind": "folder"})
		}
		return places
	}

	for _, folder := range [][2]string{{"Bureau", "desktop"}, {"Documents", "documents"},
		{"Téléchargements", "downloads"}, {"Images", "pictures"}} {
		path := h.Root + "/" + folder[0]
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			places = append(places, place{"id": path, "name": folder[0], "kind": "folder", "type": folder[1]})
		}
	}
	return append(places, place{"id": h.Root, "name": "Disque (C:)", "kind": "drive"})
}

func (h *Host) Device() (string, error) {
	data, err := json.Marshal(map[string]any{
		"platform": h.Platform,
		"version":  "test",
		"pictures": h.Platform == "android",
		"pdf":      h.Platform == "android",
		"places":   h.places(),
		"access":   h.Access,
		"wifiOnly": h.wifiOnly,
	})
	return string(data), err
}

func (h *Host) ConfigPassword() (string, error) { return h.Password, nil }

func (h *Host) ConfigChanged() {}

func (h *Host) Event(name string, data string) { h.Emit(name, data) }

func (h *Host) Working(kind string, active bool) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	if active {
		h.working[kind]++
	} else {
		h.working[kind]--
	}
}

// IsWorking returns how many things of a kind have not ended yet.
func (h *Host) IsWorking(kind string) int {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	return h.working[kind]
}

// SetMetered changes the kind of network.
func (h *Host) SetMetered(metered bool) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.metered = metered
}

func (h *Host) SyncWanted() { h.Wanted <- struct{}{} }

func (h *Host) IsUploading(remote string) bool { return h.Uploading[remote] }

func (h *Host) Protect(data []byte) ([]byte, error) { return append([]byte("test"), data...), nil }

func (h *Host) Unprotect(data []byte) ([]byte, error) {
	if len(data) < 4 || string(data[:4]) != "test" {
		return nil, errors.New("wrong account")
	}
	return data[4:], nil
}

// There is no trash here, so never touch anything except the test files.
func deleteInside(root string, path string) error {
	root = filepath.Clean(root)
	if !filepath.IsAbs(root) || filepath.Dir(root) == root ||
		!strings.HasPrefix(path, root+string(filepath.Separator)) || filepath.Clean(path) != path {
		return errOutside
	}
	if _, err := os.Lstat(path); err != nil {
		return err
	}
	return os.RemoveAll(path)
}

func (h *Host) Delete(path string) error { return deleteInside(h.Root, path) }

func (h *Host) Open(id string, path string, _ bool) error {
	if path == "" {
		path = id
	}
	h.Started <- path
	return nil
}

func (h *Host) OpenURL(url string) error {
	h.Started <- url
	return nil
}

func (h *Host) Pick(string, bool) (string, error) {
	ids := h.Next()
	if h.Docs != nil {
		for i, path := range ids {
			ids[i] = h.Docs.pick(path)
		}
	}
	data, err := json.Marshal(ids)
	return string(data), err
}

func (h *Host) Save(path string, _ string, _ string) (bool, error) {
	target := h.Target()
	if target == "" {
		return false, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	return true, os.WriteFile(target, data, 0o600)
}

func (h *Host) CopySecret(string) error { return nil }

func (h *Host) HideFromScreenshots(bool) {}

// Picture returns a picture that is easy to recognize.
func (h *Host) Picture(id string, size int) ([]byte, error) {
	picture := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			c := color.RGBA{20, 90, 160, 255}
			if dx, dy := x-size/2, y-size/2; dx*dx+dy*dy < size*size/9 {
				c = color.RGBA{250, 220, 40, 255}
			}
			picture.Set(x, y, c)
		}
	}
	var output strings.Builder
	err := jpeg.Encode(&output, picture, nil)
	return []byte(output.String()), err
}

func (h *Host) Call(method string, input string) (string, error) {
	var p struct {
		Path    string
		IDs     []string
		ID      string
		Enabled bool
		Text    string
	}
	if err := json.Unmarshal([]byte(input), &p); err != nil {
		return "", err
	}

	if strings.HasPrefix(method, "pdf") {
		return drawPDF(method, input)
	}

	h.mutex.Lock()
	defer h.mutex.Unlock()
	switch method {
	case "show":
		h.Started <- p.Path
	case "share":
		h.Started <- "share " + strings.Join(p.IDs, " ")
	case "shareText":
		h.Started <- "text " + p.Text
	case "settings":
		h.Started <- "settings"
	case "unmetered":
		return strconv.FormatBool(!h.metered), nil
	case "background":
		h.Background = input
	case "wifiOnly":
		h.wifiOnly = p.Enabled
	case "accessAll":
		h.Access = !h.Access
	case "addFolder":
		for _, path := range h.Next() {
			h.Docs.Add(path)
		}
	case "camera":
		// The photo that was "taken" is what would be chosen next.
		for _, path := range h.Next() {
			data, err := os.ReadFile(path)
			if err != nil {
				return "", err
			}
			return "true", os.WriteFile(p.Path, data, 0o600)
		}
		return "false", nil
	case "removeFolder":
		h.Docs.remove(p.ID)
	default:
		return "", errors.New("unknown function")
	}
	return "", nil
}

// Documents implements core.Documents with normal files. All of them must be in
// Root.
type Documents struct {
	Root string
	// The real folders of the ones that were chosen.
	Folders map[string]string

	order []string
	// Everything that fails once.
	Failures []string
}

// Add a folder that the user has chosen.
func (d *Documents) Add(path string) string {
	id := "//dossier" + string(rune('a'+len(d.order))) + "/" + filepath.Base(path)
	d.order = append(d.order, id)
	d.Folders[id] = path
	return id
}

func (d *Documents) pick(path string) string {
	id := "//choisi" + string(rune('a'+len(d.Folders))) + "/1"
	d.Folders[id] = filepath.Dir(path)
	return id + "/" + filepath.Base(path)
}

func (d *Documents) ids() []string { return d.order }

func (d *Documents) remove(id string) {
	for i := range d.order {
		if d.order[i] == id {
			d.order = append(d.order[:i], d.order[i+1:]...)
			return
		}
	}
}

func (d *Documents) path(id string) (string, error) {
	for root, path := range d.Folders {
		if id == root {
			return path, nil
		} else if name, ok := strings.CutPrefix(id, root+"/"); ok {
			return filepath.Join(path, filepath.FromSlash(name)), nil
		}
	}
	return "", fs.ErrNotExist
}

func (d *Documents) fails(what string) error {
	for i := range d.Failures {
		if d.Failures[i] == what {
			d.Failures = append(d.Failures[:i], d.Failures[i+1:]...)
			return errors.New("test failure")
		}
	}
	return nil
}

func document(id string, info fs.FileInfo) map[string]any {
	item := map[string]any{"id": id, "name": id[strings.LastIndex(id, "/")+1:], "dir": info.IsDir(),
		"size": info.Size(), "modified": info.ModTime().UnixMilli()}
	if info.IsDir() {
		item["size"] = -1
	}
	return item
}

func (d *Documents) List(id string) (string, error) {
	path, err := d.path(id)
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return "", err
	}
	items := []any{}
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil {
			items = append(items, document(id+"/"+entry.Name(), info))
		}
	}
	data, err := json.Marshal(items)
	return string(data), err
}

func (d *Documents) Stat(id string) (string, error) {
	path, err := d.path(id)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(document(id, info))
	return string(data), err
}

func (d *Documents) CreateDir(id string) error {
	path, err := d.path(id)
	if err == nil {
		err = os.Mkdir(path, 0o700)
	}
	return err
}

func (d *Documents) Rename(id string, name string) error {
	if err := d.fails("rename to " + name); err != nil {
		return err
	}
	path, err := d.path(id)
	if err != nil {
		return err
	}
	target := filepath.Join(filepath.Dir(path), name)
	if _, err := os.Lstat(target); err == nil {
		return fs.ErrExist
	}
	return os.Rename(path, target)
}

func (d *Documents) Delete(id string) error {
	path, err := d.path(id)
	if err != nil {
		return err
	}
	return deleteInside(d.Root, path)
}
