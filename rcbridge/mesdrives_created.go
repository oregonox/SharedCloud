// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package rcbridge

import (
	"context"
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/FilenCloudDienste/filen-sdk-go/filen/types"
	"github.com/rclone/rclone/backend/drive"
	"github.com/rclone/rclone/backend/filen"
	"github.com/rclone/rclone/backend/kdrive"
	"github.com/rclone/rclone/backend/kdrive/api"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config"
	"github.com/rclone/rclone/fs/fspath"
	"github.com/rclone/rclone/fs/operations"
	"github.com/rclone/rclone/lib/dircache"
	"github.com/rclone/rclone/lib/rest"
	"github.com/rclone/rclone/vfs"
	drivev3 "google.golang.org/api/drive/v3"
)

type RbCreated struct {
	Doc  string
	Time int64
}

type RbCreatedList struct {
	items []RbCreated
}

func (l *RbCreatedList) Size() int {
	return len(l.items)
}

func (l *RbCreatedList) Get(index int) *RbCreated {
	return &l.items[index]
}

// Get a pointer in a private field of a backend. rclone knows when files were
// created, but it has no way for asking for it. This returns nil if there is no
// such field with this type anymore.
func privateField[T any](object any, name string) *T {
	value := reflect.ValueOf(object)
	if value.Kind() != reflect.Pointer || value.IsNil() || value.Elem().Kind() != reflect.Struct {
		return nil
	}

	field := value.Elem().FieldByName(name)
	if !field.IsValid() || field.Type() != reflect.TypeFor[*T]() {
		return nil
	}

	return (*T)(field.UnsafePointer())
}

// Google Drive returns shortcuts as two IDs.
func lastID(id string) string {
	return id[strings.LastIndexByte(id, '\t')+1:]
}

func firstID(id string) string {
	id, _, _ = strings.Cut(id, "\t")
	return id
}

func driveCreated(ctx context.Context, f *drive.Fs, dirID string, add func(string, time.Time)) error {
	query := fmt.Sprintf("'%s' in parents and trashed=false", strings.ReplaceAll(firstID(dirID), "'", `\'`))
	result, err := f.Command(ctx, "query", []string{query}, nil)
	if err != nil {
		return err
	}

	files, ok := result.([]*drivev3.File)
	if !ok {
		return fmt.Errorf("unexpected result: %T", result)
	}
	for _, file := range files {
		if created, err := time.Parse(time.RFC3339, file.CreatedTime); err == nil {
			add(file.Id, created)
		}
	}
	return nil
}

func kdriveCreated(ctx context.Context, f *kdrive.Fs, driveID string, dirID string, add func(string, time.Time)) error {
	client := privateField[rest.Client](f, "srv")
	if client == nil {
		return fs.ErrorNotImplemented
	}

	cursor := ""
	for {
		opts := rest.Opts{
			Method:     "GET",
			Path:       fmt.Sprintf("/3/drive/%s/files/%s/files", url.PathEscape(driveID), url.PathEscape(dirID)),
			Parameters: url.Values{"limit": {"1000"}},
		}
		if cursor != "" {
			opts.Parameters.Set("cursor", cursor)
		}

		var result api.SearchResult
		err := operations.Retry(ctx, f, 3, func() error {
			result = api.SearchResult{}
			_, err := client.CallJSON(ctx, &opts, nil, &result)
			return result.ResultStatus.Update(err)
		})
		if err != nil {
			return err
		}

		for _, item := range result.Data {
			if created := time.Time(item.CreatedAt); !created.IsZero() {
				add(strconv.Itoa(item.ID), created)
			}
		}

		if !result.HasMore || result.Cursor == "" {
			return nil
		}
		cursor = result.Cursor
	}
}

func filenCreated(ctx context.Context, entry fs.DirEntry) (created time.Time) {
	switch e := entry.(type) {
	case fs.Directory:
		// This is not the modification time for this backend.
		return e.ModTime(ctx)
	case fs.Object:
		if file := privateField[types.File](fs.UnWrapObject(e), "file"); file != nil {
			return file.Created
		}
	}
	return
}

func listCreated(ctx context.Context, doc string) (list *RbCreatedList, err error) {
	defer recoverAsError(&err)

	v, path, err := getVfsForDoc(doc)
	if err != nil {
		return nil, err
	}
	infos, err := readDir(v, path)
	if err != nil {
		return nil, err
	}

	list = &RbCreatedList{}
	add := func(name string, created time.Time) {
		if !created.IsZero() && created.Unix() > 0 {
			list.items = append(list.items, RbCreated{
				Doc:  fspath.JoinRootPath(doc, name),
				Time: created.UnixMilli(),
			})
		}
	}

	// The names may be encrypted, so use the IDs.
	names := map[string]string{}
	for _, info := range infos {
		node, ok := info.(vfs.Node)
		if !ok || node.DirEntry() == nil {
			continue
		}
		if ider, ok := node.DirEntry().(fs.IDer); ok && ider.ID() != "" {
			names[lastID(ider.ID())] = info.Name()
		}
	}
	addID := func(id string, created time.Time) {
		if name, ok := names[id]; ok {
			add(name, created)
		}
	}

	base := fs.UnWrapFs(v.Fs())

	getDirID := func() (string, error) {
		if path != "" {
			dir, err := v.Stat(path)
			if err != nil {
				return "", err
			}
			if ider, ok := dir.DirEntry().(fs.IDer); ok && ider.ID() != "" {
				return ider.ID(), nil
			}
			return "", fs.ErrorNotImplemented
		}

		cache := privateField[dircache.DirCache](base, "dirCache")
		if cache == nil {
			return "", fs.ErrorNotImplemented
		}
		return cache.RootID(ctx, false)
	}

	switch f := base.(type) {
	case *drive.Fs:
		id, err := getDirID()
		if err != nil {
			return nil, err
		}
		return list, driveCreated(ctx, f, id, addID)
	case *kdrive.Fs:
		id, err := getDirID()
		if err != nil {
			return nil, err
		}
		driveID, _ := config.FileGetValue(f.Name(), "drive_id")
		return list, kdriveCreated(ctx, f, driveID, id, addID)
	case *filen.Fs:
		for _, info := range infos {
			if node, ok := info.(vfs.Node); ok && node.DirEntry() != nil {
				add(info.Name(), filenCreated(ctx, node.DirEntry()))
			}
		}
	}

	return list, nil
}

// RbDocListCreated returns when the files in a folder were created. Files are
// missing in the list if this is not known.
func RbDocListCreated(doc string, errOut *RbError) *RbCreatedList {
	vfsUseLock.RLock()
	defer vfsUseLock.RUnlock()

	list, err := listCreated(context.Background(), doc)
	if err != nil {
		assignError(errOut, err, syscall.EIO)
		return nil
	}

	return list
}
