// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"archive/zip"
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// Names and contents, one after the other.
func (a *testApp) zip(path string, files ...string) {
	a.t.Helper()
	var output bytes.Buffer
	w := zip.NewWriter(&output)
	for i := 0; i < len(files); i += 2 {
		header := &zip.FileHeader{Name: files[i], Method: zip.Deflate, Modified: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
		if i%4 == 0 {
			header.Method = zip.Store
		}
		out, err := w.CreateHeader(header)
		a.noError(err)
		_, err = out.Write([]byte(files[i+1]))
		a.noError(err)
	}
	a.noError(w.Close())
	a.write(path, output.String())
}

func details(date string) string {
	day, _ := time.Parse(time.DateOnly, date)
	return fmt.Sprintf(`{"title":"x","photoTakenTime":{"timestamp":"%d","formatted":"x"}}`, day.Add(12*time.Hour).Unix())
}

const googlePhotos = "Takeout/Google Photos/"

func TestTakeout(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	year := googlePhotos + "Photos de 2023/"
	long := strings.Repeat("a", 47) + ".jpg"
	source := a.pc + "/Téléchargements"
	a.zip(source+"/takeout-20270101T000000Z-001.zip",
		// The details are in another file.
		year+"IMG_0001.jpg", "one",
		year+"IMG_0001(1).jpg", "another",
		year+"IMG_0001(1).jpg.json", "no date",
		year+"IMG_0002(1).jpg", "numbered",
		year+"IMG_0002.jpg.supplemental-metadata(1).json", details("2023-02-02"),
		year+"IMG_0003-modifié.jpg", "edited",
		year+"IMG_0003.jpg.supplemental-me.json", "{}",
		year+"IMG_0004.MP4", "short video",
		year+"IMG_0004.HEIC", "photo with a video",
		year+"IMG_0004.HEIC.supplemental-metadata.json", details("2023-04-04"),
		year+long, "long",
		year+long[:46]+".json", details("2023-05-05"),
		year+"IMG-20230606-WA0001.jpg", "date in the name",
		year+"sans date.jpg", "no date at all",
		year+"vide.jpg", "",
		googlePhotos+"Corbeille/IMG_0666.jpg", "deleted",
		"Takeout/Drive/IMG_0777.jpg", "not a photo of Google Photos",
		"Takeout/archive_browser.html", "html")
	a.zip(source+"/takeout-20270101T000000Z-003.zip",
		year+"IMG_0001.jpg.supplemental-metadata.json", details("2023-01-01"),
		googlePhotos+"Vacances/IMG_0001.jpg", "one",
		googlePhotos+"Vacances/IMG_0009.jpg", "only in the album",
		googlePhotos+"Vacances/IMG_0009.jpg.json", details("2023-09-09"),
		googlePhotos+"Vacances/métadonnées.json", "{}",
		googlePhotos+"Sans titre(2)/IMG_0001.jpg", "one")
	a.write(source+"/autre.zip", "not a zip file")

	look := a.mustCall("google.look", params{"source": source}).(map[string]any)
	expect(t, []any{look["zips"], look["photos"], look["albums"]}, []any{2, 10, 1})
	expect(t, look["missing"], []string{"takeout-20270101T000000Z-002.zip"})
	expect(t, look["failures"], []any{map[string]any{"message": "Ce fichier est incomplet ou abîmé. Téléchargez-le de nouveau.", "name": "autre.zip"}})
	a.noError(os.Remove(source + "/autre.zip"))

	// The phone has already copied one of them, with a slightly different date.
	target := a.clouds + "/Un/Photos"
	a.write(target+"/2023-09/IMG_0009.jpg", "only in the album")
	_, message := a.call("google.start", params{"source": source, "target": a.pc})
	expect(t, message, "Choisissez un dossier dans un de vos clouds.")
	a.host.SetMetered(true)
	a.mustCall("google.start", params{"source": source, "target": "Un:Photos", "albums": true})
	expect(t, a.RunBackground(), false)
	expect(t, a.google.getStatus().Waiting, "wifi")
	a.host.SetMetered(false)
	expect(t, strings.Contains(a.host.Background, `"files":true`), true)
	expect(t, a.RunBackground(), true)

	expect(t, tree(t, target), strings.Join([]string{
		"2023-01/IMG_0001.jpg=one", "2023-02/IMG_0002.jpg=numbered", "2023-04/IMG_0004.HEIC=photo with a video",
		"2023-04/IMG_0004.MP4=short video", "2023-05/" + long + "=long",
		"2023-06/IMG-20230606-WA0001.jpg=date in the name", "2023-09/IMG_0009.jpg=only in the album",
		"2027-01/IMG_0001.jpg=another", "2027-01/IMG_0003-modifié.jpg=edited", "2027-01/sans date.jpg=no date at all"}, " "))
	status := a.google.getStatus()
	expect(t, []any{status.Active, status.Copied, status.Known, status.Damaged, status.Running, len(status.Failures)},
		[]any{false, 9, 1, 0, false, 0})
	expect(t, a.item("Un:Photos/2023-01/IMG_0001.jpg").Modified, time.Date(2023, 1, 1, 12, 0, 0, 0, time.UTC).UnixMilli())
	expect(t, a.host.IsWorking("import"), 0)
	expect(t, exists(a.google.temp), false)
	expect(t, strings.Contains(a.host.Background, `"files":false`), true)
	albums := a.albums()
	expect(t, len(albums), 1)
	var ids []string
	for _, photo := range albums[0].Items {
		ids = append(ids, photo.ID)
	}
	slices.Sort(ids)
	expect(t, []any{albums[0].Name, ids}, []any{"Vacances", []string{"Un:Photos/2023-01/IMG_0001.jpg", "Un:Photos/2023-09/IMG_0009.jpg"}})

	// Doing it again doesn't change anything.
	before := tree(t, target)
	a.mustCall("google.start", params{"source": source, "target": "Un:Photos", "albums": true})
	expect(t, a.RunBackground(), true)
	expect(t, tree(t, target), before)
	expect(t, []int{a.google.getStatus().Copied, a.google.getStatus().Known}, []int{0, 10})
	expect(t, len(a.albums()), 1)

	// What was deleted comes back under the same name.
	a.noError(os.RemoveAll(target + "/2023-05"))
	a.mustCall("google.start", params{"source": source, "target": "Un:Photos"})
	expect(t, a.RunBackground(), true)
	expect(t, tree(t, target), before)
}

// Names like these are common, and the sizes can be equal too.
func TestTakeoutSimilar(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	source := a.pc + "/zip"
	a.zip(source+"/a.zip",
		googlePhotos+"Photos from 2022/image.jpg", "aaaa",
		googlePhotos+"Photos from 2022/image(1).jpg", "bbbb",
		googlePhotos+"Photos from 2022/image.jpg.json", details("2022-01-01"),
		googlePhotos+"Photos from 2022/image.jpg(1).json", details("2022-01-02"),
		googlePhotos+"Photos from 2022/image(2).jpg", "cccc",
		googlePhotos+"Photos from 2022/image.jpg(2).json", details("2022-01-03"))
	target := a.clouds + "/Un/Photos"
	// Another photo and one that was copied before the app was closed.
	a.write(target+"/2022-01/image.jpg", "dddd")
	a.write(target+"/2022-01/image (1).jpg", "bbbb")
	a.mustCall("google.start", params{"source": source, "target": "Un:Photos"})
	expect(t, a.RunBackground(), true)
	expect(t, tree(t, target), "2022-01/image (1).jpg=bbbb 2022-01/image (2).jpg=aaaa 2022-01/image (3).jpg=cccc 2022-01/image.jpg=dddd")
	expect(t, len(a.albums()), 0)
}

func TestTakeoutInCloud(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud, "Deux": fakeCloud})
	// Larger than what is read at once.
	large := make([]byte, 5<<20)
	source := rand.NewChaCha8([32]byte{})
	source.Read(large)
	year := googlePhotos + "Photos from 2021/"
	a.zip(a.clouds+"/Un/Takeout/takeout-1-001.zip",
		year+"IMG_0001.mp4", string(large), year+"IMG_0002.jpg", "two",
		year+"IMG_0002.jpg.json", details("2021-02-02"), year+"IMG_0001.mp4.json", details("2021-01-01"))
	a.noError(os.MkdirAll(a.clouds+"/Deux/Photos", 0o700))
	a.mustCall("google.start", params{"source": "Un:", "target": "Deux:Photos"})
	expect(t, a.RunBackground(), true)
	data, err := os.ReadFile(a.clouds + "/Deux/Photos/2021-01/IMG_0001.mp4")
	a.noError(err)
	expect(t, bytes.Equal(data, large), true)
	expect(t, readAll(t, "Deux:Photos/2021-02"), "IMG_0002.jpg")

	// The folder is created, but may be deleted again.
	a.mustCall("google.start", params{"source": "Un:", "target": "Deux:Rien"})
	expect(t, exists(a.clouds+"/Deux/Rien"), true)
	a.noError(os.RemoveAll(a.clouds + "/Deux/Rien"))
	expect(t, a.RunBackground(), false)
	expect(t, a.google.getStatus().Failures[0].Message, "Ce dossier n'existe plus. Choisissez-en un autre.")
	expect(t, a.google.getStatus().Active, true)
	a.mustCall("google.end", params{})
	expect(t, a.google.getStatus().Active, false)
}

func TestDamagedTakeout(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	source := a.pc + "/zip"
	year := googlePhotos + "Photos from 2021/"
	a.zip(source+"/a.zip", year+"IMG_0001.jpg", "the first one", year+"IMG_0002.jpg", "two", year+"IMG_0003.jpg", "the third one")
	data, err := os.ReadFile(source + "/a.zip")
	a.noError(err)
	a.write(source+"/a.zip", strings.Replace(string(data), "the first one", "the wrong one", 1))
	a.noError(os.MkdirAll(a.clouds+"/Un/Photos", 0o700))
	a.mustCall("google.start", params{"source": source, "target": "Un:Photos"})
	expect(t, a.RunBackground(), true)
	status := a.google.getStatus()
	expect(t, []any{status.Copied, status.Damaged, status.Bad, status.Active}, []any{2, 1, []string{"IMG_0001.jpg"}, false})

	for name, message := range map[string]string{
		"vide": "aucun fichier .zip", "tgz": ".tgz", "autre": "ne contiennent pas de photos"} {
		a.noError(os.MkdirAll(a.pc+"/"+name, 0o700))
		a.write(a.pc+"/tgz/takeout-1.tgz", "x")
		if name == "autre" {
			a.zip(a.pc+"/autre/a.zip", "Takeout/Drive/a.txt", "x")
		}
		_, actual := a.call("google.look", params{"source": a.pc + "/" + name})
		if !strings.Contains(actual, message) {
			t.Fatal(name, actual)
		}
	}
}
