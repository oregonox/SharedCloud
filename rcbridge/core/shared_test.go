// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func photosOf(names ...string) []albumPhoto {
	photos := []albumPhoto{}
	for _, name := range names {
		photos = append(photos, albumPhoto{"Nuage:" + name, name, 3, 1000})
	}
	return photos
}

func describeAlbums(albums []album) string {
	var all []string
	for _, album := range albums {
		names := []string{}
		for _, photo := range album.Items {
			names = append(names, photo.Name)
		}
		slices.Sort(names)
		all = append(all, album.Name+"="+strings.Join(names, ","))
	}
	slices.Sort(all)
	return strings.Join(all, " ")
}

func describeFavorites(favorites []favorite) string {
	var all []string
	for _, f := range favorites {
		all = append(all, f.ID)
	}
	slices.Sort(all)
	return strings.Join(all, " ")
}

// A device without a connection that exchanges what it knows with others.
type sharedDevice struct {
	stateData
	ids sharedIDs
	now int64
}

func newSharedDevice(names ...string) *sharedDevice {
	configs := map[string]remoteConfig{}
	for _, name := range names {
		configs[name] = remoteConfig{"type": "webdav"}
	}
	return &sharedDevice{ids: newSharedIDs(configs, nil)}
}

func (d *sharedDevice) sync(other *sharedData) bool {
	d.now++
	now := time.Now().Add(time.Duration(d.now) * time.Second)
	d.recordShared(d.ids, now)
	*other = mergeShared(d.Shared.Data, *other).tidied(now)
	d.Shared.Data = *other
	return d.applyShared(d.ids)
}

func (d *sharedDevice) describe() string {
	return describeAlbums(d.Albums) + " | " + describeFavorites(d.Favorites)
}

func TestMergeShared(t *testing.T) {
	a, b := newSharedDevice("Nuage"), newSharedDevice("Nuage")
	var cloud sharedData
	a.Albums = []album{{"1", "Mer", photosOf("a", "b")}}
	a.Favorites = []favorite{{"Nuage:x", false}, {"/sdcard/y", false}, {"Nuage:d", true}}
	expect(t, a.sync(&cloud), false)
	expect(t, b.sync(&cloud), true)
	expect(t, b.describe(), "Mer=a,b | Nuage:d Nuage:x")
	expect(t, b.Favorites, []favorite{{"Nuage:d", true}, {"Nuage:x", false}})
	expect(t, b.sync(&cloud), false)

	// Both change the same album.
	a.Albums = []album{{"1", "Mer", photosOf("a", "b", "c")}}
	b.Albums = []album{{"1", "Plage", photosOf("b", "d")}}
	b.Favorites = []favorite{{"Nuage:d", true}, {"Nuage:e", false}}
	a.sync(&cloud)
	b.sync(&cloud)
	a.sync(&cloud)
	expect(t, a.describe(), "Plage=b,c,d | /sdcard/y Nuage:d Nuage:e")
	expect(t, b.describe(), "Plage=b,c,d | Nuage:d Nuage:e")

	// Something that was removed can be added again.
	b.Favorites = []favorite{{"Nuage:x", false}}
	b.Albums = nil
	b.sync(&cloud)
	a.sync(&cloud)
	expect(t, a.describe(), " | /sdcard/y Nuage:x")

	// Albums with the same name become one.
	a.Albums = []album{{"5", "Noël", photosOf("a")}}
	b.Albums = []album{{"4", "noël ", photosOf("b")}}
	a.sync(&cloud)
	b.sync(&cloud)
	a.sync(&cloud)
	b.sync(&cloud)
	expect(t, len(a.Albums), 1)
	expect(t, a.Albums[0].ID, "4")
	expect(t, a.describe(), "noël =a,b | /sdcard/y Nuage:x")
	expect(t, b.describe(), "noël =a,b | Nuage:x")

	// A device without the cloud keeps the favorites of the others.
	c := newSharedDevice("Autre")
	expect(t, c.sync(&cloud), true)
	expect(t, c.describe(), "noël =a,b | ")
	c.sync(&cloud)
	a.sync(&cloud)
	expect(t, a.describe(), "noël =a,b | /sdcard/y Nuage:x")
	// The photos can still be found by their name.
	expect(t, strings.HasPrefix(c.Albums[0].Items[0].ID, ":3/1000/"), true)
	// It gets them as soon as it has the cloud.
	c.ids = a.ids
	expect(t, c.sync(&cloud), true)
	expect(t, c.describe(), "noël =a,b | Nuage:x")
	// Losing the cloud is not the same as removing its favorites.
	c.ids = newSharedDevice().ids
	c.Favorites = nil
	c.sync(&cloud)
	a.sync(&cloud)
	expect(t, a.describe(), "noël =a,b | /sdcard/y Nuage:x")
}

func TestForgetShared(t *testing.T) {
	a := newSharedDevice("Nuage")
	var cloud sharedData
	a.Albums = []album{{"1", "Mer", photosOf("a")}}
	a.Favorites = []favorite{{"Nuage:x", false}}
	a.sync(&cloud)
	a.Albums, a.Favorites = nil, nil
	a.sync(&cloud)
	expect(t, len(cloud.Albums)+len(cloud.Favorites), 2)
	later := cloud.tidied(time.Now().Add(sharedMemory + time.Hour))
	expect(t, len(later.Albums)+len(later.Favorites), 0)
}

// No matter in which order the devices change things and meet each other: in the
// end, all of them have the same.
func TestSharedAlwaysAgrees(t *testing.T) {
	for seed := range int64(150) {
		random := rand.New(rand.NewSource(seed))
		devices := []*sharedDevice{newSharedDevice("Nuage"), newSharedDevice("Nuage"), newSharedDevice("Nuage")}
		clouds := make([]sharedData, 2)
		for step := range 40 {
			d := devices[random.Intn(3)]
			photo := photosOf(string(rune('a' + random.Intn(4))))[0]
			switch random.Intn(7) {
			case 0:
				name := string(rune('A' + random.Intn(3)))
				if !slices.ContainsFunc(d.Albums, func(a album) bool { return a.Name == name }) {
					d.Albums = append(slices.Clone(d.Albums), album{fmt.Sprint(step), name, []albumPhoto{photo}})
				}
			case 1, 2:
				if len(d.Albums) > 0 {
					d.Albums = slices.Clone(d.Albums)
					target := &d.Albums[random.Intn(len(d.Albums))]
					if random.Intn(2) == 0 {
						target.Items = addPhotos(target.Items, []albumPhoto{photo})
					} else {
						target.Items = slices.DeleteFunc(slices.Clone(target.Items), func(p albumPhoto) bool { return p.ID == photo.ID })
					}
				}
			case 3:
				if len(d.Albums) > 0 {
					d.Albums = slices.Clone(d.Albums)[1:]
				}
			case 4:
				d.removeFavorites(func(id string) bool { return id == photo.ID })
				if random.Intn(2) == 0 {
					d.Favorites = append(d.Favorites, favorite{photo.ID, false})
				}
			default:
				d.sync(&clouds[random.Intn(2)])
			}
		}
		for range 3 {
			for _, d := range devices {
				d.sync(&clouds[0])
				d.sync(&clouds[1])
			}
		}
		for _, d := range devices[1:] {
			expect(t, d.describe(), devices[0].describe())
		}
		expect(t, clouds[0].equals(clouds[1]), true)
		for _, d := range devices {
			expect(t, d.sync(&clouds[0]), false)
		}
		expect(t, clouds[0].equals(clouds[1]), true)
	}
}

func TestSharedAccounts(t *testing.T) {
	configs := map[string]remoteConfig{
		"Perso":  {"type": typeKdrive, "drive_id": "12"},
		"Google": {"type": typeGoogle},
		"Vieux":  {"type": typeGoogle},
		"Secret": {"type": typeVault, "remote": "Google:Coffre"},
		"C1":     {"type": typeVault, "remote": "Perso:MesDrives", optCommon: commonMain},
		"C2":     {"type": typeVault, "remote": "Google:MesDrives", optCommon: commonCopy},
	}
	// "Vieux" was called "Google" before another account got that name.
	ids := newSharedIDs(configs, map[string]string{"Vieux": "Google"})
	for local, shared := range map[string]string{
		"Perso:a/b": "kdrive/#12:a/b", "Vieux:a": "drive/Google:a", "Secret:x": "crypt/Secret:x",
		"C1:Fichiers/é/b": "commun/Commun:é/b",
	} {
		expect(t, ids.toShared(local), shared)
		expect(t, ids.toLocal(shared), local)
	}
	for _, id := range []string{"Google:a", "C1:Fichiers", "C1:Corbeille/a", "C2:Fichiers/a", "/a/b", "C:/a", "Rien:a"} {
		expect(t, ids.toShared(id), "")
	}
	for _, id := range []string{"", "drive/Autre:a", "commun/Photos:a", "kdrive/#12:", "x"} {
		expect(t, ids.toLocal(id), "")
	}
}

func TestShared(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud, "Safe": fakeSafe})
	run := func() {
		t.Helper()
		expect(t, a.shared.run(context.Background()), true)
	}
	a.mustCall("albums.create", params{"name": "Mer", "items": photosOf("a")})
	run()
	expect(t, a.mustCall("shared", nil).(map[string]any)["folder"], "")

	success := func() bool { return a.mustCall("shared", nil).(map[string]any)["success"] != 0.0 }
	expect(t, success(), false)
	_, keys := a.createCommon(params{"name": "Commun", "cloud": "Un", "clouds": []string{"Safe"}})
	files := a.commonStatus("").Files
	a.put(files, "x.txt")
	expect(t, a.common.run(), true)
	a.mustCall("favorites.set", params{"items": []params{{"id": files + "/x.txt"}, {"id": "Un:b", "dir": true}}, "add": true})
	run()
	expect(t, success(), true)
	expect(t, readAll(t, "Commun-Un:"+commonSettings), sharedName)
	expect(t, a.exists("Safe/MesDrives/"+commonSettings+"/"+sharedName), true)
	expect(t, a.mustCall("shared", nil).(map[string]any)["folder"], "Commun")
	// It is encrypted like the files.
	names, err := os.ReadDir(a.clouds + "/Un/MesDrives")
	a.noError(err)
	expect(t, len(names), 2)
	for _, name := range names {
		expect(t, name.Name() == commonSettings || name.Name() == commonFiles, false)
	}
	// Nothing is written again without a reason.
	info, err := os.Stat(a.clouds + "/Safe/MesDrives/" + commonSettings + "/" + sharedName)
	a.noError(err)
	run()
	again, err := os.Stat(a.clouds + "/Safe/MesDrives/" + commonSettings + "/" + sharedName)
	a.noError(err)
	expect(t, again.ModTime().Equal(info.ModTime()), true)

	// Another device that works in the other cloud and calls the first one
	// differently. There can only be one app at the same time.
	before := a.state.get()
	a.mustCall("common.remove", params{"id": ""})
	a.mustCall("connection.rename", params{"from": "Un", "to": "Premier"})
	a.state.change(func(s *stateData) {
		*s = stateData{Prefs: s.Prefs, Common: newCommonState(), Shared: sharedState{Names: s.Shared.Names}}
	})
	a.mustCall("setup.common", params{"name": "Commun", "cloud": "Safe", "clouds": []string{"Premier"}})
	a.mustCall("setup.open", params{"password": keys[0], "password2": keys[1]})
	expect(t, a.common.run(), true)
	run()
	other := a.commonStatus("").Files
	expect(t, other != files, true)
	expect(t, describeAlbums(a.albums()), "Mer=a")
	expect(t, describeFavorites(a.state.get().Favorites), strings.Join(slices.Sorted(slices.Values([]string{other + "/x.txt", "Premier:b"})), " "))
	h, err := a.home()
	a.noError(err)
	expect(t, len(h.Favorites), 2)

	// The favorites don't change for others if an account gets another name.
	a.mustCall("connection.rename", params{"from": "Premier", "to": "Encore"})
	run()
	for key, f := range a.state.get().Shared.Data.Favorites {
		_, known := before.Shared.Data.Favorites[key]
		expect(t, known && !f.Gone, true)
	}

	// A cloud that doesn't work must not prevent using the other one.
	a.noError(updateRemote("Encore", remoteConfig{"dir": a.clouds + "/weg"}))
	a.mustCall("albums.create", params{"name": "Ski"})
	expect(t, a.shared.run(context.Background()), false)
	expect(t, a.mustCall("shared", nil).(map[string]any)["error"] != nil, true)
	a.noError(updateRemote("Encore", remoteConfig{"dir": a.clouds + "/Un"}))
	run()

	// A newer version may contain things that this one doesn't know.
	data := a.state.get().Shared.Data
	data.Version = sharedVersion + 1
	path := "Commun-Safe:" + commonSettings + "/" + sharedName
	a.noError(writeShared(context.Background(), path, data))
	a.mustCall("albums.create", params{"name": "Neige"})
	expect(t, a.shared.run(context.Background()), false)
	kept, err := readShared(context.Background(), path)
	expect(t, err, error(errNewerVersion))
	expect(t, len(kept.Albums), 2)
	// A damaged file is replaced.
	a.write(a.clouds+"/Safe/MesDrives/"+commonSettings+"/"+sharedName, "xyz")
	run()
	kept, err = readShared(context.Background(), path)
	a.noError(err)
	expect(t, len(kept.Albums), 3)

	// The folder that was deleted by another device is not created again.
	a.noError(os.RemoveAll(a.clouds + "/Safe/MesDrives"))
	a.mustCall("albums.create", params{"name": "Lac"})
	run()
	expect(t, a.exists("Safe/MesDrives"), false)
	expect(t, success(), true)
	a.noError(os.MkdirAll(a.clouds+"/Safe/MesDrives/Fichiers", 0o700))
	run()

	// Nothing is left after deleting everything.
	result := a.mustCall("common.delete", params{"id": ""}).(map[string]any)
	expect(t, result["kept"], []string{})
	expect(t, tree(t, a.clouds), "Safe/ Un/")
	expect(t, describeAlbums(a.albums()), "Lac= Mer=a Neige= Ski=")
}

// The original is used even if its account has a type that gets no copies.
func TestSharedOriginal(t *testing.T) {
	a := newTestApp(t, nil)
	a.noError(createRemote("Autre", "alias", remoteConfig{"remote": a.clouds}))
	options := cryptOptions("Autre:MesDrives", "a", "b")
	options[optCommon] = commonMain
	a.noError(createRemote("Commun-Autre", typeVault, options))
	a.noError(makeRoot("Commun-Autre:" + commonFiles))
	a.mustCall("albums.create", params{"name": "Mer"})
	expect(t, a.shared.run(context.Background()), true)
	expect(t, readAll(t, "Commun-Autre:"+commonSettings), sharedName)

	// Nothing is stored if the folder is gone, and nothing claims that it is.
	expect(t, a.state.get().Shared.Success != 0, true)
	a.noError(os.RemoveAll(a.clouds + "/MesDrives"))
	expect(t, a.shared.run(context.Background()), true)
	expect(t, a.state.get().Shared.Success, int64(0))
	expect(t, a.exists("MesDrives"), false)
}
