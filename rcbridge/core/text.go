// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"errors"
	"syscall"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

func tooLarge(err error) error {
	if errors.Is(err, syscall.EFBIG) {
		return errTooLarge
	}
	return err
}

func decodeUTF16(data []byte, bigEndian bool) string {
	order := unicode.LittleEndian
	if bigEndian {
		order = unicode.BigEndian
	}
	text, _ := unicode.UTF16(order, unicode.IgnoreBOM).NewDecoder().Bytes(data)
	return string(text)
}

func decodeWindows1252(data []byte) string {
	text, _ := charmap.Windows1252.NewDecoder().Bytes(data)
	return string(text)
}
