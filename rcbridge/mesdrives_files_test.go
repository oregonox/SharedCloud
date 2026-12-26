// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package rcbridge

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"syscall"
	"testing"

	"github.com/rclone/rclone/fs/config"
)

// The functions close the file descriptor, so they need their own.
func dupFd(t *testing.T, file *os.File) int {
	t.Helper()
	fd, err := syscall.Dup(int(file.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	return fd
}

func listNames(t *testing.T, doc string) (names []string) {
	t.Helper()
	var rbErr RbError
	list := RbDocListDir(doc, &rbErr)
	if list == nil {
		t.Fatal(rbErr.Msg)
	}
	for i := range list.Size() {
		names = append(names, list.Get(i).Name)
	}
	return names
}

func TestTransfer(t *testing.T) {
	dir := t.TempDir()
	if err := config.SetConfigPath(dir + "/rclone.conf"); err != nil {
		t.Fatal(err)
	}
	if err := config.SetCacheDir(dir + "/cache"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"one", "two"} {
		if err := os.MkdirAll(dir+"/"+name, 0o700); err != nil {
			t.Fatal(err)
		}
		rpc(t, "config/create", fmt.Sprintf(
			`{"name":%q,"type":"alias","parameters":{"remote":%q},"opt":{"nonInteractive":true}}`,
			name, dir+"/"+name))
	}
	rpc(t, "config/create", `{"name":"secret","type":"crypt","parameters":{"remote":"two:Coffre",
		"password":"a","password2":"b"},"opt":{"nonInteractive":true,"obscure":true}}`)
	rpc(t, "operations/mkdir", `{"fs":"secret:","remote":""}`)

	data := make([]byte, 3*1024*1024+17)
	_, _ = rand.Read(data)
	source, err := os.Create(dir + "/source")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if _, err := source.Write(data); err != nil {
		t.Fatal(err)
	}

	transfer := RbNewTransfer()
	var rbErr RbError
	const modTime = 1_700_000_000_000

	// Listings must not be stale after transferring files.
	if names := listNames(t, "one:"); len(names) != 0 {
		t.Fatalf("not empty: %v", names)
	}
	if !transfer.Upload(dupFd(t, source), "one:a.bin", int64(len(data)), modTime, &rbErr) {
		t.Fatal(rbErr.Msg)
	}
	if transfer.Bytes() != int64(len(data)) {
		t.Fatalf("wrong progress: %d", transfer.Bytes())
	}
	RbDocForgetDir("one:")
	if names := listNames(t, "one:"); len(names) != 1 || names[0] != "a.bin" {
		t.Fatalf("wrong listing: %v", names)
	}
	if stat := RbDocStat("one:a.bin", &rbErr); stat == nil || stat.ModTime != modTime {
		t.Fatalf("wrong time: %+v", stat)
	}

	// A file that turns out to be shorter than expected must not be accepted.
	if transfer.Upload(dupFd(t, source), "one:short.bin", int64(len(data)+1), modTime, &rbErr) {
		t.Fatal("truncated file was accepted")
	}
	if _, err := os.Stat(dir + "/one/short.bin"); err == nil {
		t.Fatal("truncated file was kept")
	}

	// Into the encrypted folder, replacing an existing file the second time.
	for range 2 {
		if !transfer.Copy("one:a.bin", "secret:sub/a.bin", &rbErr) {
			t.Fatal(rbErr.Msg)
		}
	}
	// A folder within the same remote.
	if !transfer.Move("secret:sub", "secret:moved", &rbErr) {
		t.Fatal(rbErr.Msg)
	}
	RbDocForgetDir("secret:")
	if names := listNames(t, "secret:"); len(names) != 1 || names[0] != "moved" {
		t.Fatalf("wrong listing: %v", names)
	}

	target, err := os.Create(dir + "/target")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if !transfer.Download("secret:moved/a.bin", dupFd(t, target), &rbErr) {
		t.Fatal(rbErr.Msg)
	}
	if result, err := os.ReadFile(dir + "/target"); err != nil || !bytes.Equal(result, data) {
		t.Fatalf("contents differ: %v", err)
	}

	// Copying a file to itself would destroy it.
	if transfer.Copy("one:a.bin", "one:a.bin", &rbErr) || rbErr.Code != int(syscall.EINVAL) {
		t.Fatalf("copied to itself: %+v", rbErr)
	}
	if !transfer.Copy("one:a.bin", "two:a.bin", &rbErr) {
		t.Fatal(rbErr.Msg)
	}

	if transfer.Download("one:missing", dupFd(t, target), &rbErr) || rbErr.Code != int(syscall.ENOENT) {
		t.Fatalf("missing file: %+v", rbErr)
	}

	transfer.Cancel()
	if transfer.Upload(dupFd(t, source), "one:late.bin", int64(len(data)), modTime, &rbErr) {
		t.Fatal("cancelled upload succeeded")
	}
	if transfer.Copy("one:a.bin", "secret:late.bin", &rbErr) {
		t.Fatal("cancelled copy succeeded")
	}
	if transfer.Download("one:a.bin", dupFd(t, target), &rbErr) {
		t.Fatal("cancelled download succeeded")
	}
	RbDocForgetDir("one:")
	if names := listNames(t, "one:"); len(names) != 1 {
		t.Fatalf("leftovers: %v", names)
	}
}
