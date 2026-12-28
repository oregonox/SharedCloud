// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package fakehost

import "errors"

// Only Android has documents.

func (d *Documents) OpenRead(string) (int, error) { return 0, errors.ErrUnsupported }

func (d *Documents) Create(string) (int, error) { return 0, errors.ErrUnsupported }
