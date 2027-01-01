// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Crops and turns photos. The result is always a new file next to the old one.

// Android returns photos that only it can read in this size.
const (
	maxPhotoSide  = 12000
	editedQuality = 93
	editDir       = "retouche"
)

var errEditPhoto = errors.New("Cette photo ne peut pas être modifiée.")

// Relative to the size of the photo after it was turned and mirrored.
type photoCrop struct{ X, Y, Width, Height float64 }

type photoChange struct {
	ID string
	// Clockwise, and before it is mirrored.
	Turns  int
	Mirror bool
	Crop   photoCrop
}

// How to get from a pixel of the new photo to one of the old photo: every row has
// the factors for x and y. There are only eight of them.
type turning [2][2]int

var (
	quarterTurn  = turning{{0, 1}, {-1, 0}}
	mirroring    = turning{{-1, 0}, {0, 1}}
	exifTurnings = [9]turning{
		{{1, 0}, {0, 1}},
		{{1, 0}, {0, 1}}, mirroring, {{-1, 0}, {0, -1}}, {{1, 0}, {0, -1}},
		{{0, 1}, {1, 0}}, quarterTurn, {{0, -1}, {-1, 0}}, {{0, -1}, {1, 0}},
	}
)

// The new one happens after the old one.
func (t turning) then(next turning) (result turning) {
	for row := range 2 {
		for column := range 2 {
			result[row][column] = t[row][0]*next[0][column] + t[row][1]*next[1][column]
		}
	}
	return result
}

func (t turning) swaps() bool { return t[0][0] == 0 }

// The size after turning.
func (t turning) size(width, height int) (int, int) {
	if t.swaps() {
		return height, width
	}
	return width, height
}

// The pixel 0, 0 of the new photo.
func (t turning) origin(width, height int) (x int, y int) {
	if t[0][0]+t[0][1] < 0 {
		x = width - 1
	}
	if t[1][0]+t[1][1] < 0 {
		y = height - 1
	}
	return x, y
}

// Copy pixels, which can have several bytes. Width and height are the ones of the
// source.
func (t turning) copy(target []byte, targetStride int, source []byte, stride int, width, height int, size int) {
	w, h := t.size(width, height)
	x0, y0 := t.origin(width, height)
	stepX := t[0][0]*size + t[1][0]*stride
	stepY := t[0][1]*size + t[1][1]*stride
	parallelRows(h, func(y int) {
		from := x0*size + y0*stride + y*stepY
		to := y * targetStride
		if size == 1 {
			for range w {
				target[to] = source[from]
				to++
				from += stepX
			}
			return
		}
		for range w {
			copy(target[to:to+size], source[from:from+size])
			to += size
			from += stepX
		}
	})
}

// Which part of the source is wanted.
func (c photoCrop) in(t turning, width, height int) (image.Rectangle, error) {
	for _, value := range []float64{c.X, c.Y, c.Width, c.Height} {
		if math.IsNaN(value) || value < 0 || value > 1 {
			return image.Rectangle{}, errEditPhoto
		}
	}
	w, h := t.size(width, height)
	left, right := int(math.Round(c.X*float64(w))), int(math.Round((c.X+c.Width)*float64(w)))
	top, bottom := int(math.Round(c.Y*float64(h))), int(math.Round((c.Y+c.Height)*float64(h)))
	left, top = min(left, w-1), min(top, h-1)
	right, bottom = max(left+1, min(right, w)), max(top+1, min(bottom, h))

	x0, y0 := t.origin(width, height)
	corner := func(x, y int) image.Point {
		return image.Pt(x0+t[0][0]*x+t[0][1]*y, y0+t[1][0]*x+t[1][1]*y)
	}
	a, b := corner(left, top), corner(right-1, bottom-1)
	return image.Rect(min(a.X, b.X), min(a.Y, b.Y), max(a.X, b.X)+1, max(a.Y, b.Y)+1), nil
}

func isOpaque(source image.Image) bool {
	opaque, ok := source.(interface{ Opaque() bool })
	return ok && opaque.Opaque()
}

// Returns the wanted part in the right direction.
func cropImage(source image.Image, t turning, part image.Rectangle) image.Image {
	part = part.Add(source.Bounds().Min)
	// Photos keep their colors exactly like they are stored. This also needs much
	// less memory.
	if photo, ok := source.(*image.YCbCr); ok {
		ratio := photo.SubsampleRatio
		if t.swaps() {
			switch ratio {
			case image.YCbCrSubsampleRatio422:
				ratio = image.YCbCrSubsampleRatio440
			case image.YCbCrSubsampleRatio440:
				ratio = image.YCbCrSubsampleRatio422
			}
		}
		if ratio != image.YCbCrSubsampleRatio410 && ratio != image.YCbCrSubsampleRatio411 {
			// Several pixels share a color.
			part.Min.X &^= 1
			part.Min.Y &^= 1
			w, h := t.size(part.Dx(), part.Dy())
			target := image.NewYCbCr(image.Rect(0, 0, w, h), ratio)
			t.copy(target.Y, target.YStride, photo.Y[photo.YOffset(part.Min.X, part.Min.Y):], photo.YStride, part.Dx(), part.Dy(), 1)

			cw, ch := target.CStride, len(target.Cb)/target.CStride
			cw, ch = t.size(cw, ch)
			start := photo.COffset(part.Min.X, part.Min.Y)
			t.copy(target.Cb, target.CStride, photo.Cb[start:], photo.CStride, cw, ch, 1)
			t.copy(target.Cr, target.CStride, photo.Cr[start:], photo.CStride, cw, ch, 1)
			return target
		}
	}

	straight := image.NewNRGBA(image.Rect(0, 0, part.Dx(), part.Dy()))
	draw.Draw(straight, straight.Bounds(), source, part.Min, draw.Src)
	w, h := t.size(part.Dx(), part.Dy())
	target := image.NewNRGBA(image.Rect(0, 0, w, h))
	t.copy(target.Pix, target.Stride, straight.Pix, straight.Stride, part.Dx(), part.Dy(), 4)
	return target
}

// What a JPEG file says about the photo: when and where it was taken, and the
// meaning of its colors.
func photoDetails(data []byte) (exif []byte, colors [][]byte) {
	if len(data) < 4 || data[0] != 0xff || data[1] != 0xd8 {
		return nil, nil
	}
	for pos := 2; pos+4 <= len(data) && data[pos] == 0xff; {
		end := pos + 2 + int(binary.BigEndian.Uint16(data[pos+2:]))
		if data[pos+1] == 0xda || end < pos+4 || end > len(data) {
			break
		}
		content := data[pos+4 : end]
		if data[pos+1] == 0xe1 && exif == nil && bytes.HasPrefix(content, exifPrefix) {
			exif = bytes.Clone(content)
		} else if data[pos+1] == 0xe2 && bytes.HasPrefix(content, []byte("ICC_PROFILE\x00")) {
			colors = append(colors, content)
		}
		pos = end
	}
	return exif, colors
}

var exifPrefix = []byte("Exif\x00\x00")

// The new photo is already upright, and its small preview would show the old one.
func straightenExif(exif []byte) {
	data := exif[len(exifPrefix):]
	if len(data) < 8 {
		return
	}
	var order binary.ByteOrder = binary.BigEndian
	if data[0] == 'I' {
		order = binary.LittleEndian
	}
	start := uint64(order.Uint32(data[4:]))
	if start+2 > uint64(len(data)) {
		return
	}
	end := start + 2 + uint64(order.Uint16(data[start:]))*12
	if end+4 > uint64(len(data)) {
		return
	}
	for entry := start + 2; entry < end; entry += 12 {
		if order.Uint16(data[entry:]) == 0x0112 {
			order.PutUint16(data[entry+8:], 1)
		}
	}
	order.PutUint32(data[end:], 0)
}

// Only the date, for photos whose details can't be copied.
func dateExif(taken time.Time) []byte {
	data := append([]byte{}, exifPrefix...)
	data = append(data, "MM\x00*\x00\x00\x00\x08"...)
	add := func(tag uint16, kind uint16, count uint32, value uint32) {
		// Every directory has a single entry and no next one.
		data = binary.BigEndian.AppendUint16(data, 1)
		data = binary.BigEndian.AppendUint16(data, tag)
		data = binary.BigEndian.AppendUint16(data, kind)
		data = binary.BigEndian.AppendUint32(data, count)
		data = binary.BigEndian.AppendUint32(data, value)
		data = binary.BigEndian.AppendUint32(data, 0)
	}
	add(0x8769, 4, 1, 26)
	add(0x9003, 2, 20, 44)
	return append(append(data, taken.Format("2006:01:02 15:04:05")...), 0)
}

func encodePhoto(photo image.Image, exif []byte, colors [][]byte) ([]byte, error) {
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, photo, &jpeg.Options{Quality: editedQuality}); err != nil {
		return nil, err
	}
	output := bytes.NewBuffer([]byte{0xff, 0xd8})
	add := func(marker byte, content []byte) {
		if len(content) > 0 && len(content) <= math.MaxUint16-2 {
			output.Write([]byte{0xff, marker})
			binary.Write(output, binary.BigEndian, uint16(len(content)+2))
			output.Write(content)
		}
	}
	add(0xe1, exif)
	for _, part := range colors {
		add(0xe2, part)
	}
	output.Write(encoded.Bytes()[2:])
	return output.Bytes(), nil
}

// Returns the new photo and the type of its file.
func (a *App) changedPhoto(p photoChange) ([]byte, string, error) {
	data, err := a.readImage(context.Background(), p.ID)
	if err != nil {
		return nil, "", tooLarge(err)
	}
	exif, colors := photoDetails(data)
	turns := exifTurnings[orientation(data)]
	source, err := decodeImage(data)
	if err != nil {
		// Android knows more types. It has already turned the photo.
		picture, err := a.picture(p.ID, maxPhotoSide)
		if err != nil {
			return nil, "", errEditPhoto
		}
		if source, err = decodeImage(picture.Data); err != nil {
			return nil, "", errEditPhoto
		}
		exif, colors = photoDetails(picture.Data)
		turns = exifTurnings[1]
	}
	isPNG := bytes.HasPrefix(data, []byte("\x89PNG"))
	data = nil

	for range (p.Turns%4 + 4) % 4 {
		turns = turns.then(quarterTurn)
	}
	if p.Mirror {
		turns = turns.then(mirroring)
	}
	part, err := p.Crop.in(turns, source.Bounds().Dx(), source.Bounds().Dy())
	if err != nil {
		return nil, "", err
	}
	photo := cropImage(source, turns, part)

	if isPNG || !isOpaque(photo) {
		var output bytes.Buffer
		err := png.Encode(&output, photo)
		return output.Bytes(), ".png", err
	}
	if exif != nil {
		straightenExif(exif)
	} else if taken, err := a.readTaken(context.Background(), p.ID, a.zone()); err == nil && taken > 0 {
		exif = dateExif(time.UnixMilli(taken).In(a.zone()))
	}
	output, err := encodePhoto(photo, exif, colors)
	return output, ".jpg", err
}

const editedSuffix = " (modifiée)"

func editedName(name string, kind string) string {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	old := strings.ToLower(filepath.Ext(name))
	if kind == ".jpg" && (old == ".jpeg" || old == ".jfif") {
		kind = old
	}
	return strings.TrimSuffix(base, editedSuffix) + editedSuffix + kind
}

// Save a changed copy of a photo in the same folder.
func (a *App) editPhoto(p photoChange) (any, error) {
	if isRoot(p.ID) {
		return nil, errName
	}
	a.host.Working("transfer", true)
	defer a.host.Working("transfer", false)

	item, err := a.statNow(p.ID)
	if err != nil {
		return nil, err
	}
	data, kind, err := a.changedPhoto(p)
	if err != nil {
		return nil, err
	}

	base := filepath.Join(a.dir, editDir)
	if err := os.MkdirAll(base, 0o700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(base, "")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, editedName(nameOf(p.ID), kind))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return nil, err
	}
	// It belongs next to the old one in every list.
	if item.Modified > 0 {
		setModified(path, item.Modified)
	}

	target := parentID(p.ID)
	id, err := a.saveInto(path, target, keepBoth)
	if err != nil {
		return nil, err
	}
	return params{"id": id, "name": nameOf(id), "size": len(data), "modified": item.Modified, "parent": target}, nil
}
