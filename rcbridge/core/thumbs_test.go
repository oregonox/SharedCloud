// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"strings"
	"testing"
	"time"
)

// A photo that nothing else looks like.
func testPhoto(t *testing.T, number int) string {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
	for y := range 1200 {
		for x := range 1600 {
			picture.Set(x, y, color.RGBA{uint8(x / 8), uint8(y / 8), uint8(number * 20), 255})
		}
	}
	var output bytes.Buffer
	if err := jpeg.Encode(&output, picture, nil); err != nil {
		t.Fatal(err)
	}
	return output.String()
}

func (a *testApp) item(id string) Item {
	a.t.Helper()
	item, err := newTransfer(transferRequest{}).stat(id)
	a.noError(err)
	return item
}

func (a *testApp) shown(path string, item Item) *Resource {
	a.t.Helper()
	resource, err := a.LoadPicture(path, item.ID, item.Size, item.Modified)
	a.noError(err)
	return resource
}

func TestThumbs(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	path := a.write(a.clouds+"/Un/Photos/IMG_0001.jpg", testPhoto(t, 1))
	item := a.item("Un:Photos/IMG_0001.jpg")

	small := a.shown("/photo", item)
	size, _, err := image.DecodeConfig(bytes.NewReader(small.Data))
	a.noError(err)
	expect(t, []int{size.Width, size.Height}, []int{512, photoSize})
	expect(t, a.thumbs.getStatus().Count, 1)

	// The cloud isn't needed anymore, also for a copy somewhere else. The larger
	// one is still there because both were created at the same time.
	a.noError(os.Rename(path, path+".old"))
	expect(t, len(a.shown("/photo", item).Data), len(small.Data))
	copied := item
	copied.ID = "Autre:IMG_0001 (1).jpg"
	expect(t, len(a.shown("/photo", copied).Data), len(small.Data))
	cover := a.shown("/cover", item)
	if len(cover.Data) <= len(small.Data) {
		t.Fatal(len(cover.Data))
	}
	expect(t, a.thumbs.getStatus().Count, 1)
	// A changed photo needs a new one.
	changed := item
	changed.Modified += 5000
	if _, err := a.LoadPicture("/photo", item.ID, changed.Size, changed.Modified); err == nil {
		t.Fatal("old picture")
	}

	// Nothing on the device is readable, neither the names nor the pictures.
	files, err := os.ReadDir(a.thumbs.dir)
	a.noError(err)
	expect(t, len(files), 2)
	for _, file := range files {
		data, err := os.ReadFile(a.thumbs.dir + "/" + file.Name())
		a.noError(err)
		if !bytes.HasPrefix(data, []byte("RCLONE")) || bytes.Contains(data, []byte("JFIF")) ||
			strings.Contains(file.Name(), thumbName(item.Name, item.Size, item.Modified)) {
			t.Fatal(file.Name())
		}
	}

	// They are still there after starting again.
	a.thumbs = newThumbs(a.App)
	expect(t, len(a.shown("/cover", item).Data), len(cover.Data))
	expect(t, len(a.shown("/photo", item).Data), len(small.Data))

	// A damaged one is created again.
	for _, file := range files {
		a.noError(os.WriteFile(a.thumbs.dir+"/"+file.Name(), []byte("nothing"), 0o600))
	}
	a.noError(os.Rename(path+".old", path))
	expect(t, len(a.shown("/photo", item).Data), len(small.Data))

	a.mustCall("thumbs.clear", params{})
	if exists(a.thumbs.dir) && a.thumbs.getStatus().Count != 0 {
		t.Fatal("not empty")
	}
	a.shown("/photo", item)
	status := a.mustCall("thumbs.set", params{"off": true}).(map[string]any)
	expect(t, []any{status["enabled"], status["count"]}, []any{false, 0})
	a.shown("/photo", item)
	expect(t, a.thumbs.getStatus().Count, 0)
	expect(t, exists(a.thumbs.dir), false)
	_, message := a.call("thumbs.set", params{"limit": 1})
	expect(t, message, "Opération annulée.")
}

func TestThumbsLimit(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	a.mustCall("thumbs.set", params{"limit": 100})
	day := time.Now().Add(-100 * time.Hour)
	data := bytes.Repeat([]byte("x"), 10_000_000)
	for i := range 9 {
		a.thumbs.put(fmt.Sprint(i), data)
	}
	// The first ones weren't used for a while, except one of them.
	for i := range 3 {
		picture, err := a.thumbs.store.NewObject(t.Context(), fmt.Sprint(i))
		a.noError(err)
		a.noError(picture.SetModTime(t.Context(), day.Add(time.Duration(i)*time.Hour)))
	}
	a.thumbs = newThumbs(a.App)
	expect(t, a.thumbs.getStatus().Count, 9)
	expect(t, len(a.thumbs.get("0")), len(data))
	a.thumbs = newThumbs(a.App)
	a.thumbs.put("9", data)
	a.thumbs.put("10", data)
	expect(t, a.thumbs.getStatus().Used, 90_000_000)
	expect(t, []bool{a.thumbs.has("0"), a.thumbs.has("1"), a.thumbs.has("2"), a.thumbs.has("3")}, []bool{true, false, false, true})
}

func TestPrepareThumbs(t *testing.T) {
	a := newTestAppFor(t, "android", map[string]string{"Un": fakeCloud})
	date := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	write := func(name string, content string) {
		a.write(name, content)
		a.noError(os.Chtimes(name, date, date))
	}
	write(a.clouds+"/Un/IMG_0001.jpg", "one")
	write(a.clouds+"/Un/Photos/IMG_0002.heic", "two")
	write(a.clouds+"/Un/Photos/VID_0003.mp4", "video")
	write(a.clouds+"/Un/Photos/notes.txt", "text")
	write(a.pc+"/DCIM/Camera/IMG_0002.heic", "two")
	write(a.pc+"/DCIM/Camera/IMG_0009.jpg", "only here")

	// Only the photo that is also on the phone is free.
	a.host.SetMetered(true)
	expect(t, a.thumbs.worker.runNow(), false)
	status := a.thumbs.getStatus()
	expect(t, []any{status.Count, status.Waiting, status.Todo, status.Running}, []any{1, "wifi", 2, false})
	a.host.SetMetered(false)
	expect(t, a.thumbs.worker.runNow(), true)
	status = a.thumbs.getStatus()
	expect(t, []any{status.Count, status.Waiting, status.Todo, len(status.Failures)}, []any{3, "", 0, 0})
	expect(t, exists(a.thumbs.temp), false)

	// A photo that is gone doesn't need one anymore, but not at once.
	a.noError(os.Remove(a.clouds + "/Un/IMG_0001.jpg"))
	expect(t, a.thumbs.worker.runNow(), true)
	expect(t, a.thumbs.getStatus().Count, 3)
	for name, entry := range a.thumbs.known {
		a.thumbs.known[name] = thumbEntry{entry.size, time.Now().Add(-48 * time.Hour)}
	}
	expect(t, a.thumbs.worker.runNow(), true)
	expect(t, a.thumbs.getStatus().Count, 2)

	a.mustCall("thumbs.stop", params{})
	write(a.clouds+"/Un/IMG_0005.jpg", "five")
	expect(t, a.thumbs.worker.runNow(), false)
	expect(t, a.thumbs.getStatus().Waiting, "paused")
}

// The copy of a photo needs no download, even after deleting the original.
func TestThumbsOfBackup(t *testing.T) {
	a := newTestAppFor(t, "android", map[string]string{"Un": fakeCloud})
	photo := a.write(a.pc+"/DCIM/IMG_0001.jpg", "one")
	date := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	a.noError(os.Chtimes(photo, date, date))
	a.noError(os.MkdirAll(a.clouds+"/Un/Photos", 0o700))
	a.mustCall("backup.set", params{"enabled": true, "sources": []string{a.pc + "/DCIM"}, "target": "Un:Photos"})
	expect(t, a.RunBackground(), true)
	item := a.item("Un:Photos/2026-03/IMG_0001.jpg")
	expect(t, a.thumbs.has(thumbName(item.Name, item.Size, item.Modified)), true)
}

func TestUselessThumbs(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	a.write(a.clouds+"/Un/IMG_0001.jpg", "not a picture")
	a.write(a.clouds+"/Un/IMG_0002.heic", "unknown on Windows")
	expect(t, a.thumbs.worker.runNow(), true)
	item := a.item("Un:IMG_0001.jpg")
	expect(t, a.thumbs.has(thumbName(item.Name, item.Size, item.Modified)), true)
	expect(t, a.thumbs.getStatus().Count, 0)
	// It is tried again when it is opened.
	if _, err := a.LoadPicture("/photo", item.ID, item.Size, item.Modified); err == nil {
		t.Fatal("picture")
	}
}
