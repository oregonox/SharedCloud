// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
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
	a.start()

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
	expect(t, a.mustCall("delete", params{"ids": []string{files + "/a.txt"}}), []string{})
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
	a.stop()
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
	expect(t, (<-a.events)[1].(params)["conflict"], true)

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
	a.pickSave = func(string, string) (string, error) { return export, nil }
	a.pickFiles = func(string) ([]string, error) { return []string{export}, nil }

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
	again, err := newApp(a.dir)
	a.noError(err)
	expect(t, again.broken, "")
	configs, _ = remoteConfigs()
	expect(t, configs["Un"]["type"], fakeCloud)

	// Another Windows account can't read it and nothing gets lost.
	a.noError(os.WriteFile(a.keyPath(), []byte("autre"), 0o600))
	before, _ := os.ReadFile(a.configPath())
	again, err = newApp(a.dir)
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
	again.stop()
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
	expect(t, get("/image?id=Un:absent.png").Code, 500)
}
