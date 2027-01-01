// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"crypto/subtle"
	"strings"
)

// Lets users find out whether they have saved the right passwords, while it is
// still possible to do something about it. The saved ones are never returned.

type keysCheck struct {
	// Empty for the common folder.
	Name      string
	Password  string
	Password2 string
}

type keysResult struct {
	First  bool `json:"first"`
	Second bool `json:"second"`
	// Both are right, but the other way around.
	Swapped bool `json:"swapped"`
}

func (a *App) savedKeys(name string) (string, string, error) {
	configs, err := remoteConfigs()
	if err != nil {
		return "", "", err
	}
	if name == "" {
		members := commonMembers(configs)
		if len(members) == 0 {
			return "", "", errNotFound
		}
		name = members[0].remote
	}
	config := configs[name]
	obscured, obscured2 := config["password"], config["password2"]
	if value, ok := config[optCommonPassword]; ok {
		obscured, obscured2 = value, config[optCommonPassword2]
	}
	password, err := reveal(obscured)
	if err == nil && password == "" {
		err = errNotFound
	}
	if err != nil {
		return "", "", err
	}
	password2, err := reveal(obscured2)
	return password, password2, err
}

func isSameKey(saved string, typed string) bool {
	return subtle.ConstantTimeCompare([]byte(saved), []byte(typed)) == 1
}

func (a *App) checkKeys(p keysCheck) (any, error) {
	saved, saved2, err := a.savedKeys(p.Name)
	if err != nil {
		return nil, err
	}
	// Spaces and line breaks are often copied too.
	if saved == strings.TrimSpace(saved) && saved2 == strings.TrimSpace(saved2) {
		p.Password, p.Password2 = strings.TrimSpace(p.Password), strings.TrimSpace(p.Password2)
	}
	return keysResult{
		First:   isSameKey(saved, p.Password),
		Second:  isSameKey(saved2, p.Password2),
		Swapped: saved != saved2 && isSameKey(saved, p.Password2) && isSameKey(saved2, p.Password),
	}, nil
}
