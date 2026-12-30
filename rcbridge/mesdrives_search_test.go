// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package rcbridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/FilenCloudDienste/filen-sdk-go/filen/types"
	"github.com/rclone/rclone/backend/crypt"
	"github.com/rclone/rclone/backend/filen"
	"github.com/rclone/rclone/backend/kdrive"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config"
	"github.com/rclone/rclone/lib/rest"
	drivev3 "google.golang.org/api/drive/v3"
)

func TestSearch(t *testing.T) {
	dir := t.TempDir()
	if err := config.SetConfigPath(dir + "/rclone.conf"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"cloud/Photos/Été 2024/plage.jpg",
		"cloud/Photos/ete.txt",
		"cloud/.cache/été.txt",
		"cloud/Coffre/été illisible",
		"cloud/Coffre 2/été.txt",
		"phone/Download/Facture ÉTÉ.pdf",
	} {
		if err := os.MkdirAll(dir+"/"+name[:strings.LastIndexByte(name, '/')], 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir+"/"+name, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rpc(t, "config/create", fmt.Sprintf(
		`{"name":"cloud","type":"alias","parameters":{"remote":%q},"opt":{"nonInteractive":true}}`,
		dir+"/cloud"))

	var rbErr RbError
	search := RbNewSearch()
	search.Exclude("cloud:Coffre")
	if !search.LoadRemote(1, "cloud:", &rbErr) || !search.LoadLocal(2, dir+"/phone", &rbErr) {
		t.Fatal(rbErr.Msg)
	}
	search.Add(3, "content://x/été", "content://x", "été", true, -1, 0, false)
	search.Add(3, "content://x/été", "content://x", "été", true, -1, 0, false)

	find := func(query string, hidden bool) (docs []string) {
		result := search.Find(query, hidden, 100)
		if result.Total != result.Size() {
			t.Fatalf("total %d, size %d", result.Total, result.Size())
		}
		for i := range result.Size() {
			docs = append(docs, strings.TrimPrefix(result.Get(i).Doc, dir))
		}
		slices.Sort(docs)
		return
	}
	check := func(got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	}

	check(find("ETE", false), "/phone/Download/Facture ÉTÉ.pdf", "cloud:Coffre 2/été.txt",
		"cloud:Photos/ete.txt", "cloud:Photos/Été 2024", "content://x/été")
	check(find("été .txt", true), "cloud:.cache/été.txt", "cloud:Coffre 2/été.txt", "cloud:Photos/ete.txt")
	check(find("pdf facture", false), "/phone/Download/Facture ÉTÉ.pdf")
	check(find(" ", true))

	item := search.Find("plage", false, 1).Get(0)
	if item.Place != 1 || item.Parent != "cloud:Photos/Été 2024" || item.Name != "plage.jpg" ||
		item.IsDir || item.Size != 4 || time.Since(time.UnixMilli(item.ModTime)) > time.Hour {
		t.Fatalf("%+v", item)
	}
	if item := search.Find("photos", false, 1).Get(0); item.Parent != "cloud:" || !item.IsDir {
		t.Fatalf("%+v", item)
	}
	if result := search.Find("ete", false, 2); result.Total != 5 || result.Size() != 2 {
		t.Fatalf("total %d, size %d", result.Total, result.Size())
	}

	// The newest ones come first.
	for i, name := range []string{"a.JPG", "b.txt", "c.png", ".d.png"} {
		search.Add(3, "content://y/"+name, "content://y", name, false, 1, time.Now().UnixMilli()+int64(i+1)*1e6, false)
	}
	newest := search.FindTypes([]string{"jpg", "png"}, false, 2)
	if newest.Total != 3 || newest.Size() != 2 || newest.Get(0).Name != "c.png" || newest.Get(1).Name != "a.JPG" {
		t.Fatalf("total %d, size %d", newest.Total, newest.Size())
	}

	search.Remove("cloud:Photos")
	check(find("ete", false), "/phone/Download/Facture ÉTÉ.pdf", "cloud:Coffre 2/été.txt", "content://x/été")

	// Searching in a hidden folder must show what's in there.
	inside := RbNewSearch()
	if !inside.LoadRemote(1, "cloud:.cache", &rbErr) {
		t.Fatal(rbErr.Msg)
	}
	if inside.Find("ete", false, 10).Total != 1 {
		t.Fatal("not found in hidden folder")
	}

	if inside.LoadRemote(1, "cloud:missing", &rbErr) || inside.LoadLocal(1, dir+"/missing", &rbErr) {
		t.Fatal("loaded missing folder")
	}
	search.Cancel()
	if search.LoadRemote(1, "cloud:", &rbErr) || search.LoadLocal(1, dir, &rbErr) {
		t.Fatal("loaded after cancelling")
	}
}

func setPrivateField[T any](t *testing.T, object any, name string, value *T) {
	t.Helper()
	field := reflect.ValueOf(object).Elem().FieldByName(name)
	reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem().Set(reflect.ValueOf(value))
	if privateField[T](object, name) != value {
		t.Fatalf("field %s is not readable", name)
	}
}

func createdNames(t *testing.T, doc string) map[string]string {
	t.Helper()
	var rbErr RbError
	list := RbDocListCreated(doc, &rbErr)
	if list == nil {
		t.Fatal(rbErr.Msg)
	}
	result := map[string]string{}
	for i := range list.Size() {
		result[list.Get(i).Doc] = time.UnixMilli(list.Get(i).Time).UTC().Format(time.DateOnly)
	}
	return result
}

func TestCreatedGoogleDrive(t *testing.T) {
	dir := t.TempDir()
	if err := config.SetConfigPath(dir + "/rclone.conf"); err != nil {
		t.Fatal(err)
	}
	rpc(t, "config/create", `{"name":"gdc","type":"drive","parameters":{"scope":"drive","root_folder_id":"ROOT",
		"token":"{\"access_token\":\"x\",\"expiry\":\"2099-01-01T00:00:00Z\"}"},"opt":{"nonInteractive":true}}`)
	rpc(t, "config/create", `{"name":"gdcrypt","type":"crypt","parameters":{"remote":"gdc:",
		"password":"a","password2":"b"},"opt":{"nonInteractive":true,"obscure":true}}`)

	const folder = "application/vnd.google-apps.folder"
	children := map[string][]*drivev3.File{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		list := drivev3.FileList{}
		for id, files := range children {
			if strings.Contains(r.FormValue("q"), "'"+id+"' in parents") {
				list.Files = append(list.Files, files...)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(list)
	}))
	defer server.Close()

	f, err := getFs("gdc:")
	if err != nil {
		t.Fatal(err)
	}
	privateField[drivev3.Service](f, "svc").BasePath = server.URL + "/"

	wrapper, err := getFs("gdcrypt:")
	if err != nil {
		t.Fatal(err)
	}
	encrypt := wrapper.(*crypt.Fs).EncryptFileName
	file := func(id string, parent string, name string, mimeType string, created string) {
		children[parent] = append(children[parent], &drivev3.File{
			Id: id, Name: name, MimeType: mimeType, Parents: []string{parent}, Size: 40,
			Md5Checksum: "0123", CreatedTime: created + "T10:00:00Z", ModifiedTime: "2026-01-01T00:00:00Z",
		})
	}
	file("DIR", "ROOT", encrypt("Photos"), folder, "2020-01-02")
	file("A", "ROOT", encrypt("a.txt"), "text/plain", "2021-02-03")
	file("B", "DIR", encrypt("b.txt"), "text/plain", "2022-03-04")

	if got := createdNames(t, "gdcrypt:"); fmt.Sprint(got) !=
		"map[gdcrypt:Photos:2020-01-02 gdcrypt:a.txt:2021-02-03]" {
		t.Fatal(got)
	}
	if got := createdNames(t, "gdcrypt:Photos"); fmt.Sprint(got) != "map[gdcrypt:Photos/b.txt:2022-03-04]" {
		t.Fatal(got)
	}
}

func TestCreatedKdrive(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/3/drive/123/files/5/files" {
			w.WriteHeader(http.StatusNotFound)
		} else if r.FormValue("cursor") == "" {
			fmt.Fprint(w, `{"result":"success","data":[{"id":7,"created_at":1600000000},{"id":8,"created_at":null}],
				"has_more":true,"cursor":"next"}`)
		} else {
			fmt.Fprint(w, `{"result":"success","data":[{"id":9,"created_at":1700000000}],"has_more":false}`)
		}
	}))
	defer server.Close()

	f := &kdrive.Fs{}
	setPrivateField(t, f, "srv", rest.NewClient(server.Client()).SetRoot(server.URL))
	got := map[string]int64{}
	err := kdriveCreated(context.Background(), f, "123", "5", func(id string, created time.Time) {
		got[id] = created.Unix()
	})
	if err != nil || fmt.Sprint(got) != "map[7:1600000000 9:1700000000]" {
		t.Fatal(got, err)
	}
	if reflect.TypeFor[kdrive.Fs]().NumField() == 0 {
		t.Fatal("no fields")
	}
	if field, ok := reflect.TypeFor[kdrive.Fs]().FieldByName("dirCache"); !ok || !strings.HasSuffix(field.Type.String(), "dircache.DirCache") {
		t.Fatal("no directory cache")
	}
}

func TestCreatedFilen(t *testing.T) {
	created := time.Unix(1_600_000_000, 0)
	file := &types.File{}
	file.Created = created
	object := &filen.Object{}
	setPrivateField(t, object, "file", file)

	var entry fs.DirEntry = object
	if got := filenCreated(context.Background(), entry); !got.Equal(created) {
		t.Fatal(got)
	}
}
