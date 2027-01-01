// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"os"
	"path"
	"strings"
	"testing"
	"time"
)

type trashed struct{ Key, Name, Origin, ID string }

func (a *testApp) trashed() []trashed {
	a.t.Helper()
	items := []trashed{}
	for _, item := range a.mustCall("trash", nil).([]any) {
		m := item.(map[string]any)
		items = append(items, trashed{m["key"].(string), m["name"].(string), m["origin"].(string), m["id"].(string)})
	}
	return items
}

func TestTrash(t *testing.T) {
	a := newTestAppFor(t, "android", map[string]string{"Nuage": fakeCloud})
	photo := a.write(a.pc+"/DCIM/a.jpg", "photo")
	old := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	a.noError(os.Chtimes(photo, old, old))
	a.write(a.pc+"/Dossier/sous/b.txt", "b")

	result := a.mustCall("delete", params{"ids": []string{photo, a.pc + "/Dossier"}}).(map[string]any)
	expect(t, result["failures"], []string{})
	expect(t, len(result["trashed"].([]any)), 2)
	// Nothing in the app shows the folder of the trash.
	expect(t, readAll(t, a.pc), "DCIM/")
	expect(t, readAll(t, a.pc+"/DCIM"), "")
	items := a.trashed()
	expect(t, len(items), 2)
	expect(t, []string{items[0].Name, items[1].Name}, []string{"Dossier", "a.jpg"})
	expect(t, items[1].Origin, photo)
	if _, err := os.Stat(items[1].ID); err != nil || !strings.HasPrefix(items[1].ID, a.pc+"/"+trashName+"/") {
		t.Fatal(items[1], err)
	}

	// Another file has the same name now, and the folder is missing.
	a.write(photo, "neu")
	a.backup.load()
	a.backup.saved[backupKey(Item{Name: "a (1).jpg", Size: 5, Modified: old.UnixMilli()})] = true
	expect(t, a.mustCall("trash.restore", params{"keys": []string{items[0].Key, items[1].Key}}), []string{})
	expect(t, tree(t, a.pc+"/DCIM"), "a (1).jpg=photo a.jpg=neu")
	expect(t, tree(t, a.pc+"/Dossier"), "sous/b.txt=b")
	expect(t, len(a.backup.saved), 0)
	restored, err := statLocal(a.pc + "/DCIM/a (1).jpg")
	a.noError(err)
	expect(t, restored.Modified, old.UnixMilli())
	expect(t, len(a.trashed()), 0)

	// Deleting something forever, now and later.
	a.mustCall("delete", params{"ids": []string{photo}, "forever": true})
	expect(t, len(a.trashed()), 0)
	a.mustCall("delete", params{"ids": []string{a.pc + "/DCIM/a (1).jpg"}})
	key := a.trashed()[0].Key
	// Only keys from the list can be used.
	a.mustCall("trash.delete", params{"keys": []string{a.pc + "/Dossier", key + "/..", "/"}})
	expect(t, tree(t, a.pc+"/Dossier"), "sous/b.txt=b")
	expect(t, len(a.trashed()), 1)
	expect(t, a.mustCall("trash.delete", params{"keys": []string{key}}), []string{})
	expect(t, len(a.trashed()), 0)

	// Files in clouds are not affected.
	a.write(a.clouds+"/Nuage/c.txt", "c")
	expect(t, a.mustCall("delete", params{"ids": []string{"Nuage:c.txt"}}), params{"failures": []string{}, "trashed": []string{}})
	expect(t, tree(t, a.clouds+"/Nuage"), "")
	expect(t, a.mustCall("delete", params{"ids": []string{a.pc + "/fehlt"}}).(map[string]any)["failures"],
		[]params{{"name": "fehlt", "message": string(errNotFound)}})
}

func TestTrashExpires(t *testing.T) {
	a := newTestAppFor(t, "android", nil)
	a.write(a.pc+"/neu.txt", "1")
	a.write(a.pc+"/alt.txt", "2")
	a.mustCall("delete", params{"ids": []string{a.pc + "/neu.txt", a.pc + "/alt.txt"}})
	for _, item := range a.trashed() {
		if item.Name == "alt.txt" {
			a.noError(writeTrashInfo(item.Key, trashInfo{item.Origin, time.Now().Add(-31 * 24 * time.Hour).UnixMilli()}))
		}
	}
	a.trash.expire()
	items := a.trashed()
	expect(t, len(items), 1)
	expect(t, items[0].Name, "neu.txt")

	// Other apps can change these files.
	outside := path.Dir(a.pc) + "/data/x.txt"
	for _, origin := range []string{outside, a.pc + "/../data/x.txt", "relative", "/"} {
		a.noError(writeTrashInfo(items[0].Key, trashInfo{origin, time.Now().UnixMilli()}))
		if failures := a.mustCall("trash.restore", params{"keys": []string{items[0].Key}}).([]any); len(failures) != 1 {
			t.Fatal(origin, failures)
		}
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("restored outside")
	}
}

func TestTrashDocuments(t *testing.T) {
	a := newTestAppFor(t, "android", nil)
	a.host.Access = false
	a.write(a.pc+"/Gewählt/sous/a.txt", "a")
	a.write(a.pc+"/Gewählt/b.txt", "b")
	a.host.Docs.Add(a.pc + "/Gewählt")
	d, _, err := a.device()
	a.noError(err)
	root := d.Places[0].ID

	expect(t, a.mustCall("delete", params{"ids": []string{root + "/sous", root + "/b.txt"}}).(map[string]any)["failures"], []string{})
	expect(t, tree(t, a.pc+"/Gewählt"), "")
	items := a.trashed()
	expect(t, len(items), 2)
	if !strings.HasPrefix(items[0].ID, a.trash.private()) {
		t.Fatal(items)
	}
	expect(t, a.mustCall("trash.restore", params{"keys": []string{items[0].Key, items[1].Key}}), []string{})
	expect(t, tree(t, a.pc+"/Gewählt"), "b.txt=b sous/a.txt=a")
	expect(t, len(a.trashed()), 0)
}

func TestNoTrashOnWindows(t *testing.T) {
	a := newTestApp(t, nil)
	a.write(a.pc+"/Documents/a.txt", "a")
	expect(t, a.mustCall("delete", params{"ids": []string{a.pc + "/Documents/a.txt"}}), params{"failures": []string{}, "trashed": []string{}})
	expect(t, tree(t, a.pc), "Documents/")
	expect(t, len(a.trashed()), 0)
}
