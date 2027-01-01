// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"rcbridge"
)

// Finds out when a photo or a video was taken. The date of the file changes when
// it is copied by some apps or when it is edited.

// Cameras and messengers use names like these: IMG_20240503_142233.jpg,
// PXL_20240503_142233123.jpg, IMG-20240503-WA0001.jpg,
// Screenshot_2024-05-03-14-22-33.png, WhatsApp Image 2024-05-03 at 14.22.33.jpeg.
var dateInName = regexp.MustCompile(
	`(?:^|[^0-9])((?:19|20)[0-9]{2})([-_.]?)(0[1-9]|1[0-2])([-_.]?)(0[1-9]|[12][0-9]|3[01])` +
		`(?:(?:[-_. T]{1,3}|[ _](?:at|à)[ _])([01][0-9]|2[0-3])[-_.h:]?([0-5][0-9])[-_.m:]?([0-5][0-9])[0-9]{0,3})?(?:[^0-9]|$)`)

// Cameras without a valid clock use dates like 1980 or 2000-01-01.
func isPlausibleDate(t time.Time) bool {
	return t.Year() >= 1990 && t.Before(time.Now().Add(48*time.Hour)) &&
		!(t.YearDay() == 1 && t.Year()%10 == 0 && t.Hour() == 0 && t.Minute() == 0)
}

// Returns 0 if there is no date in the name.
func takenFromName(name string, modified int64, zone *time.Location) int64 {
	m := dateInName.FindStringSubmatch(name)
	// "2024-0503" is something else.
	if m == nil || m[2] != m[4] {
		return 0
	}
	number := func(text string) int {
		n, _ := strconv.Atoi(text)
		return n
	}
	year, month, day := number(m[1]), time.Month(number(m[3])), number(m[5])
	if m[6] == "" {
		// The date of the file also has a time.
		if file := time.UnixMilli(modified).In(zone); modified > 0 {
			if y, m, d := file.Date(); y == year && m == month && d == day {
				return modified
			}
		}
	}
	hour := 12
	if m[6] != "" {
		hour = number(m[6])
	}
	t := time.Date(year, month, day, hour, number(m[7]), number(m[8]), 0, zone)
	if t.Day() != day || !isPlausibleDate(t) {
		return 0
	}
	return t.UnixMilli()
}

var errNoDate = io.ErrUnexpectedEOF

// Reads the beginning only once because most of what is needed is there.
type cachedReader struct {
	in    io.ReaderAt
	start []byte
	err   error
}

func newCachedReader(in io.ReaderAt, size int) (*cachedReader, error) {
	start := make([]byte, size)
	n, err := in.ReadAt(start, 0)
	if err != nil && err != io.EOF {
		return nil, err
	}
	return &cachedReader{in: in, start: start[:n]}, nil
}

func (r *cachedReader) bytes(off int64, size int) ([]byte, error) {
	if off < 0 || size < 0 || size > 1<<20 {
		return nil, errNoDate
	}
	if off+int64(size) <= int64(len(r.start)) {
		return r.start[off : off+int64(size)], nil
	}
	data := make([]byte, size)
	n, err := r.in.ReadAt(data, off)
	if n == size {
		return data, nil
	}
	if err != nil && err != io.EOF {
		// Maybe the connection was lost, so the date isn't known to be missing.
		r.err = err
	}
	return nil, errNoDate
}

// Returns 0 if there is no date in the file. Errors are only returned if it
// couldn't be read.
func takenFromFile(in io.ReaderAt, zone *time.Location) (int64, error) {
	r, err := newCachedReader(in, 64*1024)
	if err != nil {
		return 0, err
	}
	t, err := readTaken(r, zone)
	if r.err != nil {
		return 0, r.err
	}
	if err != nil || !isPlausibleDate(t) {
		return 0, nil
	}
	return t.UnixMilli(), nil
}

func readTaken(r *cachedReader, zone *time.Location) (time.Time, error) {
	head, err := r.bytes(0, 12)
	switch {
	case err != nil:
		return time.Time{}, err
	case head[0] == 0xff && head[1] == 0xd8:
		return takenFromJPEG(r, zone)
	case bytes.HasPrefix(head, []byte("II*\x00")), bytes.HasPrefix(head, []byte("MM\x00*")):
		// Most raw formats are TIFF files.
		return takenFromTIFF(r, 0, zone)
	case bytes.HasPrefix(head, []byte("\x89PNG")):
		return takenFromChunks(r, 8, 0, binary.BigEndian, "eXIf", zone)
	case bytes.HasPrefix(head, []byte("RIFF")) && string(head[8:]) == "WEBP":
		return takenFromChunks(r, 12, 1, binary.LittleEndian, "EXIF", zone)
	case string(head[4:8]) == "ftyp":
		return takenFromBoxes(r, zone)
	}
	return time.Time{}, errNoDate
}

func takenFromJPEG(r *cachedReader, zone *time.Location) (time.Time, error) {
	pos := int64(2)
	for range 30 {
		segment, err := r.bytes(pos, 10)
		if err != nil || segment[0] != 0xff || segment[1] == 0xda {
			break
		}
		if segment[1] == 0xe1 && string(segment[4:]) == "Exif\x00\x00" {
			return takenFromTIFF(r, pos+10, zone)
		}
		pos += 2 + int64(binary.BigEndian.Uint16(segment[2:]))
	}
	return time.Time{}, errNoDate
}

// The chunks of PNG have a checksum at the end, and the ones of WebP have the
// type first and an even size.
func takenFromChunks(r *cachedReader, pos int64, typeFirst int, order binary.ByteOrder, wanted string, zone *time.Location) (time.Time, error) {
	for range 100 {
		chunk, err := r.bytes(pos, 8)
		if err != nil {
			break
		}
		kind, length := string(chunk[4:]), int64(order.Uint32(chunk))
		if typeFirst == 1 {
			kind, length = string(chunk[:4]), int64(order.Uint32(chunk[4:]))
		}
		if kind == wanted {
			if prefix, err := r.bytes(pos+8, 6); err == nil && string(prefix) == "Exif\x00\x00" {
				return takenFromTIFF(r, pos+14, zone)
			}
			return takenFromTIFF(r, pos+8, zone)
		}
		if pos += 8 + length; typeFirst == 1 {
			pos += length % 2
		} else {
			pos += 4
		}
	}
	return time.Time{}, errNoDate
}

// The Exif data of all formats is a small TIFF file.
func takenFromTIFF(r *cachedReader, base int64, zone *time.Location) (time.Time, error) {
	head, err := r.bytes(base, 8)
	if err != nil {
		return time.Time{}, err
	}
	var order binary.ByteOrder = binary.BigEndian
	if head[0] == 'I' {
		order = binary.LittleEndian
	}

	// The type and the count aren't needed.
	read := func(start int64) (map[uint16]uint32, map[uint16]int64) {
		values, positions := map[uint16]uint32{}, map[uint16]int64{}
		count, err := r.bytes(base+start, 2)
		if err != nil {
			return values, positions
		}
		size := int(min(order.Uint16(count), 500))
		entries, err := r.bytes(base+start+2, size*12)
		if err != nil {
			return values, positions
		}
		for i := range size {
			tag := order.Uint16(entries[i*12:])
			values[tag] = order.Uint32(entries[i*12+8:])
			positions[tag] = base + start + 2 + int64(i)*12 + 8
		}
		return values, positions
	}
	main, _ := read(int64(order.Uint32(head[4:])))
	exif, positions := read(int64(main[0x8769]))

	for _, tag := range []uint16{0x9003, 0x9004} {
		if exif[tag] == 0 {
			continue
		}
		text, err := r.bytes(base+int64(exif[tag]), 19)
		if err != nil {
			continue
		}
		// The time zone is newer than the other tags.
		if position := positions[0x9011]; position > 0 {
			if offset, err := r.bytes(base+int64(exif[0x9011]), 6); err == nil {
				if t, err := time.Parse("2006:01:02 15:04:05-07:00", string(text)+string(offset)); err == nil {
					return t.In(zone), nil
				}
			}
		}
		if t, err := time.ParseInLocation("2006:01:02 15:04:05", string(text), zone); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errNoDate
}

type mediaBox struct {
	kind string
	// Of the contents.
	start, end int64
}

func readBoxes(r *cachedReader, pos int64, end int64, visit func(mediaBox) bool) {
	for range 200 {
		if end >= 0 && pos+8 > end {
			return
		}
		head, err := r.bytes(pos, 8)
		if err != nil {
			return
		}
		size, start := int64(binary.BigEndian.Uint32(head)), pos+8
		if size == 1 {
			large, err := r.bytes(start, 8)
			if err != nil {
				return
			}
			size, start = int64(binary.BigEndian.Uint64(large)), start+8
		}
		if size == 0 && end >= 0 {
			size = end - pos
		}
		if size < start-pos || pos+size < pos {
			return
		}
		if !visit(mediaBox{string(head[4:]), start, pos + size}) {
			return
		}
		pos += size
	}
}

// Videos and the formats of newer phones.
func takenFromBoxes(r *cachedReader, zone *time.Location) (time.Time, error) {
	var t time.Time
	err := error(errNoDate)
	readBoxes(r, 0, -1, func(box mediaBox) bool {
		switch box.kind {
		case "meta":
			t, err = takenFromMeta(r, box, zone)
			return false
		case "moov":
			readBoxes(r, box.start, box.end, func(box mediaBox) bool {
				if box.kind != "mvhd" {
					return true
				}
				if data, readErr := r.bytes(box.start, 12); readErr == nil {
					seconds := int64(binary.BigEndian.Uint32(data[4:]))
					if data[0] == 1 {
						seconds = int64(binary.BigEndian.Uint64(data[4:]))
					}
					if seconds > 0 && seconds < 1<<33 {
						// This starts in 1904.
						t, err = time.Unix(seconds-2082844800, 0).In(zone), nil
					}
				}
				return false
			})
			return false
		}
		return true
	})
	return t, err
}

// Look for the Exif data of HEIC and AVIF files.
func takenFromMeta(r *cachedReader, meta mediaBox, zone *time.Location) (time.Time, error) {
	var id uint32
	var position int64
	boxes := map[string]mediaBox{}
	readBoxes(r, meta.start+4, meta.end, func(box mediaBox) bool {
		boxes[box.kind] = box
		return true
	})

	if info, ok := boxes["iinf"]; ok {
		start := info.start + 6
		if version, err := r.bytes(info.start, 1); err == nil && version[0] > 0 {
			start += 2
		}
		readBoxes(r, start, info.end, func(box mediaBox) bool {
			data, err := r.bytes(box.start, 14)
			if err != nil || box.kind != "infe" {
				return err == nil
			}
			item, kind := uint32(binary.BigEndian.Uint16(data[4:])), data[8:12]
			if data[0] == 3 {
				item, kind = binary.BigEndian.Uint32(data[4:]), data[10:14]
			}
			if string(kind) == "Exif" {
				id = item
			}
			return id == 0
		})
	}
	if table, ok := boxes["iloc"]; ok && id != 0 && table.end-table.start < 1<<20 {
		if data, err := r.bytes(table.start, int(table.end-table.start)); err == nil {
			position = itemPosition(data, id)
		}
	}
	if position <= 0 {
		return time.Time{}, errNoDate
	}
	skip, err := r.bytes(position, 4)
	if err != nil {
		return time.Time{}, err
	}
	return takenFromTIFF(r, position+4+int64(binary.BigEndian.Uint32(skip)), zone)
}

// Where an item of an image file is, or 0.
func itemPosition(data []byte, wanted uint32) int64 {
	failed := false
	pos := 0
	next := func(size int) int64 {
		if size == 0 || failed {
			return 0
		}
		if size < 0 || size > 8 || pos+size > len(data) {
			failed = true
			return 0
		}
		value := int64(0)
		for _, b := range data[pos : pos+size] {
			value = value<<8 | int64(b)
		}
		pos += size
		return value
	}

	version := next(1)
	next(3)
	sizes := next(2)
	offsetSize, lengthSize, baseSize, indexSize := int(sizes>>12), int(sizes>>8&15), int(sizes>>4&15), int(sizes&15)
	idSize := 2
	if version == 2 {
		idSize = 4
	}
	if version == 0 {
		indexSize = 0
	}
	count := next(idSize)
	for range min(count, 10000) {
		id, method := next(idSize), int64(0)
		if version > 0 {
			method = next(2) & 15
		}
		next(2)
		base := next(baseSize)
		for i := range next(2) {
			next(indexSize)
			offset := next(offsetSize)
			next(lengthSize)
			if failed {
				return 0
			}
			if uint32(id) == wanted && i == 0 {
				if method != 0 {
					return 0
				}
				return base + offset
			}
		}
		if failed {
			return 0
		}
	}
	return 0
}

// Get the date of a file, which costs one or two requests in a cloud.
func (a *App) readTaken(ctx context.Context, id string, zone *time.Location) (int64, error) {
	if isLocal(id) {
		file, err := openLocal(id)
		if err != nil {
			return 0, err
		}
		defer file.Close()
		return takenFromFile(file, zone)
	}
	reader, err := rcbridge.RbDocOpenParts(ctx, id)
	if err != nil {
		return 0, err
	}
	return takenFromFile(reader, zone)
}

// Copies get a number if there is already another file with the same name.
var copyCounter = regexp.MustCompile(` \([0-9]+\)(\.[^.]*)?$`)

func originalName(name string) string {
	return copyCounter.ReplaceAllString(strings.ToLower(name), "$1")
}
