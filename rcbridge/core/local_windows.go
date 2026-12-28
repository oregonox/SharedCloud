// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"errors"
	"io/fs"
	"syscall"
	"time"
)

const (
	errorNotSameDevice    = syscall.Errno(17)
	errorSharingViolation = syscall.Errno(32)
	errorLockViolation    = syscall.Errno(33)
	errorHandleDiskFull   = syscall.Errno(39)
	errorDiskFull         = syscall.Errno(112)
	errorFilenameTooLong  = syscall.Errno(206)
)

func platformError(err error) clearError {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return ""
	}
	switch errno {
	case errorSharingViolation, errorLockViolation:
		return errInUse
	case errorDiskFull, errorHandleDiskFull:
		return errQuotaFull
	case errorFilenameTooLong:
		return "Ce nom est trop long pour Windows."
	}
	return ""
}

func isOtherVolume(err error) bool {
	return errors.Is(err, errorNotSameDevice)
}

func fileDetails(info fs.FileInfo) (hidden bool, created int64) {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return false, 0
	}
	hidden = data.FileAttributes&(syscall.FILE_ATTRIBUTE_HIDDEN|syscall.FILE_ATTRIBUTE_SYSTEM) != 0
	return hidden, data.CreationTime.Nanoseconds() / int64(time.Millisecond)
}
