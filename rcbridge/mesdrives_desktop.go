// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build !android

// Additions for the Windows app, which works with paths instead of file
// descriptors.
package rcbridge

import (
	"context"
	"io"
	"os"
	"syscall"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/operations"
)

// UploadFile uploads a local file. An existing file is replaced.
func (t *RbTransfer) UploadFile(path string, doc string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()

	info, err := in.Stat()
	if err != nil {
		return err
	}

	return t.upload(in, doc, info.Size(), info.ModTime().UnixMilli())
}

// DownloadFile downloads to a new local file, which must not exist yet.
func (t *RbTransfer) DownloadFile(doc string, path string) error {
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}

	err = t.download(doc, out)
	if err == nil {
		// Some errors, like a full disk, may only be reported here.
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

// RbFileInfo is the current state of a file in a cloud, without any caching.
type RbFileInfo struct {
	// This is negative if it is unknown, which is the case for Google Docs.
	Size    int64
	ModTime int64
}

// RbDocFileInfo returns fs.ErrorObjectNotFound if there is no such file.
func RbDocFileInfo(ctx context.Context, doc string) (info *RbFileInfo, err error) {
	defer recoverAsError(&err)

	f, path, err := getRootFsForDoc(doc)
	if err != nil {
		return nil, err
	}
	object, err := f.NewObject(ctx, path)
	if err != nil {
		return nil, err
	}

	return &RbFileInfo{Size: object.Size(), ModTime: object.ModTime(ctx).UnixMilli()}, nil
}

// RbDocRead returns the contents of a small file.
func RbDocRead(ctx context.Context, doc string, limit int64) (data []byte, err error) {
	defer recoverAsError(&err)

	f, path, err := getRootFsForDoc(doc)
	if err != nil {
		return nil, err
	}
	object, err := f.NewObject(ctx, path)
	if err != nil {
		return nil, err
	}
	if object.Size() > limit {
		return nil, syscall.EFBIG
	}

	in, err := operations.Open(ctx, object)
	if err != nil {
		return nil, err
	}
	defer fs.CheckClose(in, &err)

	data, err = io.ReadAll(io.LimitReader(in, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, syscall.EFBIG
	}
	return data, err
}

// AsError turns a filled error into a normal one.
func (e *RbError) AsError() error {
	if e.Msg == "" && e.Code == 0 {
		return nil
	}
	return &DesktopError{Msg: e.Msg, Errno: syscall.Errno(e.Code)}
}

// DesktopError keeps the message and what kind of error it is.
type DesktopError struct {
	Msg   string
	Errno syscall.Errno
}

func (e *DesktopError) Error() string {
	return e.Msg
}

func (e *DesktopError) Unwrap() error {
	return e.Errno
}
