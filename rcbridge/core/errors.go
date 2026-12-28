// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"errors"
	"io/fs"
	"strings"

	rfs "github.com/rclone/rclone/fs"
)

// An error that already has a clear message.
type clearError string

func (e clearError) Error() string { return string(e) }

const (
	errNoAccess     = clearError("MesDrives n'a pas accès à ce fichier ou à ce dossier.")
	errInUse        = clearError("Ce fichier est ouvert dans une autre appli. Fermez-le, puis réessayez.")
	errTypeConflict = clearError("Un dossier et un fichier ont le même nom.")
	errSameFile     = clearError("C'est le même fichier.")
	errIntoItself   = clearError("Un dossier ne peut pas être copié dans lui-même.")
	errAlreadyHere  = clearError("Ces fichiers sont déjà dans ce dossier.")
	errName         = clearError("Ce nom n'est pas autorisé.")
	errExists       = clearError("Ce nom existe déjà.")
	errTooLarge     = clearError("Ce fichier est trop grand pour être affiché ici.")
	errNotFound     = clearError("Ce fichier ou ce dossier n'existe plus.")
	errLink         = clearError("C'est un lien vers un autre dossier : il n'est pas copié.")
	errChanged      = clearError("Ce fichier a changé pendant la copie. L'original est conservé.")
	errQuotaFull    = clearError("L'espace de stockage est plein. Libérez de la place, puis réessayez.")
	errNotDirectly  = clearError("Cet élément ne peut pas être déplacé directement.")
	errCancelled    = clearError("Opération annulée.")
	errPlace        = clearError("Cet emplacement ne peut pas être déplacé, renommé ou supprimé.")
	errDuplicate    = clearError("Ce dossier contient deux éléments du même nom. Renommez l'un des deux avec une autre appli.")
	errUploading    = clearError("Une autre appli envoie encore des fichiers dans ce cloud. Réessayez dans un instant.")
	errBusy         = clearError("Une autre opération est en cours. Attendez qu'elle soit terminée.")
)

// Common failures that the user can do something about. rclone and the backends
// do not have structured errors for these, so there is no choice but to look for
// well-known strings. The first match wins, so the order matters.
//
// Keep this in sync with FriendlyError.kt.
var friendlyErrors = []struct {
	message string
	markers []string
}{
	{"Le code de double authentification est absent ou incorrect.", []string{
		"enter_2fa", "wrong_2fa", "invalid_2fa"}},
	{"E-mail ou mot de passe incorrect.", []string{
		"email_or_password_wrong", "wrong_password", "bad password", "message authentication failed"}},
	{"Trop de demandes. Attendez quelques minutes, puis réessayez.", []string{
		"ratelimitexceeded", "rate limit", "quota exceeded for quota metric", "too many requests",
		"error 429"}},
	{string(errQuotaFull), []string{
		"quota", "insufficient storage", "storage limit", "max storage", "max_storage",
		"not enough space", "no space left"}},
	{"L'identifiant client ou son code secret a été refusé. Vérifiez-les, puis réessayez.", []string{
		"invalid_client", "unauthorized_client"}},
	{"La connexion a été annulée.", []string{
		"access_denied", "authentication was cancelled", "authorization was cancelled"}},
	{"La session a expiré. Ouvrez les paramètres, puis « Se reconnecter » à côté de ce cloud.", []string{
		"invalid_grant", "token expired", "couldn't fetch token", "empty token found",
		"api_key_not_found", "invalid_api_key", "invalid credentials", "unauthorized", "error 401"}},
	{"Connexion non sûre : quelque chose l'intercepte sur cet appareil ou ce réseau, par exemple un filtre ou un réseau d'entreprise.", []string{
		"certificate signed by unknown authority", "certificate is not trusted"}},
	{"Le port 53682 est déjà utilisé. Fermez les autres applis qui utilisent rclone, puis réessayez.", []string{
		"failed to start auth webserver"}},
	{"Pas de connexion. Vérifiez votre accès à Internet, puis réessayez.", []string{
		"no such host", "network is unreachable", "no route to host", "dial tcp",
		"connection refused", "connection reset", "handshake timeout", "i/o timeout",
		"deadline exceeded", "cannot send request", "forcibly closed"}},
}

// A clear message in French, if possible.
func friendly(err error) string {
	if err == nil {
		return ""
	}

	var clear clearError
	if errors.As(err, &clear) {
		return string(clear)
	}
	if message := platformError(err); message != "" {
		return string(message)
	}
	switch {
	case errors.Is(err, fs.ErrPermission):
		return string(errNoAccess)
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, rfs.ErrorObjectNotFound),
		errors.Is(err, rfs.ErrorDirNotFound):
		return string(errNotFound)
	case errors.Is(err, rfs.ErrorDirExists), errors.Is(err, fs.ErrExist):
		return string(errExists)
	}

	message := err.Error()
	lower := strings.ToLower(message)
	for _, known := range friendlyErrors {
		for _, marker := range known.markers {
			if strings.Contains(lower, marker) {
				return known.message
			}
		}
	}
	message, _, _ = strings.Cut(message, "\n")
	return message
}

// Friendly returns a clear message in French, if possible.
func Friendly(err error) string { return friendly(err) }

func isNotFound(err error) bool {
	return err != nil && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, rfs.ErrorObjectNotFound) ||
		errors.Is(err, rfs.ErrorDirNotFound) || strings.Contains(err.Error(), "directory not found"))
}
