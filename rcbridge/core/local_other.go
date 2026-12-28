// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build !windows

package core

import (
	"errors"
	"io/fs"
	"syscall"
)

func platformError(err error) clearError {
	switch {
	case errors.Is(err, syscall.ENOSPC):
		return errQuotaFull
	case errors.Is(err, syscall.ENAMETOOLONG):
		return "Ce nom est trop long."
	}
	return ""
}

func isOtherVolume(err error) bool { return errors.Is(err, syscall.EXDEV) }

// Android and Linux don't tell when a file was created.
func fileDetails(fs.FileInfo) (hidden bool, created int64) { return false, 0 }
