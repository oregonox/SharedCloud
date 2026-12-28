// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWindows(t *testing.T) {
	// Encrypted for this account.
	data, err := protect([]byte("secret"))
	if err != nil || bytes.Contains(data, []byte("secret")) {
		t.Fatal("not encrypted", err)
	}
	if data, err := unprotect(data); err != nil || string(data) != "secret" {
		t.Fatal(string(data), err)
	}
	data[len(data)-1] ^= 1
	if _, err := unprotect(data); err == nil {
		t.Fatal("changed data was accepted")
	}

	places := localPlaces()
	drives, folders := 0, 0
	for _, place := range places {
		t.Log(place)
		if !isLocal(place.ID) {
			t.Error("wrong path: " + place.ID)
		}
		if place.Kind == "drive" {
			drives++
		} else {
			folders++
		}
	}
	if drives == 0 || folders < 3 {
		t.Error("missing places")
	}

	// Only delete something that was created here.
	dir := t.TempDir()
	path := filepath.Join(dir, "à supprimer.txt")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if _, created := fileDetails(info); time.Since(time.UnixMilli(created)).Abs() > time.Hour {
		t.Error("wrong creation date", created)
	}
	if err := moveToTrash(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("not deleted")
	}
	if moveToTrash(path) == nil {
		t.Error("deleted something that doesn't exist")
	}
}
