// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"os"
	"testing"
	"time"
)

func TestClean(t *testing.T) {
	oldDouble, oldLarge := minDoubleSize, minLargeSize
	minDoubleSize, minLargeSize = 3, 10
	defer func() { minDoubleSize, minLargeSize = oldDouble, oldLarge }()

	a := newTestAppFor(t, "android", map[string]string{"Nuage": fakeCloud})
	a.noError(createRemote("Coffre", typeVault, remoteConfig{"remote": "Nuage:Coffre", "password": "first", "password2": "second"}))
	now := time.Now().Truncate(time.Second)
	write := func(name string, content string, age int) {
		a.write(name, content)
		date := now.Add(-time.Duration(age) * time.Hour)
		a.noError(os.Chtimes(name, date, date))
	}
	write(a.pc+"/a.txt", "same content", 1)
	write(a.pc+"/Sous/autre nom.txt", "same content", 5)
	write(a.pc+"/Sous/b.txt", "diff content", 5)
	write(a.pc+"/petit.txt", "1", 5)
	write(a.pc+"/petit (1).txt", "1", 5)
	a.noError(os.Link(a.pc+"/a.txt", a.pc+"/lien.txt"))
	write(a.clouds+"/Nuage/c.txt", "cloud", 3)
	write(a.clouds+"/Nuage/c (1).txt", "cloud", 9)
	write(a.clouds+"/Nuage/d.txt", "CLOUD", 9)
	// The same file in another place is a copy and not a mistake.
	write(a.clouds+"/Nuage/Autre.txt", "same content", 1)
	write(a.pc+"/v.txt", "vault", 7)
	expect(t, a.transfer("Coffre:", false, keepBoth, a.pc+"/v.txt").Failures, []string{})
	_, err := createDir("Coffre:", "x")
	a.noError(err)
	expect(t, a.transfer("Coffre:x", false, keepBoth, a.pc+"/v.txt").Failures, []string{})

	var status cleanStatus
	a.mustCall("clean.start", params{"places": []string{a.pc, "Nuage:", "Coffre:"}})
	a.wait("doubles", func() bool {
		result, err := a.cleaningStatus()
		a.noError(err)
		status = result.(cleanStatus)
		return status.Step == ""
	})
	var found [][]string
	for _, group := range status.Groups {
		ids := []string{map[bool]string{true: "sure", false: "probably"}[group.Sure]}
		for _, item := range group.Items {
			ids = append(ids, item.ID)
		}
		found = append(found, ids)
	}
	expect(t, len(found), 3)
	expect(t, found[0], []string{"sure", a.pc + "/Sous/autre nom.txt", a.pc + "/a.txt"})
	for _, ids := range found[1:] {
		if ids[0] == "sure" {
			expect(t, ids, []string{"sure", "Nuage:c.txt", "Nuage:c (1).txt"})
		} else {
			expect(t, ids, []string{"probably", "Coffre:v.txt", "Coffre:x/v.txt"})
		}
	}
	expect(t, len(status.Large), 4+1)
	a.mustCall("clean.stop", nil)
}

func TestFreePhotos(t *testing.T) {
	a := newTestAppFor(t, "android", map[string]string{"Nuage": fakeCloud, "Safe": fakeSafe})
	a.noError(createRemote("Coffre", typeVault, remoteConfig{"remote": "Nuage:Coffre", "password": "first", "password2": "second"}))
	for _, name := range []string{"a.jpg", "b.jpg", "c.jpg", "d.jpg", "e.jpg"} {
		a.write(a.pc+"/DCIM/"+name, "photo "+name)
	}
	expect(t, a.transfer("Coffre:", false, keepBoth, a.pc+"/DCIM/a.jpg").Failures, []string{})
	a.write(a.clouds+"/Safe/b.jpg", "photo b.jpg")
	// The same size, but something else.
	a.write(a.clouds+"/Nuage/c.jpg", "PHOTO c.jpg")
	a.write(a.clouds+"/Nuage/d.jpg", "short")
	expect(t, a.transfer("Coffre:", false, keepBoth, a.pc+"/DCIM/d.jpg").Failures, []string{})
	a.mustCall("favorites.set", params{"items": []favorite{{ID: a.pc + "/DCIM/a.jpg"}}, "add": true})

	// This one has no checksums at all, but mobile data isn't used for downloading
	// whole copies.
	a.noError(createRemote("Double", typeVault, remoteConfig{"remote": "Coffre:Double", "password": "first", "password2": "second"}))
	expect(t, a.transfer("Double:", false, keepBoth, a.pc+"/DCIM/e.jpg").Failures, []string{})
	a.write(a.pc+"/DCIM/f.jpg", "PHOTO e.jpg")
	double := func(name string, metered bool) int {
		a.host.SetMetered(metered)
		result := a.mustCall("photos.free", params{"photos": []params{{"id": a.pc + "/DCIM/" + name, "copies": []string{"Double:e.jpg"}}}}).(map[string]any)
		return len(result["freed"].([]any))
	}
	expect(t, double("e.jpg", true), 0)
	expect(t, double("f.jpg", false), 0)
	expect(t, double("e.jpg", false), 1)
	a.noError(os.Rename(a.pc+"/DCIM/f.jpg", a.pc+"/DCIM/e.jpg"))

	photo := func(name string, copies ...string) params {
		return params{"id": a.pc + "/DCIM/" + name, "copies": copies}
	}
	result := a.mustCall("photos.free", params{"photos": []params{
		photo("a.jpg", "Coffre:a.jpg"), photo("b.jpg", "Nuage:b.jpg", "Safe:b.jpg"), photo("c.jpg", "Nuage:c.jpg"),
		// A copy on the device is no copy, and this one has another size.
		photo("d.jpg", a.pc+"/DCIM/d.jpg", "Nuage:d.jpg"), photo("e.jpg", "Coffre:a.jpg"),
	}}).(map[string]any)
	expect(t, len(result["freed"].([]any)), 2)
	expect(t, len(result["failures"].([]any)), 3)
	expect(t, tree(t, a.pc+"/DCIM"), "c.jpg=photo c.jpg d.jpg=photo d.jpg e.jpg=PHOTO e.jpg")
	// This is the same photo.
	expect(t, a.state.get().Favorites, []favorite{{ID: "Coffre:a.jpg"}})
	// Otherwise, there would be no more space than before.
	expect(t, len(a.trashed()), 0)

	// The encrypted copy is compared without downloading it, and a wrong one
	// with the same size is noticed.
	a.write(a.pc+"/DCIM/a.jpg", "PHOTO a.jpg")
	result = a.mustCall("photos.free", params{"photos": []params{photo("a.jpg", "Coffre:a.jpg")}}).(map[string]any)
	expect(t, result["freed"], []string{})
	expect(t, readAll(t, a.pc+"/DCIM"), "a.jpg c.jpg d.jpg e.jpg")
}
