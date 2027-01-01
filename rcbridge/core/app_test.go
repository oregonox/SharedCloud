// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"rcbridge/core/fakehost"
)

var none = []transferFailure{}

func TestTransfers(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud, "Deux": fakeCloud})
	one, two := filepath.Join(a.clouds, "Un"), filepath.Join(a.clouds, "Deux")

	// Every combination of places.
	a.write(a.pc+"/doc/sous/a.txt", "a")
	a.noError(os.MkdirAll(a.pc+"/doc/vide", 0o700))
	result := a.transfer("Un:", false, keepBoth, a.pc+"/doc")
	expect(t, result, transferResult{Files: 1, Failures: none})
	expect(t, tree(t, one), "doc/sous/a.txt=a doc/vide/")
	expect(t, a.transfer("Deux:", false, keepBoth, "Un:doc").Failures, none)
	expect(t, tree(t, two), "doc/sous/a.txt=a doc/vide/")
	expect(t, a.transfer(a.pc+"/doc/sous", false, keepBoth, "Deux:doc/sous/a.txt").Failures, none)
	expect(t, tree(t, a.pc), "doc/sous/a (1).txt=a doc/sous/a.txt=a doc/vide/")

	// Moving deletes the source, also between places.
	expect(t, a.transfer("Un:", true, keepBoth, "Deux:doc/sous/a.txt").Failures, none)
	expect(t, tree(t, two), "doc/sous/ doc/vide/")
	expect(t, a.transfer("Un:doc", true, keepBoth, "Un:a.txt").Failures, none)
	expect(t, tree(t, one), "doc/a.txt=a doc/sous/a.txt=a doc/vide/")
	expect(t, a.transfer(a.pc, true, keepBoth, a.pc+"/doc/sous/a (1).txt").Failures, none)
	expect(t, tree(t, a.pc), "a (1).txt=a doc/sous/a.txt=a doc/vide/")
}

func TestConflicts(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud, "Deux": fakeCloud})
	folder := func(id string) string {
		if isLocal(id) {
			return id
		}
		return filepath.Join(a.clouds, strings.Replace(id, ":", "/", 1))
	}

	// Every combination uses new folders.
	number := 0
	for _, places := range [][2]string{{a.pc + "/", a.pc + "/"}, {a.pc + "/", "Un:"}, {"Un:", a.pc + "/"}, {"Un:", "Un:"}, {"Un:", "Deux:"}} {
		for _, test := range []struct {
			mode     conflictMode
			move     bool
			source   string
			expected string
		}{
			{keepBoth, false, "a.txt=new", "a (1).txt=new a.txt=old"},
			{replace, false, "a.txt=new", "a.txt=new"},
			{skip, false, "a.txt=new", "a.txt=old"},
			{keepBoth, true, "", "a (1).txt=new a.txt=old"},
			{replace, true, "", "a.txt=new"},
			{skip, true, "a.txt=new", "a.txt=old"},
		} {
			number++
			suffix := strings.Repeat("x", number)
			source, target := places[0]+"source"+suffix, places[1]+"target"+suffix
			a.write(folder(source)+"/a.txt", "new")
			a.write(folder(target)+"/a.txt", "old")

			request := transferRequest{Sources: []string{source + "/a.txt"}, Target: target, Move: test.move, Conflict: test.mode}
			if count, err := countConflicts(request); count != 1 || err != nil {
				t.Fatal(places, count, err)
			}
			if failures := a.transfer(target, test.move, test.mode, source+"/a.txt").Failures; len(failures) > 0 {
				t.Fatal(places, test, failures)
			}
			if actual := tree(t, folder(source)) + "|" + tree(t, folder(target)); actual != test.source+"|"+test.expected {
				t.Fatal(places, test, actual)
			}
		}
	}
}

func TestUnusualTransfers(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	one := filepath.Join(a.clouds, "Un")
	a.write(a.pc+"/doc/a.txt", "a")
	a.write(one+"/doc/a.txt", "a")

	// Into itself.
	for _, root := range []string{a.pc + "/", "Un:"} {
		if len(a.transfer(root+"doc", true, keepBoth, root+"doc").Failures) == 0 {
			t.Fatal("moved into itself")
		}
	}
	// Onto itself.
	for _, mode := range []conflictMode{keepBoth, skip, replace} {
		a.transfer(a.pc+"/doc", true, mode, a.pc+"/doc/a.txt")
		a.transfer("Un:doc", true, mode, "Un:doc/a.txt")
	}
	expect(t, tree(t, a.pc), "doc/a.txt=a")
	expect(t, tree(t, one), "doc/a.txt=a")

	// Links are never followed, otherwise moving would delete something else.
	if runtime.GOOS != "windows" {
		a.write(a.pc+"/ailleurs/important.txt", "i")
		a.noError(os.Symlink(a.pc+"/ailleurs", a.pc+"/doc/lien"))
		if len(a.transfer("Un:", true, keepBoth, a.pc+"/doc").Failures) == 0 {
			t.Fatal("link was ignored without telling it")
		}
		expect(t, tree(t, a.pc+"/ailleurs"), "important.txt=i")
	}

	// Sources with the same name don't replace each other.
	a.write(a.pc+"/1/b.txt", "1")
	a.write(a.pc+"/2/b.txt", "2")
	a.noError(os.MkdirAll(a.pc+"/cible", 0o700))
	expect(t, a.transfer(a.pc+"/cible", true, replace, a.pc+"/1/b.txt", a.pc+"/2/b.txt").Failures, none)
	expect(t, tree(t, a.pc+"/cible"), "b (1).txt=2 b.txt=1")

	// Names from a cloud can't leave the folder.
	if runtime.GOOS != "windows" {
		a.write(one+`/..\..\evil: .txt`, "e")
		a.noError(os.MkdirAll(a.pc+"/recu", 0o700))
		expect(t, a.transfer(a.pc+"/recu", false, keepBoth, `Un:..\..\evil: .txt`).Failures, none)
		expect(t, tree(t, a.pc+"/recu"), ".._.._evil_ .txt=e")
	}
}

func TestVault(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud, "Safe": fakeSafe})
	expect(t, a.mustCall("setup.vaultClouds", params{}), []string{"Un"})

	step := a.mustCall("setup.vault", params{"cloud": "Un", "folder": "Coffre"}).(map[string]any)
	password, password2 := step["password"].(string), step["password2"].(string)
	if len(password) < 30 || password == password2 {
		t.Fatal("weak passwords")
	}
	if _, message := a.call("setup.create", params{"password": "", "password2": ""}); message == "" {
		t.Fatal("not confirmed")
	}
	result := a.mustCall("setup.create", params{"password": password[len(password)-4:], "password2": password2[len(password2)-4:]}).(map[string]any)
	vault := result["remote"].(string)

	a.write(a.pc+"/secret.txt", "très secret")
	expect(t, a.transfer(vault+":", false, keepBoth, a.pc+"/secret.txt").Failures, none)
	expect(t, readAll(t, vault+":"), "secret.txt")
	raw := tree(t, filepath.Join(a.clouds, "Un"))
	if strings.Contains(raw, "secret") || !strings.HasPrefix(raw, "Coffre/") {
		t.Fatal("not encrypted: " + raw)
	}
	h, err := a.home()
	a.noError(err)
	expect(t, h.Hidden, []string{"Un:Coffre"})

	// The passwords are not in anything that is stored.
	files, _ := filepath.Glob(a.dir + "/*")
	for _, file := range files {
		if data, _ := os.ReadFile(file); bytes.Contains(data, []byte(password)) || bytes.Contains(data, []byte("Coffre")) {
			t.Fatal("not encrypted: " + file)
		}
	}

	// Open it again with wrong and then correct passwords.
	a.mustCall("connection.delete", params{"name": vault})
	for _, wrong := range []bool{true, false} {
		expect(t, a.mustCall("setup.vault", params{"cloud": "Un", "folder": "Coffre", "existing": true}).(map[string]any)["existing"], true)
		first := password
		if wrong {
			first = "faux"
		}
		_, message := a.call("setup.open", params{"password": first, "password2": password2})
		expect(t, message != "", wrong)
	}
	expect(t, readAll(t, vault+":"), "secret.txt")
}

func TestCommon(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud, "Deux": fakeCloud, "Safe": fakeSafe})
	step := a.mustCall("setup.common", params{"cloud": "Un"}).(map[string]any)
	password, password2 := step["password"].(string), step["password2"].(string)
	a.mustCall("setup.create", params{"password": password[len(password)-4:], "password2": password2[len(password2)-4:]})
	a.Start()

	synced := func() bool {
		status, err := a.common.status()
		a.noError(err)
		for _, cloud := range status.Clouds {
			if cloud.Error != "" {
				t.Fatal(cloud.Name + ": " + cloud.Error)
			}
			if cloud.LastSuccess == 0 {
				return false
			}
		}
		return !status.Dirty && status.Running == ""
	}
	status, _ := a.common.status()
	files := status.Files
	safe := filepath.Join(a.clouds, "Safe", commonFolder, commonFiles)
	a.wait("first copy", synced)

	a.write(a.pc+"/a.txt", "a")
	a.mustCall("transfer", params{"sources": []string{a.pc + "/a.txt"}, "target": files, "conflict": "both"})
	a.wait("copy", func() bool { _, err := os.Stat(safe + "/a.txt"); return err == nil })
	a.wait("end", synced)
	// Encrypted by the app, except if the cloud does that itself.
	expect(t, tree(t, safe), "a.txt=a")
	for _, cloud := range []string{"Un", "Deux"} {
		if raw := tree(t, filepath.Join(a.clouds, cloud)); strings.Contains(raw, "a.txt") {
			t.Fatal("not encrypted: " + raw)
		}
	}
	expect(t, readAll(t, "Commun-Deux:"+commonFiles), "a.txt")

	// A cloud that is connected later also gets a copy.
	a.connect("Trois", fakeSafe)
	a.common.request()
	a.wait("new cloud", func() bool {
		_, err := os.Stat(filepath.Join(a.clouds, "Trois", commonFolder, commonFiles, "a.txt"))
		return err == nil
	})
	a.wait("end", synced)

	// Deleted files stay in the trash of the copies for a while.
	expect(t, a.mustCall("delete", params{"ids": []string{files + "/a.txt"}}).(map[string]any)["failures"], []string{})
	today := time.Now().Format(time.DateOnly)
	a.wait("trash", func() bool {
		_, err := os.Stat(filepath.Join(a.clouds, "Safe", commonFolder, commonTrash, today, "a.txt"))
		return err == nil
	})
	a.wait("end", synced)

	// Never use a copy as the original by itself.
	a.mustCall("connection.delete", params{"name": "Un"})
	status, err := a.common.status()
	a.noError(err)
	expect(t, status.Lost, "Un")
	a.connect("Un", fakeCloud)
	status, _ = a.common.status()
	expect(t, status.Lost, "")
	expect(t, status.Files, files)

	// Use the existing folder again.
	a.mustCall("common.remove", params{})
	expect(t, a.mustCall("setup.common", params{"cloud": "Un"}).(map[string]any)["existing"], true)
	if _, message := a.call("setup.open", params{"password": "faux", "password2": password2}); message == "" {
		t.Fatal("wrong password accepted")
	}
	expect(t, a.mustCall("setup.common", params{"cloud": "Un"}).(map[string]any)["existing"], true)
	a.mustCall("setup.open", params{"password": password, "password2": password2})
	a.Stop()
}

func TestCommonSetup(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud, "Deux": fakeCloud, "Safe": fakeSafe})
	// The folder of someone who has lost the passwords.
	a.write(a.clouds+"/Un/MesDrives/illisible", "x")
	a.write(a.clouds+"/Un/MesDrives (ancien)/plus vieux", "y")
	a.write(a.clouds+"/Deux/autre.txt", "z")
	a.noError(os.Rename(a.clouds+"/Deux", a.clouds+"/panne"))

	// A cloud that doesn't respond must not prevent creating the folder.
	choices, err := commonChoices()
	a.noError(err)
	expect(t, len(choices), 3)
	expect(t, choices[0], commonChoice{Cloud: "Un", HasFiles: true})
	expect(t, choices[1], commonChoice{Cloud: "Safe", Encrypted: true})
	expect(t, choices[2].Cloud, "Deux")
	expect(t, choices[2].Error != "", true)
	if _, message := a.call("setup.common", params{"cloud": "Deux"}); !strings.Contains(message, "ne répond pas") {
		t.Fatal("wrong message: " + message)
	}

	expect(t, a.mustCall("setup.common", params{"cloud": "Un"}).(map[string]any)["existing"], true)
	step := a.mustCall("setup.common", params{"cloud": "Un", "fresh": true}).(map[string]any)
	password, password2 := step["password"].(string), step["password2"].(string)
	// Nothing happens before the passwords are saved.
	expect(t, tree(t, a.clouds+"/Un"), "MesDrives (ancien)/plus vieux=y MesDrives/illisible=x")
	a.mustCall("setup.create", params{"password": password[len(password)-4:], "password2": password2[len(password2)-4:]})
	expect(t, tree(t, a.clouds+"/Un/MesDrives (ancien)"), "plus vieux=y")
	expect(t, tree(t, a.clouds+"/Un/MesDrives (ancien) (1)"), "illisible=x")

	a.Start()
	a.write(a.pc+"/a.txt", "a")
	files := a.mustCall("common.status", params{}).(map[string]any)["files"].(string)
	expect(t, a.transfer(files, false, keepBoth, a.pc+"/a.txt").Failures, none)
	a.common.request()
	a.wait("copy", func() bool { _, err := os.Stat(a.clouds + "/Safe/MesDrives/Fichiers/a.txt"); return err == nil })
	a.wait("error", func() bool { return a.state.get().Common.Errors["Deux"] != "" })

	// It gets its copy once it works again.
	a.noError(os.Rename(a.clouds+"/panne", a.clouds+"/Deux"))
	a.common.request()
	a.wait("late copy", func() bool { return a.state.get().Common.Success["Deux"] != 0 })
	expect(t, readAll(t, "Commun-Deux:"+commonFiles), "a.txt")
	a.Stop()
}

func TestFavorites(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud, "Deux": fakeCloud})
	a.write(a.clouds+"/Un/Projets/sous/a.txt", "abc")
	a.write(a.clouds+"/Un/b.txt", "b")
	a.write(a.pc+"/c.txt", "c")

	set := func(add bool, ids ...string) {
		t.Helper()
		items := []params{}
		for _, id := range ids {
			items = append(items, params{"id": id, "dir": !strings.HasSuffix(id, ".txt")})
		}
		a.mustCall("favorites.set", params{"items": items, "add": add})
	}
	// All of them, with a question mark if something is missing.
	get := func() string {
		t.Helper()
		result, err := a.listFavorites(true)
		a.noError(err)
		expect(t, result.Failures, none)
		ids := []string{}
		for _, item := range result.Items {
			expect(t, item.Parent, parentID(item.ID))
			id := strings.Replace(item.ID, a.pc, "PC", 1)
			if item.Missing {
				id += "?"
			}
			ids = append(ids, id)
		}
		return strings.Join(ids, " ")
	}

	set(true, "Un:Projets", "Un:Projets/sous/a.txt", a.pc+"/c.txt")
	set(true, "Un:Projets")
	expect(t, get(), "Un:Projets/sous/a.txt PC/c.txt Un:Projets")
	result, err := a.listFavorites(false)
	a.noError(err)
	expect(t, result.Items[0].Size, int64(3))
	expect(t, result.Items[2].Dir, true)
	// Places are always visible anyway.
	if _, message := a.call("favorites.set", params{"items": []params{{"id": "Un:"}}, "add": true}); message == "" {
		t.Fatal("place is a favorite")
	}

	// They are still there after starting the app again.
	expect(t, len(loadState(a.state.path).data.Favorites), 3)

	// They follow what they refer to.
	a.mustCall("rename", params{"id": "Un:Projets", "name": "Travail"})
	expect(t, get(), "Un:Travail/sous/a.txt PC/c.txt Un:Travail")
	expect(t, a.transfer("Deux:", true, keepBoth, "Un:Travail").Failures, none)
	expect(t, get(), "Deux:Travail/sous/a.txt PC/c.txt Deux:Travail")
	expect(t, a.transfer(a.pc, true, keepBoth, "Deux:Travail/sous").Failures, none)
	expect(t, get(), "PC/sous/a.txt PC/c.txt Deux:Travail")
	expect(t, a.transfer(a.pc+"/sous", true, keepBoth, a.pc+"/c.txt").Failures, none)
	expect(t, get(), "PC/sous/a.txt PC/sous/c.txt Deux:Travail")
	// Copies are something else.
	expect(t, a.transfer("Un:", false, keepBoth, a.pc+"/sous").Failures, none)
	expect(t, get(), "PC/sous/a.txt PC/sous/c.txt Deux:Travail")

	// Replacing a favorite with another one must not show it twice.
	a.write(a.pc+"/neuf/a.txt", "neuf")
	set(true, a.pc+"/neuf/a.txt")
	expect(t, a.transfer(a.pc+"/sous", true, replace, a.pc+"/neuf/a.txt").Failures, none)
	expect(t, get(), "PC/sous/c.txt Deux:Travail PC/sous/a.txt")

	// Renamed and disconnected clouds.
	a.mustCall("connection.rename", params{"from": "Deux", "to": "Trois"})
	expect(t, get(), "PC/sous/c.txt Trois:Travail PC/sous/a.txt")
	a.mustCall("connection.delete", params{"name": "Trois"})
	expect(t, get(), "PC/sous/c.txt PC/sous/a.txt")
	expect(t, len(a.state.get().Favorites), 3)

	// Deleted by another program and by the app.
	a.noError(os.Remove(a.pc + "/sous/c.txt"))
	expect(t, get(), "PC/sous/c.txt? PC/sous/a.txt")
	set(false, a.pc+"/sous/c.txt")
	expect(t, get(), "PC/sous/a.txt")
	a.mustCall("delete", params{"ids": []string{a.pc + "/sous"}})
	expect(t, get(), "")
}

func TestOpenedFiles(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	one := filepath.Join(a.clouds, "Un")
	a.write(one+"/a.txt", "1")
	a.write(one+"/b.txt", "b")
	a.write(one+"/p.exe", "p")
	go a.opened.loop()

	expect(t, a.mustCall("open", params{"id": "Un:p.exe"}), params{"program": true})
	path, editable, err := a.opened.get("Un:a.txt")
	a.noError(err)
	expect(t, editable, true)
	expect(t, filepath.Base(path), "a.txt")

	a.write(path, "22")
	a.wait("save", func() bool { return tree(t, one) == "a.txt=22 b.txt=b p.exe=p" })
	event := <-a.events
	expect(t, event[1], params{"name": "a.txt", "dir": "Un:", "conflict": false})

	// Both have changed.
	a.write(one+"/a.txt", "cloud")
	a.write(path, "pc!")
	a.wait("conflict", func() bool { return tree(t, one) == "a (modifié sur ce PC).txt=pc! a.txt=cloud b.txt=b p.exe=p" })
	expect(t, (<-a.events)[1].(map[string]any)["conflict"], true)

	// Renamed while it is open.
	path, _, err = a.opened.get("Un:b.txt")
	a.noError(err)
	a.mustCall("rename", params{"id": "Un:b.txt", "name": "c.txt"})
	a.write(path, "bb")
	a.wait("renamed", func() bool { return strings.Contains(tree(t, one), "c.txt=bb") })
	<-a.events

	// The cleanup at the start may run after a file was opened.
	a.opened.clean(false)
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}

	// Nothing stays on the PC.
	a.opened.close()
	if _, err := os.Stat(a.opened.dir); !os.IsNotExist(err) {
		t.Fatal("files were left behind: " + tree(t, a.opened.dir))
	}
}

func TestConfig(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	export := a.pc + "/mesdrives.conf"
	a.host.Target = func() string { return export }
	a.host.Next = func() []string { return []string{export} }

	if _, message := a.call("export", params{"password": "court"}); message == "" {
		t.Fatal("weak password")
	}
	a.mustCall("export", params{"password": "un mot de passe"})
	a.mustCall("connection.rename", params{"from": "Un", "to": "Autre"})
	a.mustCall("import.pick", params{})
	if _, message := a.call("import", params{"password": "faux"}); message != "Mot de passe incorrect." {
		t.Fatal(message)
	}
	a.mustCall("import", params{"password": "un mot de passe"})
	configs, err := remoteConfigs()
	a.noError(err)
	expect(t, len(configs), 1)
	expect(t, configs["Un"]["type"], fakeCloud)

	// The next start uses the same file.
	again, err := NewApp(a.dir, a.host, nil)
	a.noError(err)
	expect(t, again.broken, "")
	configs, _ = remoteConfigs()
	expect(t, configs["Un"]["type"], fakeCloud)

	// Another Windows account can't read it and nothing gets lost.
	a.noError(os.WriteFile(a.keyPath(), []byte("autre"), 0o600))
	before, _ := os.ReadFile(a.configPath())
	again, err = NewApp(a.dir, a.host, nil)
	a.noError(err)
	if again.broken == "" {
		t.Fatal("unreadable configuration was accepted")
	}
	after, _ := os.ReadFile(a.configPath())
	expect(t, bytes.Equal(before, after), true)
	if message := again.Call("list", `{"id":"Un:"}`); !strings.Contains(message, "error") {
		t.Fatal("used without configuration")
	}
	a.noError(again.reset())
	backups, _ := filepath.Glob(a.dir + "/*.ancien-*")
	expect(t, len(backups), 2)
	again.Stop()
}

func TestSearch(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	a.write(a.pc+"/Documents/Été 2026/plage.jpg", "")
	a.write(filepath.Join(a.clouds, "Un")+"/Vacances d'été/x.txt", "")
	a.mustCall("search.start", params{"places": []string{a.pc + "/Documents", "Un:"}})
	var found []any
	a.wait("search", func() bool {
		result := a.mustCall("search.find", params{"query": "ete"}).(map[string]any)
		found = result["items"].([]any)
		return result["loading"] == false
	})
	expect(t, len(found), 2)
}

func TestImages(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	a.write(filepath.Join(a.clouds, "Un")+"/a.png", "image")
	a.write(a.pc+"/a.html", "<script>")
	get := func(url string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil))
		return w
	}
	response := get("/image?id=Un:a.png")
	expect(t, response.Body.String(), "image")
	expect(t, response.Header().Get("Content-Type"), "image/png")
	// Nothing except images, otherwise a file could run in the window.
	expect(t, get("/image?id="+a.pc+"/a.html").Code, 404)
	expect(t, get("/image?id=Un:absent.png").Code, 404)
	expect(t, get("/thumbnail?id=Un:a.png").Code, 404)

	// The interface itself.
	expect(t, get("/").Header().Get("Content-Type"), "text/html; charset=utf-8")
	expect(t, get("/main.js").Code, 200)
	expect(t, get("/../app.go").Code, 404)
	expect(t, get("/absent.js").Code, 404)
}

// Folders without a path, like the ones that are chosen on a phone.
func TestDocuments(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("only for Android")
	}
	a := newTestAppFor(t, platformAndroid, map[string]string{"Un": fakeCloud})
	one := filepath.Join(a.clouds, "Un")
	real := a.pc + "/reel"
	a.write(real+"/doc/a.txt", "a")
	folder := a.host.Docs.Add(real)

	// Every combination of places.
	a.write(one+"/b.txt", "b")
	a.write(a.pc+"/c.txt", "c")
	expect(t, a.transfer(folder, true, keepBoth, "Un:b.txt").Failures, none)
	expect(t, a.transfer(folder, true, keepBoth, a.pc+"/c.txt").Failures, none)
	expect(t, tree(t, real), "b.txt=b c.txt=c doc/a.txt=a")
	expect(t, a.transfer("Un:", true, keepBoth, folder+"/doc").Failures, none)
	expect(t, tree(t, one), "doc/a.txt=a")
	expect(t, a.transfer(a.pc, false, keepBoth, folder+"/b.txt").Failures, none)
	expect(t, a.transfer(folder+"/doc", false, keepBoth, folder+"/b.txt").Failures[0].Message, string(errNotFound))
	expect(t, a.mustCall("mkdir", params{"id": folder, "name": "doc"}).(map[string]any)["id"], folder+"/doc")
	expect(t, a.transfer(folder+"/doc", true, keepBoth, folder+"/b.txt").Failures, none)
	expect(t, tree(t, real), "c.txt=c doc/b.txt=b")

	// Replacing keeps the old file until the new one is complete.
	a.write(one+"/c.txt", "neuf")
	real2 := func() string { return tree(t, real) }
	expect(t, a.transfer(folder, false, replace, "Un:c.txt").Failures, none)
	expect(t, real2(), "c.txt=neuf doc/b.txt=b")
	a.write(one+"/c.txt", "encore")
	a.host.Docs.Failures = []string{"rename to c.txt"}
	expect(t, len(a.transfer(folder, false, replace, "Un:c.txt").Failures), 1)
	expect(t, real2(), "c.txt=neuf doc/b.txt=b")
	expect(t, a.transfer(folder, false, skip, "Un:c.txt").Skipped, 1)

	// The same file can be reachable in two ways.
	expect(t, a.transfer(folder, true, replace, real+"/c.txt").Failures[0].Message, string(errSameFile))
	expect(t, real2(), "c.txt=neuf doc/b.txt=b")

	a.mustCall("rename", params{"id": folder + "/c.txt", "name": "d.txt"})
	if _, message := a.call("rename", params{"id": folder + "/d.txt", "name": "DOC"}); message != string(errExists) {
		t.Fatal(message)
	}
	expect(t, a.mustCall("text", params{"id": folder + "/d.txt"}), params{"text": "neuf"})
	expect(t, a.mustCall("delete", params{"ids": []string{folder + "/d.txt"}}).(map[string]any)["failures"], []string{})
	expect(t, real2(), "doc/b.txt=b")

	// Files that were picked.
	a.host.Next = func() []string { return []string{a.pc + "/b.txt"} }
	picked := a.mustCall("pick", params{}).([]any)[0].(string)
	expect(t, a.transfer("Un:", false, keepBoth, picked).Failures, none)
	expect(t, tree(t, one), "b.txt=b c.txt=encore doc/a.txt=a")
}

// Nothing can delete, rename, or move a place, not even as a part of a folder.
func TestPlacesAreProtected(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	a.write(a.pc+"/Documents/a.txt", "a")
	a.write(a.pc+"/Autre/a.txt", "a")

	// Only ask, because nothing outside of the test folder may be used here.
	for _, id := range []string{"/", "C:/", filepath.ToSlash(filepath.Dir(a.pc)), a.pc, "Un:"} {
		if a.checkNotPlace(id) == nil {
			t.Fatal("not protected: " + id)
		}
	}
	for _, id := range []string{a.pc + "/documents", a.pc + "/Documents"} {
		if failures := a.mustCall("delete", params{"ids": []string{id}}).(map[string]any)["failures"].([]any); len(failures) != 1 {
			t.Fatal("deleted " + id)
		}
		if _, message := a.call("rename", params{"id": id, "name": "x"}); message == "" {
			t.Fatal("renamed " + id)
		}
		if _, message := a.call("transfer", params{"sources": []string{id}, "target": "Un:", "move": true, "conflict": "both"}); message == "" {
			t.Fatal("moved " + id)
		}
	}
	expect(t, tree(t, a.pc), "Autre/a.txt=a Documents/a.txt=a")
	expect(t, a.mustCall("delete", params{"ids": []string{a.pc + "/Autre"}}).(map[string]any)["failures"], []string{})
	expect(t, tree(t, a.pc), "Documents/a.txt=a")
}

// Android has already loaded the configuration and decides when to work.
func TestAttached(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("only for Android")
	}
	prepared := newTestApp(t, map[string]string{"Un": fakeCloud, "Safe": fakeSafe})
	key, err := os.ReadFile(prepared.keyPath())
	prepared.noError(err)

	a := prepared
	a.host = fakehost.New(a.pc, platformAndroid)
	a.host.Password = string(key[4:])
	a.App, err = NewApp(filepath.Join(filepath.Dir(prepared.dir), "autre"), a.host, a.host.Docs)
	a.noError(err)
	a.Start()
	expect(t, a.broken, "")
	expect(t, a.configPath(), prepared.configPath())

	// Nothing to do without the folder.
	a.CheckCommon()
	expect(t, len(a.host.Wanted), 0)
	step := a.mustCall("setup.common", params{"cloud": "Un"}).(map[string]any)
	password, password2 := step["password"].(string), step["password2"].(string)
	a.mustCall("setup.create", params{"password": password[len(password)-4:], "password2": password2[len(password2)-4:]})
	expect(t, len(a.host.Wanted), 1)
	<-a.host.Wanted

	expect(t, a.SyncCommon("wifi"), false)
	status, _ := a.common.status()
	expect(t, []any{status.Waiting, status.Dirty}, []any{"wifi", true})
	a.host.Uploading["Commun-Un"] = true
	expect(t, a.SyncCommon(""), false)
	delete(a.host.Uploading, "Commun-Un")
	expect(t, a.SyncCommon(""), true)
	status, _ = a.common.status()
	expect(t, []any{status.Waiting, status.Dirty}, []any{"", false})
	a.CheckCommon()
	expect(t, len(a.host.Wanted), 0)

	// Transfers are announced, so that Android doesn't stop them.
	a.write(a.pc+"/a.txt", "a")
	a.mustCall("transfer", params{"sources": []string{a.pc + "/a.txt"}, "target": status.Files, "conflict": "both"})
	a.wait("transfer", func() bool { return a.host.IsWorking("transfer") == 0 })
	<-a.host.Wanted
	expect(t, a.SyncCommon(""), true)
	safe := filepath.Join(a.clouds, "Safe", commonFolder, commonFiles)
	expect(t, tree(t, safe), "a.txt=a")

	// A deleted file must not come back because the times are unknown.
	times := a.CommonTimes()
	expect(t, a.mustCall("delete", params{"ids": []string{status.Files + "/a.txt"}}).(map[string]any)["failures"], []string{})
	a.state.change(func(s *stateData) { s.Common.Success = map[string]int64{} })
	a.noError(a.SetCommonTimes(times))
	expect(t, a.SyncCommon(""), true)
	expect(t, tree(t, safe), "")

	// Other apps open the files directly. Uploads must have ended.
	a.mustCall("open", params{"id": status.Files + "/x.txt"})
	expect(t, <-a.host.Started, status.Files+"/x.txt")
	a.host.Uploading["Un"] = true
	if _, message := a.call("connection.delete", params{"name": "Un"}); message != string(errUploading) {
		t.Fatal(message)
	}

	// The configuration can be exported and imported there too.
	export := a.pc + "/mesdrives.conf"
	a.host.Target = func() string { return export }
	a.host.Next = func() []string { return []string{export} }
	expect(t, a.mustCall("export", params{"password": "un mot de passe"}), true)
	expect(t, a.mustCall("import.pick", params{}), "mesdrives.conf")
	a.mustCall("import", params{"password": "un mot de passe"})
	left, _ := filepath.Glob(a.dir + "/*port-*")
	expect(t, len(left), 0)
}

func TestPhotos(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	// Red on the left and blue on the right.
	picture := image.NewRGBA(image.Rect(0, 0, 1200, 800))
	for y := range 800 {
		for x := range 1200 {
			c := color.RGBA{255, 0, 0, 255}
			if x >= 600 {
				c = color.RGBA{0, 0, 255, 255}
			}
			picture.Set(x, y, c)
		}
	}
	var data bytes.Buffer
	a.noError(jpeg.Encode(&data, picture, nil))
	withOrientation := func(value byte) string {
		exif := append([]byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00"), value, 0, 0, 0, 0, 0, 0, 0)
		header := append([]byte{0xff, 0xd8, 0xff, 0xe1, 0, byte(len(exif) + 2)}, exif...)
		return string(header) + string(data.Bytes()[2:])
	}

	for value, want := range []string{"", "RBRB", "BRBR", "BRBR", "RBRB", "RRBB", "RRBB", "BBRR", "BBRR"} {
		if value == 0 {
			continue
		}
		name := fmt.Sprintf("photo %d.JPG", value)
		a.write(a.clouds+"/Un/"+name, withOrientation(byte(value)))
		resource, err := a.Load("/photo", "Un:"+name)
		a.noError(err)
		expect(t, resource.Type, "image/jpeg")
		small, _, err := image.Decode(bytes.NewReader(resource.Data))
		a.noError(err)
		w, h := small.Bounds().Dx(), small.Bounds().Dy()
		expect(t, min(w, h), photoSize)
		expect(t, max(w, h), photoSize*3/2)
		// The corners from the left to the right, starting at the top.
		got := ""
		for _, at := range []image.Point{{9, 9}, {w - 9, 9}, {9, h - 9}, {w - 9, h - 9}} {
			if r, _, b, _ := small.At(at.X, at.Y).RGBA(); r > 0xc000 && b < 0x4000 {
				got += "R"
			} else if b > 0xc000 && r < 0x4000 {
				got += "B"
			}
		}
		expect(t, got, want)
	}

	// Broken files must not do any harm.
	valid := withOrientation(6)
	for size := range 60 {
		orientation([]byte(valid[:size]))
		shrinkImage([]byte(valid[:size]), photoSize)
	}
	a.write(a.clouds+"/Un/faux.png", "x")
	if _, err := a.Load("/photo", "Un:faux.png"); err == nil {
		t.Fatal("not an image")
	}

	a.write(a.pc+"/sous/récente.png", "x")
	a.write(a.pc+"/texte.txt", "x")
	later := time.Now().Add(time.Hour)
	a.noError(os.Chtimes(a.pc+"/sous/récente.png", later, later))
	a.mustCall("search.start", params{"places": []string{"Un:", a.pc}})
	var result map[string]any
	a.wait("photos", func() bool {
		result = a.mustCall("search.photos", params{"types": []string{"jpg", "png"}}).(map[string]any)
		return !result["loading"].(bool)
	})
	expect(t, result["total"], 10.0)
	first := result["items"].([]any)[0].(map[string]any)
	expect(t, first["id"], a.pc+"/sous/récente.png")
	expect(t, first["parent"], a.pc+"/sous")
	expect(t, first["place"], a.pc)
}
