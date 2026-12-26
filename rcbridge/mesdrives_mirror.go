// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package rcbridge

import (
	"context"
	"errors"
	"syscall"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/operations"
	"github.com/rclone/rclone/fs/sync"
)

const (
	mirrorTries     = 3
	mirrorTransfers = 2
)

// Fail early if a target is obviously too small, instead of filling it up.
func checkSpace(ctx context.Context, source fs.Fs, target fs.Fs) error {
	about := target.Features().About
	if about == nil {
		return nil
	}

	usage, err := about(ctx)
	if err != nil || usage == nil || usage.Free == nil {
		// Not all accounts report this. Running out of space is still an error.
		fs.Debugf(target, "Free space is unknown: %v", err)
		return nil
	}

	_, sourceSize, _, err := operations.Count(ctx, source)
	if err != nil {
		return err
	}
	_, targetSize, _, err := operations.Count(ctx, target)
	if err != nil && !errors.Is(err, fs.ErrorDirNotFound) {
		return err
	}

	if sourceSize-targetSize > *usage.Free {
		return syscall.ENOSPC
	}

	return nil
}

func (t *RbTransfer) mirror(source string, target string, trash string, space bool) (err error) {
	defer recoverAsError(&err)

	sourceFs, err := getFs(source)
	if err != nil {
		return err
	}
	targetFs, err := getFs(target)
	if err != nil {
		return err
	}

	// A source that vanished must never result in deleting the copies.
	if _, err := sourceFs.List(t.ctx, ""); err != nil {
		return err
	}

	if space {
		if err := checkSpace(t.ctx, sourceFs, targetFs); err != nil {
			return err
		}
	}

	ctx, ci := fs.AddConfig(t.ctx)
	// Everything that is replaced or deleted is kept in here. A few clouds can't
	// move files, so there is no trash in them.
	if operations.CanServerSideMove(targetFs) {
		ci.BackupDir = trash
	}
	ci.Transfers = mirrorTransfers
	// Renaming a folder should not upload everything in it again.
	ci.TrackRenames = true
	ci.TrackRenamesStrategy = "modtime,leaf"

	for try := 1; ; try++ {
		err = sync.Sync(ctx, targetFs, sourceFs, true)
		if err == nil || try == mirrorTries || t.ctx.Err() != nil {
			return err
		}
		// Otherwise, nothing would be deleted in the next try.
		t.stats.ResetErrors()
	}
}

func (t *RbTransfer) merge(source string, target string) (err error) {
	defer recoverAsError(&err)

	sourceFs, err := getFs(source)
	if err != nil {
		return err
	}
	targetFs, err := getFs(target)
	if err != nil {
		return err
	}

	if _, err := sourceFs.List(t.ctx, ""); errors.Is(err, fs.ErrorDirNotFound) {
		return nil
	} else if err != nil {
		return err
	}

	ctx, ci := fs.AddConfig(t.ctx)
	ci.IgnoreExisting = true
	ci.Transfers = mirrorTransfers

	return sync.CopyDir(ctx, targetFs, sourceFs, true)
}

// Merge copies everything that does not exist yet from one folder to another
// one. Nothing is changed if the source does not exist.
func (t *RbTransfer) Merge(source string, target string, errOut *RbError) bool {
	if err := t.merge(source, target); err != nil {
		assignError(errOut, err, syscall.EIO)
		return false
	}

	return true
}

// Mirror makes a folder in a remote identical to another folder. Files that are
// replaced or deleted are moved to the trash folder, which must be in the same
// remote as the target.
func (t *RbTransfer) Mirror(source string, target string, trash string, space bool, errOut *RbError) bool {
	if err := t.mirror(source, target, trash, space); err != nil {
		assignError(errOut, err, syscall.EIO)
		return false
	}

	return true
}

func (t *RbTransfer) purgeTrash(trash string, before string) (err error) {
	defer recoverAsError(&err)

	f, err := getFs(trash)
	if err != nil {
		return err
	}

	entries, err := f.List(t.ctx, "")
	if errors.Is(err, fs.ErrorDirNotFound) {
		return nil
	} else if err != nil {
		return err
	}

	for _, entry := range entries {
		dir, ok := entry.(fs.Directory)
		// Leave everything alone that does not look like a date.
		if !ok || len(dir.Remote()) != len(before) || dir.Remote() >= before || dir.Remote() < "2000" {
			continue
		}

		if err := operations.Purge(t.ctx, f, dir.Remote()); err != nil {
			return err
		}
	}

	return nil
}

// PurgeTrash deletes the folders in the trash that are older than a date. Their
// names must be dates like 2026-12-31.
func (t *RbTransfer) PurgeTrash(trash string, before string, errOut *RbError) bool {
	if err := t.purgeTrash(trash, before); err != nil {
		assignError(errOut, err, syscall.EIO)
		return false
	}

	return true
}
