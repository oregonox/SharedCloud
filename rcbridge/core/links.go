// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/rclone/rclone/fs/fshttp"
)

// Links that let everybody open a file or a folder. Only some clouds can do that,
// and it makes no sense for what the app has encrypted: nobody else has the keys.

// Removing a link must really work, so these have to be tried first.
var linkTypes = map[string]bool{typeGoogle: true, typeKdrive: true}

type link struct {
	ID  string `json:"id"`
	Dir bool   `json:"dir"`
	URL string `json:"url"`
	At  int64  `json:"at"`
}

const (
	errLinkEncrypted = clearError("Ce fichier est chiffré : la personne qui reçoit le lien ne pourrait pas l'ouvrir. Copiez-le d'abord dans un dossier non chiffré de Google Drive ou de kDrive, puis partagez cette copie.")
	errLinkFilen     = clearError("MesDrives ne sait pas encore créer de lien pour Filen. Vous pouvez le faire sur le site de Filen, ou copier le fichier dans Google Drive ou kDrive.")
	errLinkType      = clearError("MesDrives ne sait pas créer de lien pour ce cloud. Copiez le fichier dans Google Drive ou kDrive.")
	errLinkPlace     = clearError("Un cloud entier ne peut pas être partagé. Choisissez un fichier ou un dossier.")
	errLinkStays     = clearError("Google Drive n'a pas retiré ce lien. Si le fichier est dans un dossier partagé, arrêtez le partage de ce dossier. Sinon, ouvrez-le sur le site de Google Drive, puis « Partager ».")
)

// Why there can't be a link, or the type of the cloud.
func linkType(id string) (string, error) {
	if isLocal(id) {
		return "", errLinkType
	}
	configs, err := remoteConfigs()
	if err != nil {
		return "", err
	}
	config := configs[remoteOf(id)]
	kind := config["type"]
	switch {
	case kind == "":
		return "", errNotFound
	case isCommonMember(config) || kind == typeVault:
		return "", errLinkEncrypted
	case kind == typeFilen:
		return "", errLinkFilen
	case !linkTypes[kind]:
		return "", errLinkType
	case isRoot(id):
		return "", errLinkPlace
	}
	// This is only what is stored in the cloud.
	for _, other := range configs {
		if target := other["remote"]; (isCommonMember(other) || other["type"] == typeVault) && target != "" && isAt(id, target) {
			return "", errLinkEncrypted
		}
	}
	return kind, nil
}

func splitID(id string) params {
	remote, path, _ := strings.Cut(id, ":")
	return params{"fs": remote + ":", "remote": path}
}

// The links that were created on this device.
func (a *App) links() ([]link, error) {
	configs, err := remoteConfigs()
	if err != nil {
		return nil, err
	}
	links := append([]link{}, a.state.get().Links...)
	links = slices.DeleteFunc(links, func(l link) bool { return configs[remoteOf(l.ID)] == nil })
	slices.SortStableFunc(links, func(a link, b link) int { return cmp.Compare(b.At, a.At) })
	return links, nil
}

// Returns nil if there is no link yet, and an error if there can't be one.
func (a *App) link(id string) (*link, error) {
	if _, err := linkType(id); err != nil {
		return nil, err
	}
	for _, l := range a.state.get().Links {
		if sameID(l.ID, id) {
			return &l, nil
		}
	}
	return nil, nil
}

func (a *App) setLinks(change func([]link) []link) {
	a.state.change(func(s *stateData) { s.Links = change(slices.Clone(s.Links)) })
}

func (a *App) createLink(id string, dir bool) (*link, error) {
	if _, err := linkType(id); err != nil {
		return nil, err
	}
	var output struct{ URL string }
	if err := rpc("operations/publiclink", splitID(id), &output); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(output.URL, "https://") {
		return nil, clearError("Le cloud n'a pas donné de lien. Réessayez.")
	}
	created := link{id, dir, output.URL, time.Now().UnixMilli()}
	a.setLinks(func(links []link) []link {
		links = slices.DeleteFunc(links, func(l link) bool { return sameID(l.ID, id) })
		return append(links, created)
	})
	return &created, nil
}

// Nobody can use the link anymore.
func (a *App) removeLink(id string) error {
	kind, err := linkType(id)
	if err != nil {
		return err
	}
	links := a.state.get().Links
	index := slices.IndexFunc(links, func(l link) bool { return sameID(l.ID, id) })
	if index < 0 {
		return errNotFound
	}
	if kind == typeGoogle {
		err = removeDriveLink(links[index])
	} else {
		input := splitID(id)
		input["unlink"] = true
		err = rpc("operations/publiclink", input, nil)
	}
	if err != nil {
		return err
	}
	a.linksDeleted(id)
	return nil
}

var driveAPI = "https://www.googleapis.com/drive/v3"

// rclone can only create links for Google Drive: for removing one, it would
// create it again.
func removeDriveLink(l link) error {
	address, err := url.Parse(l.URL)
	if err != nil {
		return err
	}
	file := address.Query().Get("id")
	if file == "" {
		return errLinkStays
	}

	// This gets a new token if the old one has expired.
	if err := rpc("operations/stat", splitID(l.ID), nil); err != nil {
		return err
	}
	configs, err := remoteConfigs()
	if err != nil {
		return err
	}
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal([]byte(configs[remoteOf(l.ID)]["token"]), &token); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodDelete,
		driveAPI+"/files/"+url.PathEscape(file)+"/permissions/anyoneWithLink?supportsAllDrives=true", nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+token.AccessToken)
	response, err := fshttp.NewClient(ctx).Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	io.Copy(io.Discard, io.LimitReader(response.Body, maxTextSize))
	switch response.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound:
		// It may have been removed on the website.
		return nil
	case http.StatusForbidden:
		return errLinkStays
	}
	return fmt.Errorf("error %d while removing the link", response.StatusCode)
}

// A link stays the same if a file is moved in its cloud or if the account gets
// another name. The copy in another cloud doesn't have one.
func (a *App) linksMoved(from string, to string) {
	isIn := func(l link) bool { return isAt(l.ID, from) }
	if !slices.ContainsFunc(a.state.get().Links, isIn) {
		return
	}
	keep := isRoot(from) || remoteOf(from) == remoteOf(to)
	a.setLinks(func(links []link) []link {
		if !keep {
			return slices.DeleteFunc(links, isIn)
		}
		for i, l := range links {
			if isIn(l) {
				links[i].ID = renamedID(l.ID, from, to)
			}
		}
		return links
	})
}

func (a *App) linksDeleted(id string) {
	isIn := func(l link) bool { return isAt(l.ID, id) }
	if slices.ContainsFunc(a.state.get().Links, isIn) {
		a.setLinks(func(links []link) []link { return slices.DeleteFunc(links, isIn) })
	}
}
