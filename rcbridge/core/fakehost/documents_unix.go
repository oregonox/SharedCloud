// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build !windows

package fakehost

import "syscall"

func (d *Documents) open(id string, flags int) (int, error) {
	path, err := d.path(id)
	if err != nil {
		return 0, err
	}
	return syscall.Open(path, flags|syscall.O_CLOEXEC, 0o600)
}

func (d *Documents) OpenRead(id string) (int, error) {
	return d.open(id, syscall.O_RDONLY)
}

func (d *Documents) Create(id string) (int, error) {
	return d.open(id, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL)
}
