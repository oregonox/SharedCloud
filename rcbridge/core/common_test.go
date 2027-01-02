// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (a *testApp) commonStatus(name string) commonStatus {
	a.t.Helper()
	all, err := a.common.status()
	a.noError(err)
	for _, status := range all {
		if status.Name == name || name == "" && status.ID == "" {
			return status
		}
	}
	return commonStatus{}
}

func (a *testApp) createCommon(settings params) (string, [2]string) {
	a.t.Helper()
	step := a.mustCall("setup.common", settings).(map[string]any)
	password, password2 := step["password"].(string), step["password2"].(string)
	a.mustCall("setup.create", params{"password": password[len(password)-4:], "password2": password2[len(password2)-4:]})
	return a.commonStatus(settings["name"].(string)).ID, [2]string{password, password2}
}

func (a *testApp) exists(path string) bool {
	_, err := os.Stat(filepath.Join(a.clouds, path))
	return err == nil
}

func (a *testApp) commonClouds(name string) string {
	var clouds []string
	for _, cloud := range a.commonStatus(name).Clouds {
		clouds = append(clouds, cloud.Name)
	}
	return strings.Join(clouds, " ")
}

func (a *testApp) put(target string, name string) {
	a.t.Helper()
	a.write(a.pc+"/"+name, name)
	expect(a.t, a.transfer(target, false, keepBoth, a.pc+"/"+name).Failures, none)
}

func TestCloudRule(t *testing.T) {
	for value, clouds := range map[string]string{
		"": "a b", "only:": "", "only:a": "a", "only:a,b": "a b", "except:a": "b", "except:a,b": "",
	} {
		rule := parseRule(value)
		expect(t, rule.String(), value)
		var allowed []string
		for _, cloud := range []string{"a", "b"} {
			if rule.allows(cloud) {
				allowed = append(allowed, cloud)
			}
		}
		expect(t, strings.Join(allowed, " "), clouds)
	}
	expect(t, parseRule("only:a,b").renamed("a", "c").String(), "only:c,b")

	expect(t, groupName("MesDrives"), "Commun")
	expect(t, groupName("MesDrives - Photos"), "Photos")
	for _, folder := range []string{"", "Photos", "MesDrives (ancien)", "MesDrives - ", "MesDrives - a/b", "MesDrives - x (ancien)"} {
		expect(t, groupName(folder), "")
	}
}

func TestSeveralCommonFolders(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud, "Deux": fakeCloud, "Safe": fakeSafe})
	_, first := a.createCommon(params{"name": "Commun", "cloud": "Un"})
	id, second := a.createCommon(params{"name": "Photos", "cloud": "Safe", "clouds": []string{"Deux"}})
	expect(t, id != "", true)
	expect(t, first != second, true)
	if _, message := a.call("setup.common", params{"name": "photos", "cloud": "Un"}); !strings.Contains(message, "déjà") {
		t.Fatal("wrong message: " + message)
	}
	for _, name := range []string{"a/b", "a:b", " a", "a."} {
		if _, message := a.call("setup.common", params{"name": name, "cloud": "Un"}); message != string(errName) {
			t.Fatal("wrong message: " + message)
		}
	}
	expect(t, a.commonClouds(""), "Un Deux Safe")
	expect(t, a.commonClouds("Photos"), "Safe Deux")
	expect(t, a.commonStatus("Photos").Others, []string{"Un"})
	expect(t, a.commonStatus("Photos").Later, false)

	a.put(a.commonStatus("").Files, "a.txt")
	a.put(a.commonStatus("Photos").Files, "b.txt")
	expect(t, a.common.run(), true)
	expect(t, tree(t, a.clouds+"/Safe"), "MesDrives - Photos/Fichiers/b.txt=b.txt MesDrives/Fichiers/a.txt=a.txt")
	expect(t, readAll(t, "Commun-Deux:Fichiers"), "a.txt")
	expect(t, readAll(t, "Photos-Deux:Fichiers"), "b.txt")
	expect(t, a.exists("Un/MesDrives - Photos"), false)

	// Only what the user can open is shown, and everything can be checked.
	h, err := a.home()
	a.noError(err)
	expect(t, len(h.Places) > 0, true)
	for _, place := range h.Places {
		expect(t, strings.HasPrefix(place.Name, "Photos-") || strings.HasPrefix(place.Name, "Commun-"), false)
	}
	check := func(name string, keys [2]string) any {
		return a.mustCall("vault.check", params{"name": name, "password": keys[0], "password2": keys[1]}).(map[string]any)["first"]
	}
	expect(t, check("", first), true)
	expect(t, check(id, second), true)
	expect(t, check(id, first), false)

	// New clouds only get the folders that want them.
	a.connect("Trois", fakeSafe)
	expect(t, a.common.run(), true)
	expect(t, tree(t, a.clouds+"/Trois"), "MesDrives/Fichiers/a.txt=a.txt")

	// A new name must not change what is used.
	a.mustCall("connection.rename", params{"from": "Deux", "to": "Second"})
	expect(t, a.commonClouds("Photos"), "Safe Second")
	for _, cloud := range a.commonStatus("Photos").Clouds {
		expect(t, cloud.LastSuccess != 0, true)
	}
	expect(t, a.common.run(), true)
	expect(t, a.commonClouds("Photos"), "Safe Second")

	// Another device finds both of them.
	choices, err := commonChoices()
	a.noError(err)
	for _, choice := range choices {
		expect(t, len(choice.Found), map[string]int{"Un": 1, "Second": 2, "Safe": 2, "Trois": 1}[choice.Cloud])
	}

	// Forgetting one of them keeps the other one and all files.
	before := tree(t, a.clouds)
	a.mustCall("common.remove", params{"id": id})
	expect(t, a.commonStatus("Photos").Name, "")
	expect(t, tree(t, a.clouds), before)
	expect(t, a.commonClouds(""), "Un Safe Second Trois")
	a.mustCall("setup.common", params{"name": "Photos", "cloud": "Safe", "clouds": []string{"Safe", "Second"}})
	a.mustCall("setup.open", params{"password": second[0], "password2": second[1]})
	expect(t, readAll(t, a.commonStatus("Photos").Files), "b.txt")
	expect(t, a.common.run(), true)
}

func TestCommonClouds(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud, "Deux": fakeCloud, "Safe": fakeSafe})
	a.createCommon(params{"name": "Commun", "cloud": "Un", "clouds": []string{"Deux", "Safe"}, "later": true})
	expect(t, a.commonStatus("").Later, true)
	a.put(a.commonStatus("").Files, "a.txt")
	a.write(a.clouds+"/Safe/MesDrives/à moi.txt", "x")

	// Another device may have saved something there.
	a.write(a.clouds+"/Safe/MesDrives/Fichiers/b.txt", "b")
	if _, message := a.call("common.clouds", params{"id": "", "clouds": []string{"Deux"}, "purge": true}); message != "" {
		t.Fatal(message)
	}
	expect(t, a.exists("Safe/MesDrives/Fichiers/b.txt"), true)
	a.mustCall("common.clouds", params{"id": "", "clouds": []string{"Deux", "Safe"}, "later": true})
	expect(t, a.common.run(), true)
	expect(t, readAll(t, a.commonStatus("").Files), "a.txt b.txt")

	// A copy that was never compared may contain something that's only there.
	a.noError(a.SetCommonTimes("{}"))
	if _, message := a.call("common.clouds", params{"id": "", "clouds": []string{"Deux"}, "purge": true}); !strings.Contains(message, "pas encore") {
		t.Fatal("wrong message: " + message)
	}
	expect(t, a.commonClouds(""), "Un Deux Safe")
	expect(t, a.common.run(), true)

	// Keep the copy.
	a.mustCall("common.clouds", params{"id": "", "clouds": []string{"Safe"}, "later": true})
	expect(t, a.commonClouds(""), "Un Safe")
	expect(t, a.commonStatus("").Others, []string{"Deux"})
	kept := tree(t, a.clouds+"/Deux")
	a.put(a.commonStatus("").Files, "c.txt")
	expect(t, a.common.run(), true)
	expect(t, tree(t, a.clouds+"/Deux"), kept)
	expect(t, a.exists("Safe/MesDrives/Fichiers/c.txt"), true)

	// Delete the copy, but nothing else.
	a.mustCall("common.clouds", params{"id": "", "clouds": []string{}, "purge": true})
	expect(t, a.commonClouds(""), "Un")
	expect(t, tree(t, a.clouds+"/Safe"), "MesDrives/à moi.txt=x")
	expect(t, a.common.run(), true)
	expect(t, a.exists("Safe/MesDrives/Fichiers"), false)

	// A cloud that doesn't respond.
	a.mustCall("common.clouds", params{"id": "", "clouds": []string{"Safe"}})
	expect(t, a.common.run(), true)
	a.noError(os.Rename(a.clouds+"/Safe", a.clouds+"/panne"))
	if _, message := a.call("common.clouds", params{"id": "", "clouds": []string{}, "purge": true}); !strings.Contains(message, "Safe") {
		t.Fatal("wrong message: " + message)
	}
	status := a.commonStatus("")
	expect(t, status.Clouds[1].Leaving, true)
	expect(t, status.Clouds[1].Error != "", true)
	a.noError(os.Rename(a.clouds+"/panne", a.clouds+"/Safe"))
	expect(t, a.common.run(), true)
	a.mustCall("common.clouds", params{"id": "", "clouds": []string{}, "purge": true})
	expect(t, a.commonClouds(""), "Un")
	expect(t, a.exists("Safe/MesDrives/Fichiers"), false)
}

func TestDeleteCommon(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud, "Deux": fakeCloud, "Safe": fakeSafe})
	for _, cloud := range []string{"Un", "Deux", "Safe"} {
		a.write(a.clouds+"/"+cloud+"/à moi.txt", "x")
	}
	a.createCommon(params{"name": "Commun", "cloud": "Un"})
	id, _ := a.createCommon(params{"name": "Photos", "cloud": "Un"})
	a.put(a.commonStatus("").Files, "a.txt")
	files := a.commonStatus("Photos").Files
	a.put(files, "b.txt")
	expect(t, a.common.run(), true)
	// So that there is something in the trash, too.
	a.mustCall("delete", params{"ids": []string{files + "/b.txt"}})
	a.put(files, "c.txt")
	expect(t, a.common.run(), true)
	expect(t, a.exists("Safe/MesDrives - Photos/Corbeille/"+time.Now().Format(time.DateOnly)+"/b.txt"), true)
	a.write(a.clouds+"/Safe/MesDrives - Photos/autre.txt", "y")
	a.state.change(func(s *stateData) { s.Favorites = []favorite{{ID: files + "/c.txt"}} })

	// The original is kept until everything else is gone.
	a.noError(os.Rename(a.clouds+"/Deux", a.clouds+"/panne"))
	result := a.mustCall("common.delete", params{"id": id}).(map[string]any)
	expect(t, len(result["failures"].([]any)), 1)
	expect(t, result["kept"], []string{"Safe"})
	expect(t, a.exists("Un/MesDrives - Photos"), true)
	expect(t, tree(t, a.clouds+"/Safe"), "MesDrives - Photos/autre.txt=y MesDrives/Fichiers/a.txt=a.txt à moi.txt=x")
	status := a.commonStatus("Photos")
	expect(t, status.Deleting, true)
	expect(t, status.Files, "")
	expect(t, a.commonClouds("Photos"), "Un Deux")

	expect(t, len(a.state.get().Favorites), 0)

	// It must not come back.
	a.noError(os.Rename(a.clouds+"/panne", a.clouds+"/Deux"))
	expect(t, a.common.run(), true)
	expect(t, a.exists("Safe/MesDrives - Photos/Fichiers"), false)
	if _, message := a.call("common.clouds", params{"id": id, "clouds": []string{"Safe"}}); message == "" {
		t.Fatal("it is being deleted")
	}

	result = a.mustCall("common.delete", params{"id": id}).(map[string]any)
	expect(t, result["failures"], []string{})
	expect(t, a.commonStatus("Photos").Name, "")
	for _, cloud := range []string{"Un", "Deux"} {
		expect(t, a.exists(cloud+"/MesDrives - Photos"), false)
		expect(t, a.exists(cloud+"/à moi.txt"), true)
	}
	expect(t, readAll(t, "Commun-Deux:Fichiers"), "a.txt")
	for key := range a.state.get().Common.Success {
		expect(t, strings.Contains(key, "/"), false)
	}
	configs, err := remoteConfigs()
	a.noError(err)
	for remote := range configs {
		expect(t, strings.HasPrefix(remote, "Photos-"), false)
	}

	// The same name can be used again, with other passwords.
	a.createCommon(params{"name": "Photos", "cloud": "Deux", "clouds": []string{"Un"}})
	expect(t, a.common.run(), true)
	expect(t, a.commonStatus("Photos").Dirty, false)

	// Without the original, nobody knows which files are the right ones.
	a.mustCall("connection.delete", params{"name": "Deux"})
	if _, message := a.call("common.delete", params{"id": a.commonStatus("Photos").ID}); message != string(errNoOriginal) {
		t.Fatal("wrong message: " + message)
	}
	if _, message := a.call("common.delete", params{"id": "autre"}); message != string(errNotFound) {
		t.Fatal("wrong message: " + message)
	}
}

func TestPhotoFolders(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	a.write(a.clouds+"/Un/Vacances/2026/a.jpg", "x")
	a.write(a.clouds+"/Un/Autre/b.jpg", "x")
	a.mustCall("prefs", params{"photoFolders": []string{a.pc + "/Photos"}, "photoHidden": []string{"Un:Vacances/2026", "Un:Autre"}})
	hidden := func() any { return a.state.get().Prefs["photoHidden"] }
	a.mustCall("rename", params{"id": "Un:Vacances", "name": "Voyages"})
	expect(t, hidden(), []string{"Un:Voyages/2026", "Un:Autre"})
	a.mustCall("connection.rename", params{"from": "Un", "to": "Deux"})
	expect(t, hidden(), []string{"Deux:Voyages/2026", "Deux:Autre"})
	a.mustCall("delete", params{"ids": []string{"Deux:Voyages"}})
	expect(t, hidden(), []string{"Deux:Autre"})
	expect(t, a.state.get().Prefs["photoFolders"], []string{a.pc + "/Photos"})
}
