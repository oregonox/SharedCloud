// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"os"
	"path/filepath"
	"strings"
)

// Texts and links that other apps have shared with this one. They are saved as
// a small file first, so that it can be copied like all other ones.

const maxReceivedName = 60

func (a *App) receiveText(name string, text string) (any, error) {
	if strings.TrimSpace(text) == "" {
		return nil, errNotFound
	}
	dir := filepath.Join(a.dir, "recu")
	if transfer, _ := a.nextTransfer(); transfer == nil {
		// The older ones were copied already.
		os.RemoveAll(dir)
	}
	dir = filepath.Join(dir, randomID())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}

	if name = strings.TrimSpace(name); name == "" {
		name, _, _ = strings.Cut(strings.TrimSpace(text), "\n")
	}
	if runes := []rune(name); len(runes) > maxReceivedName {
		name = string(runes[:maxReceivedName])
	}
	path := filepath.Join(dir, toLocalName(strings.TrimLeft(name, "."))+".txt")
	return filepath.ToSlash(path), writeFile(path, []byte(text))
}
