// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rclone/rclone/backend/local"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config/configmap"
)

const fakeLinks = "fakelinks"

// What was done with the links.
var linkCalls []string

func init() {
	fs.Register(&fs.RegInfo{
		Name: fakeLinks,
		NewFs: func(ctx context.Context, name string, root string, m configmap.Mapper) (fs.Fs, error) {
			dir, _ := m.Get("dir")
			f, err := local.NewFs(ctx, name, dir+"/"+root, m)
			if err == nil {
				f.Features().PublicLink = func(ctx context.Context, remote string, expire fs.Duration, unlink bool) (string, error) {
					if unlink {
						linkCalls = append(linkCalls, "-"+remote)
						return "", nil
					}
					linkCalls = append(linkCalls, "+"+remote)
					return "https://example.com/open?id=ab1", nil
				}
			}
			return f, err
		},
		Options: []fs.Option{{Name: "dir"}},
	})
	linkTypes[fakeLinks] = true
}

func TestLinks(t *testing.T) {
	linkCalls = nil
	a := newTestApp(t, map[string]string{"Nuage": fakeLinks, "Autre": fakeCloud, "Safe": fakeSafe})
	a.createCommon(params{"name": "Commun", "cloud": "Nuage", "clouds": []string{"Safe"}})
	a.write(a.clouds+"/Nuage/Dossier/a.txt", "a")

	files := a.commonStatus("").Files
	for id, message := range map[string]clearError{
		files + "/a.txt": errLinkEncrypted, "Nuage:MesDrives/abc": errLinkEncrypted, "Nuage:MesDrives": errLinkEncrypted,
		"Autre:a.txt": errLinkType, "Nuage:": errLinkPlace, "Rien:a": errNotFound, a.pc + "/a.txt": errLinkType,
	} {
		for _, method := range []string{"link", "link.create", "link.remove"} {
			if _, text := a.call(method, params{"id": id}); text != string(message) {
				t.Fatal(id + ": " + text)
			}
		}
	}
	expect(t, a.mustCall("link", params{"id": "Nuage:Dossier/a.txt"}), nil)
	expect(t, linkCalls == nil, true)

	created := a.mustCall("link.create", params{"id": "Nuage:Dossier/a.txt"}).(map[string]any)
	expect(t, created["url"], "https://example.com/open?id=ab1")
	a.mustCall("link.create", params{"id": "Nuage:Dossier/a.txt"})
	expect(t, len(a.mustCall("links", nil).([]any)), 1)
	a.mustCall("link.create", params{"id": "Nuage:Dossier", "dir": true})
	expect(t, len(a.mustCall("links", nil).([]any)), 2)

	// It follows the file, but a copy somewhere else has no link.
	a.mustCall("rename", params{"id": "Nuage:Dossier/a.txt", "name": "b.txt"})
	a.mustCall("connection.rename", params{"from": "Nuage", "to": "Ciel"})
	expect(t, a.mustCall("link", params{"id": "Ciel:Dossier/b.txt"}) != nil, true)
	expect(t, a.mustCall("link", params{"id": "Ciel:Dossier"}).(map[string]any)["dir"], true)
	linkCalls = nil
	a.mustCall("link.remove", params{"id": "Ciel:Dossier"})
	expect(t, linkCalls, []string{"-Dossier"})
	expect(t, a.mustCall("link", params{"id": "Ciel:Dossier"}), nil)
	expect(t, a.transfer("Autre:", true, keepBoth, "Ciel:Dossier/b.txt").Failures, none)
	expect(t, a.mustCall("links", nil), []string{})
}

func TestRemoveDriveLink(t *testing.T) {
	a := newTestApp(t, map[string]string{"Nuage": fakeLinks})
	a.write(a.clouds+"/Nuage/a.txt", "a")
	a.noError(updateRemote("Nuage", remoteConfig{"token": `{"access_token":"secret"}`}))

	status := http.StatusNoContent
	var got string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Method + " " + r.URL.String() + " " + r.Header.Get("Authorization")
		w.WriteHeader(status)
	}))
	defer server.Close()
	old := driveAPI
	driveAPI = server.URL
	defer func() { driveAPI = old }()

	l := link{ID: "Nuage:a.txt", URL: "https://drive.google.com/open?id=ab_1"}
	a.noError(removeDriveLink(l))
	expect(t, got, "DELETE /files/ab_1/permissions/anyoneWithLink?supportsAllDrives=true Bearer secret")
	status = http.StatusNotFound
	a.noError(removeDriveLink(l))
	status = http.StatusForbidden
	expect(t, removeDriveLink(l), error(errLinkStays))
	status = http.StatusInternalServerError
	expect(t, removeDriveLink(l) != nil, true)
	status = http.StatusUnauthorized
	expect(t, friendly(removeDriveLink(l)), "La session a expiré. Ouvrez les paramètres, puis « Se reconnecter » à côté de ce cloud.")
}
