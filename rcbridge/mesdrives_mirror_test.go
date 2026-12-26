// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package rcbridge

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rclone/rclone/fs/config"
)

func TestMirror(t *testing.T) {
	dir := t.TempDir()
	if err := config.SetConfigPath(dir + "/rclone.conf"); err != nil {
		t.Fatal(err)
	}
	// Like kDrive and Google Drive, which are encrypted, and Filen, which is not.
	for _, name := range []string{"main", "copy", "plain"} {
		if err := os.MkdirAll(dir+"/"+name, 0o700); err != nil {
			t.Fatal(err)
		}
		rpc(t, "config/create", fmt.Sprintf(
			`{"name":"raw%[1]s","type":"alias","parameters":{"remote":%[2]q},"opt":{"nonInteractive":true}}`,
			name, dir+"/"+name))
		if name == "plain" {
			rpc(t, "config/create", `{"name":"plain","type":"alias","parameters":{"remote":"rawplain:MesDrives"},"opt":{"nonInteractive":true}}`)
		} else {
			rpc(t, "config/create", fmt.Sprintf(`{"name":%[1]q,"type":"crypt","parameters":{"remote":"raw%[1]s:MesDrives",
				"password":"a","password2":"b"},"opt":{"nonInteractive":true,"obscure":true}}`, name))
		}
	}

	transfer := RbNewTransfer()
	mirror := func(target string) error {
		var rbErr RbError
		if !transfer.Mirror("main:Fichiers", target+":Fichiers", target+":Corbeille/2026-12-26", true, &rbErr) {
			return fmt.Errorf("%d: %s", rbErr.Code, rbErr.Msg)
		}
		return nil
	}
	write := func(path string, data string, modTime time.Time) {
		t.Helper()
		source, err := os.CreateTemp(dir, "source")
		if err != nil {
			t.Fatal(err)
		}
		defer source.Close()
		_, _ = source.WriteString(data)
		var rbErr RbError
		if !transfer.Upload(dupFd(t, source), "main:Fichiers/"+path, int64(len(data)), modTime.UnixMilli(), &rbErr) {
			t.Fatal(rbErr.Msg)
		}
	}
	// The contents of a remote without going through the cached VFS.
	read := func(remote string) (result []string) {
		t.Helper()
		out := t.TempDir()
		rpc(t, "sync/copy", fmt.Sprintf(`{"srcFs":%q,"dstFs":%q,"createEmptySrcDirs":true}`, remote, out))
		_ = filepath.Walk(out, func(path string, info os.FileInfo, _ error) error {
			name, _ := filepath.Rel(out, path)
			if info.IsDir() {
				if name != "." {
					result = append(result, name+"/")
				}
			} else {
				data, _ := os.ReadFile(path)
				result = append(result, name+"="+string(data))
			}
			return nil
		})
		return
	}
	check := func(remote string, want ...string) {
		t.Helper()
		if got := read(remote); !slices.Equal(got, want) {
			t.Fatalf("%s: got %q, want %q", remote, got, want)
		}
	}

	// Nothing may happen before the source exists.
	if err := mirror("copy"); err == nil {
		t.Fatal("mirrored a missing folder")
	}

	old := time.Now().Add(-time.Hour)
	write("dir/a.txt", "one", old)
	write("b.txt", "two", old)
	rpc(t, "operations/mkdir", `{"fs":"main:Fichiers","remote":"empty"}`)

	for _, target := range []string{"copy", "plain"} {
		if err := mirror(target); err != nil {
			t.Fatal(err)
		}
		check(target+":Fichiers", "b.txt=two", "dir/", "dir/a.txt=one", "empty/")
	}
	// Only the cloud that encrypts by itself has readable names.
	if _, err := os.Stat(dir + "/plain/MesDrives/Fichiers/dir/a.txt"); err != nil {
		t.Fatal(err)
	}
	_ = filepath.Walk(dir+"/copy", func(path string, info os.FileInfo, _ error) error {
		data, _ := os.ReadFile(path)
		if strings.Contains(info.Name(), "a.txt") || bytes.Contains(data, []byte("one")) {
			t.Fatalf("not encrypted: %s", path)
		}
		return nil
	})

	// Change, rename, and delete.
	write("b.txt", "TWO", time.Now())
	before, err := os.Stat(dir + "/plain/MesDrives/Fichiers/dir/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	var rbErr RbError
	if !transfer.Move("main:Fichiers/dir", "main:Fichiers/renamed", &rbErr) {
		t.Fatal(rbErr.Msg)
	}
	rpc(t, "operations/rmdir", `{"fs":"main:Fichiers","remote":"empty"}`)
	for _, target := range []string{"copy", "plain"} {
		if err := mirror(target); err != nil {
			t.Fatal(err)
		}
		check(target+":Fichiers", "b.txt=TWO", "renamed/", "renamed/a.txt=one")
		// The old version is kept, but renaming doesn't end up here.
		check(target+":Corbeille", "2026-12-26/", "2026-12-26/b.txt=two")
	}
	after, err := os.Stat(dir + "/plain/MesDrives/Fichiers/renamed/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Fatal("a renamed file was uploaded again")
	}

	// A cloud that already has files must not lose them.
	if err := os.WriteFile(dir+"/plain/MesDrives/Fichiers/kept.txt", []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/plain/MesDrives/Fichiers/b.txt", []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"plain:Fichiers", "plain:nothing"} {
		if !transfer.Merge(source, "main:Fichiers", &rbErr) {
			t.Fatal(rbErr.Msg)
		}
	}
	check("main:Fichiers", "b.txt=TWO", "kept.txt=kept", "renamed/", "renamed/a.txt=one")
	rpc(t, "operations/deletefile", `{"fs":"main:Fichiers","remote":"kept.txt"}`)

	// The copies must survive if the source is gone.
	if err := os.RemoveAll(dir + "/main/MesDrives"); err != nil {
		t.Fatal(err)
	}
	if err := mirror("copy"); err == nil {
		t.Fatal("mirrored a deleted folder")
	}
	check("copy:Fichiers", "b.txt=TWO", "renamed/", "renamed/a.txt=one")

	// Only old folders with a date are deleted from the trash.
	for _, name := range []string{"2026-11-01", "2026-11-26", "important"} {
		rpc(t, "operations/mkdir", fmt.Sprintf(`{"fs":"copy:Corbeille","remote":%q}`, name))
	}
	if !transfer.PurgeTrash("copy:Corbeille", "2026-11-26", &rbErr) {
		t.Fatal(rbErr.Msg)
	}
	check("copy:Corbeille", "2026-11-26/", "2026-12-26/", "2026-12-26/b.txt=two", "important/")
	if !transfer.PurgeTrash("plain:nothing", "2026-11-26", &rbErr) {
		t.Fatal(rbErr.Msg)
	}

	transfer.Cancel()
	if err := mirror("plain"); err == nil {
		t.Fatal("mirrored after cancelling")
	}
}
