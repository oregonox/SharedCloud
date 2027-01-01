// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import "testing"

func TestAlbums(t *testing.T) {
	a := newTestAppFor(t, "android", map[string]string{"Nuage": fakeCloud})
	names := func(result any) []string {
		found := []string{}
		for _, item := range result.([]any) {
			album := item.(map[string]any)
			text := album["name"].(string) + ":"
			for _, photo := range album["items"].([]any) {
				text += " " + photo.(map[string]any)["id"].(string)
			}
			found = append(found, text)
		}
		return found
	}
	photo := func(id string) params {
		return params{"id": id, "name": nameOf(id), "size": 3, "modified": 1000}
	}

	expect(t, a.mustCall("albums", nil), []string{})
	a.write(a.clouds+"/Nuage/Photos/a.jpg", "a")
	result := a.mustCall("albums.create", params{"name": " Vacances ", "items": []params{photo("Nuage:Photos/a.jpg"), photo("Nuage:Photos/a.jpg")}})
	expect(t, names(result), []string{"Vacances: Nuage:Photos/a.jpg"})
	expect(t, names(a.mustCall("albums.create", params{"name": "amis"})), []string{"amis:", "Vacances: Nuage:Photos/a.jpg"})
	for _, name := range []string{"", "  ", "VACANCES"} {
		if _, message := a.call("albums.create", params{"name": name}); message == "" {
			t.Fatal(name)
		}
	}

	albums := a.mustCall("albums", nil).([]any)
	friends, holidays := albums[0].(map[string]any)["id"], albums[1].(map[string]any)["id"]
	expect(t, names(a.mustCall("albums.rename", params{"id": friends, "name": "Amis"}))[0], "Amis:")
	a.mustCall("albums.change", params{"id": friends, "add": []params{photo("/x/b.jpg"), photo("/x/c.jpg")}})
	expect(t, names(a.mustCall("albums.change", params{"id": friends, "remove": []string{"/x/b.jpg"}}))[0], "Amis: /x/c.jpg")

	// Albums follow what is renamed.
	a.mustCall("rename", params{"id": "Nuage:Photos", "name": "Bilder"})
	a.mustCall("rename", params{"id": "Nuage:Bilder/a.jpg", "name": "b.jpg"})
	expect(t, names(a.mustCall("albums", nil))[1], "Vacances: Nuage:Bilder/b.jpg")
	expect(t, a.state.get().Albums[0].Items[0].Name, "b.jpg")

	expect(t, names(a.mustCall("albums.delete", params{"id": holidays})), []string{"Amis: /x/c.jpg"})
	if _, message := a.call("albums.change", params{"id": holidays}); message == "" {
		t.Fatal("changed a deleted album")
	}
	expect(t, loadState(a.state.path).get().Albums[0].Name, "Amis")
	expect(t, tree(t, a.clouds+"/Nuage"), "Bilder/b.jpg=a")
}
