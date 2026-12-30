// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rclone/rclone/backend/local"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config/configmap"

	"rcbridge/core/fakehost"
)

// Folders on this computer that look like clouds. The second type pretends to
// encrypt everything itself.
const (
	fakeCloud = "fakecloud"
	fakeSafe  = "fakesafe"
)

func init() {
	for _, name := range []string{fakeCloud, fakeSafe} {
		fs.Register(&fs.RegInfo{
			Name: name,
			NewFs: func(ctx context.Context, name string, root string, m configmap.Mapper) (fs.Fs, error) {
				dir, _ := m.Get("dir")
				if _, err := os.Stat(dir); err != nil {
					return nil, err
				}
				return local.NewFs(ctx, name, path.Join(dir, root), m)
			},
			Options: []fs.Option{{Name: "dir"}},
		})
	}
	vaultTypes[fakeCloud] = true
	selfEncryptedTypes[fakeSafe] = true
}

type testApp struct {
	*App
	host   *fakehost.Host
	t      *testing.T
	pc     string
	clouds string
	events chan [2]any
}

func newTestApp(t *testing.T, clouds map[string]string) *testApp {
	return newTestAppFor(t, "windows", clouds)
}

// Only one of them can exist at the same time because of rclone. Everything is
// in a temporary folder.
func newTestAppFor(t *testing.T, platform string, clouds map[string]string) *testApp {
	dir := filepath.ToSlash(t.TempDir())
	test := &testApp{t: t, pc: dir + "/pc", clouds: dir + "/clouds", events: make(chan [2]any, 1000)}
	test.noError(os.MkdirAll(test.pc, 0o700))
	test.host = fakehost.New(test.pc, platform)
	test.host.Emit = func(event string, data string) {
		if event != "progress" && event != "search" {
			var value any
			json.Unmarshal([]byte(data), &value)
			test.events <- [2]any{event, value}
		}
	}

	var docs Documents
	if test.host.Docs != nil {
		docs = test.host.Docs
	}
	var err error
	test.App, err = NewApp(filepath.Join(dir, "data"), test.host, docs)
	test.noError(err)
	if test.broken != "" {
		t.Fatal(test.broken)
	}
	for name, kind := range clouds {
		test.connect(name, kind)
	}
	return test
}

func (a *testApp) connect(name string, kind string) {
	a.t.Helper()
	a.noError(os.MkdirAll(filepath.Join(a.clouds, name), 0o700))
	a.noError(createRemote(name, kind, remoteConfig{"dir": filepath.Join(a.clouds, name)}))
}

func (a *testApp) noError(err error) {
	a.t.Helper()
	if err != nil {
		a.t.Fatal(err)
	}
}

func (a *testApp) write(name string, content string) string {
	a.t.Helper()
	a.noError(os.MkdirAll(filepath.Dir(name), 0o700))
	a.noError(os.WriteFile(name, []byte(content), 0o600))
	return name
}

// Call a function like the interface does.
func (a *testApp) call(method string, input any) (any, string) {
	a.t.Helper()
	data, err := json.Marshal(input)
	a.noError(err)
	var output struct {
		Result any
		Error  string
	}
	a.noError(json.Unmarshal([]byte(a.Call(method, string(data))), &output))
	return output.Result, output.Error
}

func (a *testApp) mustCall(method string, input any) any {
	a.t.Helper()
	result, message := a.call(method, input)
	if message != "" {
		a.t.Fatal(method + ": " + message)
	}
	return result
}

func (a *testApp) transfer(target string, move bool, conflict conflictMode, sources ...string) transferResult {
	transfer := newTransfer(transferRequest{Sources: sources, Target: target, Move: move, Conflict: conflict})
	transfer.onRenamed = a.opened.renamed
	transfer.onMoved = a.favoritesMoved
	return transfer.run()
}

func (a *testApp) wait(what string, condition func() bool) {
	a.t.Helper()
	for range 300 {
		if condition() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	for len(a.events) > 0 {
		a.t.Log(<-a.events)
	}
	a.t.Fatal("timeout: " + what)
}

// All files with their contents, like "a/b.txt=content". Empty folders end with
// a slash.
func tree(t *testing.T, dir string) string {
	t.Helper()
	var files []string
	err := filepath.Walk(dir, func(name string, info os.FileInfo, err error) error {
		if err != nil || name == dir {
			return err
		}
		relative, _ := filepath.Rel(dir, name)
		if info.IsDir() {
			if children, _ := os.ReadDir(name); len(children) == 0 {
				files = append(files, filepath.ToSlash(relative)+"/")
			}
			return nil
		}
		data, err := os.ReadFile(name)
		files = append(files, filepath.ToSlash(relative)+"="+string(data))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(files)
	return strings.Join(files, " ")
}

func expect(t *testing.T, actual any, expected any) {
	t.Helper()
	a, _ := json.Marshal(actual)
	b, _ := json.Marshal(expected)
	if string(a) != string(b) {
		t.Fatalf("got %s instead of %s", a, b)
	}
}

func readAll(t *testing.T, id string) string {
	t.Helper()
	items, err := list(id)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, item := range items {
		if item.Dir {
			names = append(names, item.Name+"/")
		} else {
			names = append(names, item.Name)
		}
	}
	slices.Sort(names)
	return strings.Join(names, " ")
}
