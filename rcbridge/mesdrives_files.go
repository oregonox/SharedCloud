// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package rcbridge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/accounting"
	"github.com/rclone/rclone/fs/fspath"
	"github.com/rclone/rclone/fs/hash"
	"github.com/rclone/rclone/fs/operations"
)

const uploadTries = 3

var transferCount atomic.Int64

// RbTransfer copies files between the device and the remotes. Unlike writing
// through the VFS, every function only returns once the file has completely
// arrived at the destination, so it is safe to delete the source afterwards.
type RbTransfer struct {
	ctx    context.Context
	cancel context.CancelFunc
	stats  *accounting.StatsInfo
}

// RbNewTransfer creates a transfer, which can be used for any number of files.
func RbNewTransfer() *RbTransfer {
	group := fmt.Sprintf("mesdrives-%d", transferCount.Add(1))
	ctx, cancel := context.WithCancel(accounting.WithStatsGroup(context.Background(), group))

	return &RbTransfer{
		ctx:    ctx,
		cancel: cancel,
		stats:  accounting.StatsGroup(ctx, group),
	}
}

// Cancel makes all current and future operations fail.
func (t *RbTransfer) Cancel() {
	t.cancel()
}

// Bytes returns how much was transferred so far, including failed attempts.
func (t *RbTransfer) Bytes() int64 {
	return t.stats.GetBytes()
}

// Return the root fs, which is cached, and the path of the document.
func getRootFsForDoc(doc string) (fs.Fs, string, error) {
	remote, path, err := fspath.SplitFs(doc)
	if err != nil {
		return nil, "", err
	} else if path == "" {
		return nil, "", fs.ErrorIsDir
	}

	f, err := getFs(remote)
	if err != nil {
		return nil, "", err
	}

	return f, path, nil
}

// Turn panics of backends into errors because they would kill the app.
func recoverAsError(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("unexpected failure: %v", r)
	}
}

func (t *RbTransfer) upload(in *os.File, doc string, size int64, modTimeMs int64) (err error) {
	defer recoverAsError(&err)

	f, path, err := getRootFsForDoc(doc)
	if err != nil {
		return err
	}

	// Pipes can only be read once.
	tries := uploadTries
	if _, err := in.Seek(0, io.SeekCurrent); err != nil {
		tries = 1
	}

	return operations.Retry(t.ctx, path, tries, func() error {
		if tries > 1 {
			if _, err := in.Seek(0, io.SeekStart); err != nil {
				return err
			}
		}

		// This verifies the size and the checksum, if the remote supports it.
		_, err := operations.RcatSize(
			t.ctx, f, path, io.NopCloser(in), size, time.UnixMilli(modTimeMs), nil)
		return err
	})
}

// Upload the contents of a file descriptor, which is always closed. An existing
// file is replaced. The size is negative if it is unknown.
func (t *RbTransfer) Upload(fd int, doc string, size int64, modTimeMs int64, errOut *RbError) bool {
	in := os.NewFile(uintptr(fd), "source")
	if in == nil {
		assignError(errOut, syscall.EBADF, syscall.EBADF)
		return false
	}
	defer in.Close()

	if err := t.upload(in, doc, size, modTimeMs); err != nil {
		assignError(errOut, err, syscall.EIO)
		return false
	}

	return true
}

func (t *RbTransfer) download(doc string, out io.Writer) (err error) {
	defer recoverAsError(&err)

	f, path, err := getRootFsForDoc(doc)
	if err != nil {
		return err
	}

	src, err := f.NewObject(t.ctx, path)
	if err != nil {
		return err
	}

	tr := t.stats.NewTransfer(src, nil)
	defer func() {
		tr.Done(t.ctx, err)
	}()

	hashType := src.Fs().Hashes().GetOne()
	hasher, err := hash.NewMultiHasherTypes(hash.NewHashSet(hashType))
	if err != nil {
		return err
	}

	// This resumes if the connection is interrupted.
	in, err := operations.Open(t.ctx, src)
	if err != nil {
		return err
	}
	acc := tr.Account(t.ctx, in)

	written, err := io.Copy(io.MultiWriter(out, hasher), acc)
	if closeErr := acc.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}

	// The size is unknown for some files, like Google Docs.
	if src.Size() >= 0 && src.Size() != written {
		return fmt.Errorf("corrupted on transfer: expected %d bytes, but received %d", src.Size(), written)
	}

	if hashType != hash.None {
		expected, err := src.Hash(t.ctx, hashType)
		if err != nil && !errors.Is(err, hash.ErrUnsupported) {
			return err
		}
		if !hash.Equals(expected, hasher.Sums()[hashType]) {
			return errors.New("corrupted on transfer: checksums differ")
		}
	}

	return nil
}

// Download a file to a file descriptor, which is always closed.
func (t *RbTransfer) Download(doc string, fd int, errOut *RbError) bool {
	out := os.NewFile(uintptr(fd), "target")
	if out == nil {
		assignError(errOut, syscall.EBADF, syscall.EBADF)
		return false
	}

	err := t.download(doc, out)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		assignError(errOut, err, syscall.EIO)
		return false
	}

	return true
}

func (t *RbTransfer) copyFile(sourceDoc string, targetDoc string) (err error) {
	defer recoverAsError(&err)

	sourceFs, sourcePath, err := getRootFsForDoc(sourceDoc)
	if err != nil {
		return err
	}
	targetFs, targetPath, err := getRootFsForDoc(targetDoc)
	if err != nil {
		return err
	}

	source, err := sourceFs.NewObject(t.ctx, sourcePath)
	if err != nil {
		return err
	}

	target, err := targetFs.NewObject(t.ctx, targetPath)
	if err == nil {
		// The same folder can be reachable through multiple remotes.
		if operations.SameObject(source, target) {
			return syscall.EINVAL
		}
	} else if errors.Is(err, fs.ErrorObjectNotFound) {
		target = nil
	} else {
		return err
	}

	_, err = operations.Copy(t.ctx, targetFs, target, targetPath, source)
	return err
}

// Copy a file from any remote to any remote. An existing file is replaced. This
// is done by the server if possible.
func (t *RbTransfer) Copy(sourceDoc string, targetDoc string, errOut *RbError) bool {
	if err := t.copyFile(sourceDoc, targetDoc); err != nil {
		assignError(errOut, err, syscall.EIO)
		return false
	}

	return true
}

// CopyTo copies a file to a fs that is not a part of the configuration. This
// returns the size of the copy.
func (t *RbTransfer) CopyTo(sourceDoc string, target fs.Fs, targetPath string) (size int64, err error) {
	defer recoverAsError(&err)

	sourceFs, sourcePath, err := getRootFsForDoc(sourceDoc)
	if err != nil {
		return 0, err
	}
	source, err := sourceFs.NewObject(t.ctx, sourcePath)
	if err != nil {
		return 0, err
	}
	object, err := operations.Copy(t.ctx, target, nil, targetPath, source)
	if err != nil {
		return 0, err
	}
	return object.Size(), nil
}

// Move a file or a directory within the same remote. The target must not exist.
func (t *RbTransfer) Move(sourceDoc string, targetDoc string, errOut *RbError) bool {
	return docCopyOrMove(t.ctx, sourceDoc, targetDoc, false, errOut)
}

// RbDocForgetDir ensures that the next listing of a directory is up to date.
// This is necessary after changing files without going through the VFS.
func RbDocForgetDir(doc string) {
	vfsUseLock.RLock()
	defer vfsUseLock.RUnlock()

	v, path, err := getVfsForDoc(doc)
	if err != nil {
		return
	}

	root, err := v.Root()
	if err != nil {
		return
	}

	root.ForgetPath(path, fs.EntryDirectory)
}
