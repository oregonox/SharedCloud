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

func TestOffline(t *testing.T) {
	a := newTestAppFor(t, "android", map[string]string{"Cloud": fakeCloud})
	cloud := a.clouds + "/Cloud/"
	a.write(cloud+"Voyage/billet secret.txt", "billet numéro 42")
	a.write(cloud+"Voyage/Cartes/plan.txt", "plan")
	a.write(cloud+"seul.txt", "seul")
	a.write(cloud+"autre.txt", "autre")
	mark := func(add bool, items ...favorite) map[string]any {
		return a.mustCall("offline.set", params{"items": items, "add": add}).(map[string]any)
	}
	trip, single := favorite{"Cloud:Voyage", true}, favorite{"Cloud:seul.txt", false}
	text := func(id string) string {
		t.Helper()
		result, message := a.call("text", params{"id": id})
		if message != "" {
			return "error"
		}
		return result.(map[string]any)["text"].(string)
	}
	names := func(dir string) string {
		t.Helper()
		var names []string
		for _, item := range a.mustCall("offline.list", params{"id": dir}).([]any) {
			names = append(names, item.(map[string]any)["name"].(string))
		}
		if len(names) == 2 && names[0] > names[1] {
			names[0], names[1] = names[1], names[0]
		}
		return strings.Join(names, " ")
	}
	// The cloud doesn't answer anymore.
	disconnect := func(off bool) {
		t.Helper()
		from, to := a.clouds+"/Cloud", a.clouds+"/Weg"
		if !off {
			from, to = to, from
		}
		a.noError(os.Rename(from, to))
		if off {
			a.offline.lost["Cloud"] = time.Now().Add(time.Hour)
		} else {
			clear(a.offline.lost)
		}
		clear(a.offline.same)
	}

	if freeSpace(a.pc) <= 0 {
		t.Fatal("unknown space")
	}
	_, message := a.call("offline.set", params{"items": []favorite{{"Cloud:", true}}, "add": true})
	expect(t, message, string(errName))
	a.host.SetMetered(true)
	mark(true, favorite{"Cloud:Voyage/Cartes", true}, trip, single)
	expect(t, a.host.Background, `{"files":true,"metered":false,"photos":false}`)
	expect(t, a.RunBackground(), false)
	expect(t, a.offline.status.Waiting, "wifi")
	expect(t, names("Cloud:Voyage"), "")
	a.host.SetMetered(false)
	expect(t, a.RunBackground(), true)
	expect(t, a.host.IsWorking("offline"), 0)

	status, err := a.offline.getStatus()
	a.noError(err)
	expect(t, len(status.Items), 2)
	expect(t, []any{status.Items[0].ID, status.Items[0].Files, status.Items[0].Stored, status.Items[0].Ready}, []any{"Cloud:Voyage", 2, 21, true})
	expect(t, status.Items[1].Size, 4)
	// Nothing on the device shows what it is.
	a.noError(filepath.Walk(a.offline.dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if strings.Contains(string(data), "billet") || strings.Contains(path, "billet") || strings.Contains(path, "liste") {
			t.Fatal("not encrypted: " + path)
		}
		return err
	}))

	// Without a connection.
	disconnect(true)
	expect(t, names("Cloud:Voyage"), "Cartes billet secret.txt")
	expect(t, names("Cloud:Voyage/Cartes"), "plan.txt")
	expect(t, names("Cloud:"), "Voyage seul.txt")
	expect(t, text("Cloud:Voyage/billet secret.txt"), "billet numéro 42")
	expect(t, text("Cloud:autre.txt"), "error")
	expect(t, a.NeedsCopy("Cloud:seul.txt"), true)
	expect(t, a.NeedsCopy("Cloud:autre.txt"), false)
	expect(t, a.mustCall("open", params{"id": "Cloud:seul.txt"}), params{"offline": true})
	copy := filepath.Join(a.pc, "copie.txt")
	a.noError(a.Download("Cloud:seul.txt", copy))
	data, err := os.ReadFile(copy)
	a.noError(err)
	expect(t, string(data), "seul")
	// A cloud that doesn't answer must never delete the copies.
	expect(t, a.RunBackground(), false)
	expect(t, names("Cloud:Voyage"), "Cartes billet secret.txt")
	disconnect(false)

	// It was reachable a moment ago.
	a.offline.same["Cloud:seul.txt"] = time.Now()
	a.offline.lost["Cloud"] = time.Time{}
	expect(t, a.offline.check("Cloud:seul.txt", false), copySame)
	expect(t, a.NeedsCopy("Cloud:seul.txt"), false)
	a.offline.lost["Cloud"] = time.Now()
	expect(t, a.NeedsCopy("Cloud:seul.txt"), true)
	clear(a.offline.lost)

	// Changes in the cloud win, also before they are downloaded.
	expect(t, a.NeedsCopy("Cloud:seul.txt"), false)
	a.write(cloud+"seul.txt", "autre version")
	clear(a.offline.same)
	expect(t, text("Cloud:seul.txt"), "autre version")
	a.noError(os.Remove(cloud + "Voyage/Cartes/plan.txt"))
	a.write(cloud+"Voyage/hotel.txt", "hotel")
	expect(t, a.RunBackground(), true)
	disconnect(true)
	expect(t, text("Cloud:seul.txt"), "autre version")
	expect(t, names("Cloud:Voyage/Cartes"), "")
	expect(t, text("Cloud:Voyage/hotel.txt"), "hotel")
	disconnect(false)

	// After starting the app again.
	a.offline = newOffline(a.App)
	disconnect(true)
	expect(t, text("Cloud:Voyage/hotel.txt"), "hotel")
	disconnect(false)

	// The copies follow the user without downloading them again.
	a.mustCall("rename", params{"id": "Cloud:Voyage", "name": "Vacances"})
	a.mustCall("connection.rename", params{"from": "Cloud", "to": "Nuage"})
	a.offline.lost["Nuage"] = time.Now().Add(time.Hour)
	expect(t, text("Nuage:Vacances/hotel.txt"), "hotel")
	expect(t, a.state.get().Offline, []favorite{{"Nuage:Vacances", true}, {"Nuage:seul.txt", false}})
	clear(a.offline.lost)

	// A file that was deleted elsewhere is kept.
	a.noError(os.Remove(cloud + "seul.txt"))
	expect(t, a.RunBackground(), false)
	expect(t, a.offline.status.Failures[0].Message, "Ce fichier n'est plus dans le cloud. Sa copie est conservée.")
	expect(t, a.offline.files["Nuage:seul.txt"].Stored, 13)
	copies := func() int {
		entries, _ := os.ReadDir(a.offline.dir)
		return len(entries)
	}
	expect(t, copies(), 4)
	mark(false, favorite{"Nuage:seul.txt", false})
	expect(t, copies(), 3)
	expect(t, a.RunBackground(), true)

	a.mustCall("connection.delete", params{"name": "Nuage"})
	expect(t, a.state.get().Offline, []favorite{})
	expect(t, exists(a.offline.dir), false)
	expect(t, a.host.Background, `{"files":false,"metered":false,"photos":false}`)
}

func TestOfflineOnWindows(t *testing.T) {
	a := newTestApp(t, map[string]string{"Cloud": fakeCloud})
	a.write(a.clouds+"/Cloud/a.txt", "a")
	a.mustCall("offline.set", params{"items": []favorite{{"Cloud:a.txt", false}}, "add": true})
	expect(t, a.RunBackground(), true)
	a.offline.lost["Cloud"] = time.Now().Add(time.Hour)
	expect(t, a.mustCall("open", params{"id": "Cloud:a.txt"}), params{"offline": true, "readOnly": true})
	path := <-a.host.Started
	data, err := os.ReadFile(path)
	a.noError(err)
	expect(t, string(data), "a")
	clear(a.offline.lost)
	expect(t, a.mustCall("open", params{"id": "Cloud:a.txt"}), params{"offline": false, "readOnly": false})
	if exists(path) {
		t.Fatal("still there")
	}
}

func TestOfflinePDF(t *testing.T) {
	a := newTestAppFor(t, "android", map[string]string{"Cloud": fakeCloud})
	cloud := a.clouds + "/Cloud"
	a.write(cloud+"/a.pdf", string(numberedPDF(t, 200, 300)))
	a.mustCall("offline.set", params{"items": []favorite{{"Cloud:a.pdf", false}}, "add": true})
	expect(t, a.RunBackground(), true)

	a.noError(os.Rename(cloud, a.clouds+"/Weg"))
	forget("Cloud:")
	a.offline.lost["Cloud"] = time.Now().Add(time.Hour)
	doc := a.mustCall("pdf.open", params{"ids": []string{"Cloud:a.pdf"}}).(map[string]any)["doc"]
	a.noError(os.Rename(a.clouds+"/Weg", cloud))
	clear(a.offline.lost)
	forget("Cloud:")

	// The connection is back, but the cloud may have a newer file.
	input := params{"doc": doc, "replace": true, "pages": []params{{"file": 0, "page": 1, "turn": 0}}}
	original, err := os.Stat(cloud + "/a.pdf")
	a.noError(err)
	a.noError(os.Chtimes(cloud+"/a.pdf", time.Now(), original.ModTime().Add(time.Minute)))
	forget("Cloud:")
	_, message := a.call("pdf.save", input)
	expect(t, message, string(errPDFChanged))
	a.noError(os.Chtimes(cloud+"/a.pdf", time.Now(), original.ModTime()))
	forget("Cloud:")
	a.mustCall("pdf.save", input)
	data, err := os.ReadFile(cloud + "/a.pdf")
	a.noError(err)
	expect(t, describePDF(t, data), "300")
}

func TestReceivedText(t *testing.T) {
	a := newTestAppFor(t, "android", map[string]string{"Cloud": fakeCloud})
	id := a.mustCall("received.text", params{"text": "https://example.org/a?b\nmore"}).(string)
	expect(t, nameOf(id), "https___example.org_a_b.txt")
	expect(t, readText(a, id), "https://example.org/a?b\nmore")
	id = a.mustCall("received.text", params{"name": "..Recette: tarte ", "text": "Pommes"}).(string)
	expect(t, nameOf(id), "Recette_ tarte.txt")
	expect(t, a.transfer("Cloud:", false, keepBoth, id).Files, 1)
	expect(t, tree(t, a.clouds), "Cloud/Recette_ tarte.txt=Pommes")
	_, message := a.call("received.text", params{"text": " "})
	expect(t, message, string(errNotFound))
}

func readText(a *testApp, id string) string {
	return a.mustCall("text", params{"id": id}).(map[string]any)["text"].(string)
}
