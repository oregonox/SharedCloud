// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// Additions for the core package, which works with paths and open files instead
// of file descriptors.
package rcbridge

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"syscall"
	"time"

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

	return t.UploadFrom(in, doc, 0)
}

// UploadFrom uploads an open file. If the modification time is 0, then the one
// of the file is used. The size of pipes is unknown.
func (t *RbTransfer) UploadFrom(in *os.File, doc string, modTimeMs int64) error {
	info, err := in.Stat()
	if err != nil {
		return err
	}

	size := info.Size()
	if !info.Mode().IsRegular() {
		size = -1
	}
	if modTimeMs == 0 {
		modTimeMs = info.ModTime().UnixMilli()
	}
	return t.upload(in, doc, size, modTimeMs)
}

// DownloadFile downloads to a new local file, which must not exist yet.
func (t *RbTransfer) DownloadFile(doc string, path string) error {
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}

	return t.DownloadTo(doc, out)
}

// DownloadTo downloads to an open file, which is always closed.
func (t *RbTransfer) DownloadTo(doc string, out *os.File) error {
	err := t.download(doc, out)
	if err == nil {
		err = SyncFile(out)
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

// SyncFile waits until everything is stored. Some errors, like a full disk, may
// only be reported here. This does nothing for pipes.
func SyncFile(file *os.File) error {
	if err := file.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) {
		return err
	}
	return nil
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

// RbDocWrite replaces a small file. Folders are created if they don't exist.
func RbDocWrite(ctx context.Context, doc string, data []byte) (err error) {
	defer recoverAsError(&err)

	f, path, err := getRootFsForDoc(doc)
	if err != nil {
		return err
	}
	in := io.NopCloser(bytes.NewReader(data))
	_, err = operations.RcatSize(ctx, f, path, in, int64(len(data)), time.Now(), nil)
	return err
}

// AsError turns a filled error into a normal one.
func (e *RbError) AsError() error {
	if e.Msg == "" && e.Code == 0 {
		return nil
	}
	return &CallError{Msg: e.Msg, Errno: syscall.Errno(e.Code)}
}

// CallError keeps the message and what kind of error it is.
type CallError struct {
	Msg   string
	Errno syscall.Errno
}

func (e *CallError) Error() string {
	return e.Msg
}

func (e *CallError) Unwrap() error {
	return e.Errno
}
