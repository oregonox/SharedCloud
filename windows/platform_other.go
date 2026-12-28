// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build !windows

// The app is only made for Windows. This allows running the tests elsewhere.
// Nothing in here is secure.
package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func platformError(err error) clearError {
	if errors.Is(err, syscall.ENOSPC) {
		return errQuotaFull
	}
	return ""
}

func isOtherVolume(err error) bool { return errors.Is(err, syscall.EXDEV) }

func protect(data []byte) ([]byte, error) { return append([]byte("test"), data...), nil }

func unprotect(data []byte) ([]byte, error) {
	if len(data) < 4 || string(data[:4]) != "test" {
		return nil, errors.New("wrong account")
	}
	return data[4:], nil
}

func fileDetails(fs.FileInfo) (hidden bool, created int64) { return false, 0 }

func setModified(path string, modified int64) {
	t := time.UnixMilli(modified)
	os.Chtimes(path, t, t)
}

func moveToTrash(path string) error {
	if _, err := os.Lstat(path); err != nil {
		return err
	}
	// There is no trash here, so never touch anything except the test files.
	root := os.Getenv("MESDRIVES_TEST_PC")
	if !filepath.IsAbs(root) || !strings.HasPrefix(path, filepath.Clean(root)+"/") || filepath.Clean(path) != path {
		return errors.New("not a test file")
	}
	return os.RemoveAll(path)
}

func localPlaces() []place {
	root := os.Getenv("MESDRIVES_TEST_PC")
	places := []place{}
	for _, name := range []string{"Bureau", "Documents", "Téléchargements", "Images"} {
		path := filepath.Join(root, name)
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			kinds := map[string]string{"Bureau": "desktop", "Documents": "documents",
				"Téléchargements": "downloads", "Images": "pictures"}
			places = append(places, place{ID: path, Name: name, Kind: "folder", Type: kinds[name]})
		}
	}
	return append(places, place{ID: root, Name: "Disque (C:)", Kind: "drive"})
}

// What would have been started, for the tests.
var startedPrograms = make(chan string, 100)

func openFile(path string, _ bool) error {
	startedPrograms <- path
	return nil
}

func showFile(path string) error {
	startedPrograms <- path
	return nil
}

func openURL(url string) error {
	startedPrograms <- url
	return nil
}

func copySecret(string) error { return nil }
