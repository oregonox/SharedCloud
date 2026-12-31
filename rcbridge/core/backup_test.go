// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestBackup(t *testing.T) {
	a := newTestAppFor(t, "android", map[string]string{"Cloud": fakeCloud})
	camera, target := a.pc+"/DCIM", a.clouds+"/Cloud/Photos/"
	a.noError(os.MkdirAll(target, 0o700))
	write := func(name string, content string, date string) string {
		path := a.write(camera+"/"+name, content)
		day, err := time.Parse(time.DateOnly, date)
		a.noError(err)
		a.noError(os.Chtimes(path, day, day.Add(12*time.Hour)))
		return path
	}
	write("Camera/a.jpg", "one", "2026-01-05")
	write("Camera/b.MP4", "film", "2026-02-05")
	write("Camera/notes.txt", "no photo", "2026-02-05")
	write("Camera/empty.jpg", "", "2026-02-05")
	write(".thumbnails/c.jpg", "small", "2026-02-05")
	write("Camera/.trashed-d.jpg", "deleted", "2026-02-05")
	// The same photo in another folder, and another one with the same name.
	write("Album/a.jpg", "one", "2026-01-05")
	write("Autre/a.jpg", "another", "2026-01-06")

	settings := params{"enabled": true, "sources": []string{camera, camera + "/Camera"}, "target": "Cloud:Photos", "videos": true}
	_, message := a.call("backup.set", params{"enabled": true, "sources": []string{}, "target": "Cloud:Photos"})
	expect(t, message, "Choisissez au moins un dossier de photos.")
	_, message = a.call("backup.set", params{"enabled": true, "sources": []string{camera}, "target": a.pc})
	expect(t, message, "Choisissez un dossier dans un de vos clouds.")

	// Nothing uses mobile data.
	a.host.SetMetered(true)
	status := a.mustCall("backup.set", settings).(map[string]any)
	expect(t, status["sources"], []string{camera})
	expect(t, a.host.Background, `{"files":false,"metered":false,"photos":true}`)
	expect(t, a.RunBackground(), false)
	expect(t, []any{a.backup.getStatus().Waiting, a.backup.getStatus().Todo}, []any{"wifi", 3})
	expect(t, tree(t, target), "")
	a.host.SetMetered(false)

	run := func(complete bool, expected string) {
		t.Helper()
		expect(t, a.RunBackground(), complete)
		expect(t, tree(t, target), expected)
		expect(t, a.host.IsWorking("backup"), 0)
	}
	all := "2026-01/a (1).jpg=one 2026-01/a.jpg=another 2026-02/b.MP4=film"
	run(true, all)
	if a.backup.getStatus().LastSuccess == 0 || len(a.backup.getStatus().Failures) != 0 {
		t.Fatal(a.backup.getStatus())
	}
	info, err := os.Stat(target + "2026-02/b.MP4")
	a.noError(err)
	expect(t, info.ModTime().UTC().Format(time.DateOnly), "2026-02-05")

	// Nothing is copied twice, also if the list gets lost.
	run(true, all)
	a.noError(os.Remove(a.backup.path))
	a.backup.saved = nil
	run(true, all)
	// Deleted copies don't come back, and deleted photos are kept in the cloud.
	a.noError(os.Remove(target + "2026-02/b.MP4"))
	a.noError(os.Remove(camera + "/Autre/a.jpg"))
	a.noError(os.Rename(camera+"/Album/a.jpg", camera+"/a.jpg"))
	all = "2026-01/a (1).jpg=one 2026-01/a.jpg=another 2026-02/"
	run(true, all)

	// The camera may still be writing to it.
	fresh := a.write(camera+"/neu.jpg", "neu")
	run(false, all)
	a.noError(os.Chtimes(fresh, time.Now(), time.Now().Add(-time.Minute)))
	month := time.Now().Add(-time.Minute).Format("2006-01")
	run(true, strings.TrimSpace(all+" "+month+"/neu.jpg=neu"))

	// The folder follows the user.
	a.mustCall("rename", params{"id": "Cloud:Photos", "name": "Images"})
	target = a.clouds + "/Cloud/Images/"
	write("e.jpg", "e", "2025-03-01")
	all = "2025-03/e.jpg=e " + all + " " + month + "/neu.jpg=neu"
	run(true, all)
	a.mustCall("connection.rename", params{"from": "Cloud", "to": "Nuage"})
	expect(t, a.state.get().Backup.Target, "Nuage:Images")
	a.connect("Autre", fakeCloud)

	// A new folder needs everything, but only the new ones if the user wants that.
	settings["target"], settings["onlyNew"], settings["videos"] = "Autre:", true, false
	a.mustCall("backup.set", settings)
	target = a.clouds + "/Autre"
	run(true, "")
	settings["onlyNew"] = false
	a.mustCall("backup.set", settings)
	run(true, "2025-03/e.jpg=e 2026-01/a.jpg=one "+month+"/neu.jpg=neu")

	// The cloud is gone.
	write("f.jpg", "f", "2025-03-01")
	a.mustCall("connection.delete", params{"name": "Autre"})
	expect(t, a.RunBackground(), false)
	expect(t, a.backup.getStatus().Failures, []transferFailure{{"Autre", "Ce cloud n'est plus connecté. Reconnectez-le ou choisissez un autre dossier."}})
	settings["target"] = "Nuage:Vide"
	a.mustCall("mkdir", params{"id": "Nuage:", "name": "Vide"})
	a.mustCall("backup.set", settings)
	a.mustCall("delete", params{"ids": []string{"Nuage:Vide"}})
	expect(t, a.RunBackground(), false)
	expect(t, a.backup.getStatus().Failures[0].Message, "Le dossier de sauvegarde a été supprimé. Choisissez-en un autre.")
	if exists(a.clouds + "/Cloud/Vide") {
		t.Fatal("created again")
	}

	// The user doesn't want it right now.
	settings["target"] = "Nuage:Images"
	a.mustCall("backup.set", settings)
	a.CancelBackground()
	expect(t, a.RunBackground(), false)
	expect(t, a.backup.getStatus().Waiting, "paused")
	settings["enabled"] = false
	a.mustCall("backup.set", settings)
	expect(t, a.RunBackground(), true)
	expect(t, a.host.Background, `{"files":false,"metered":false,"photos":false}`)
}

// The same with the loop that normally runs.
func TestBackupLoop(t *testing.T) {
	a := newTestAppFor(t, "android", map[string]string{"Cloud": fakeCloud})
	a.Start()
	defer a.Stop()
	photo := a.write(a.pc+"/DCIM/a.jpg", "a")
	a.noError(os.Chtimes(photo, time.Now(), time.Unix(1e9, 0)))
	a.mustCall("backup.set", params{"enabled": true, "sources": []string{a.pc + "/DCIM"}, "target": "Cloud:"})
	a.wait("copy", func() bool { return exists(a.clouds + "/Cloud/2001-09/a.jpg") })
	photo = a.write(a.pc+"/DCIM/b.jpg", "b")
	a.noError(os.Chtimes(photo, time.Now(), time.Unix(1e9, 0)))
	a.wait("end", func() bool { return a.backup.getStatus().LastSuccess > 0 })
	a.mustCall("resumed", params{})
	a.wait("second copy", func() bool { return exists(a.clouds + "/Cloud/2001-09/b.jpg") })
}
