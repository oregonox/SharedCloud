// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"

	"golang.org/x/image/draw"
	"golang.org/x/image/math/f64"
	_ "golang.org/x/image/webp"
)

// Large photos need a lot of memory while they are decoded.
const maxImagePixels = 120_000_000

var smallImages = make(chan struct{}, 3)

var errImage = errors.New("unsupported image")

// Pictures for hosts that can't create them.
func (a *App) smallImage(ctx context.Context, id string, size int) (*Resource, error) {
	if a.broken != "" || imageTypes[extension(nameOf(id))] == "" {
		return nil, errNotFound
	}
	select {
	case smallImages <- struct{}{}:
		defer func() { <-smallImages }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	data, err := a.readImage(ctx, id)
	if err != nil {
		return nil, err
	}
	return shrinkImage(data, size)
}

func decodeImage(data []byte) (image.Image, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width > maxImagePixels/config.Height {
		return nil, errImage
	}
	source, _, err := image.Decode(bytes.NewReader(data))
	return source, err
}

// Scale an image and rotate it like its Exif data says. Cameras don't rotate the
// photo, but only store how it has to be shown.
func upright(source image.Image, orientation int, scale float64) *image.RGBA {
	width, height := source.Bounds().Dx(), source.Bounds().Dy()
	w, h := max(1, int(float64(width)*scale)), max(1, int(float64(height)*scale))
	x, y := float64(w)/float64(width), float64(h)/float64(height)

	var matrix f64.Aff3
	fw, fh := float64(w), float64(h)
	switch orientation {
	case 2:
		matrix = f64.Aff3{-x, 0, fw, 0, y, 0}
	case 3:
		matrix = f64.Aff3{-x, 0, fw, 0, -y, fh}
	case 4:
		matrix = f64.Aff3{x, 0, 0, 0, -y, fh}
	case 5:
		matrix, w, h = f64.Aff3{0, y, 0, x, 0, 0}, h, w
	case 6:
		matrix, w, h = f64.Aff3{0, -y, fh, x, 0, 0}, h, w
	case 7:
		matrix, w, h = f64.Aff3{0, -y, fh, -x, 0, fw}, h, w
	case 8:
		matrix, w, h = f64.Aff3{0, y, 0, -x, 0, fw}, h, w
	default:
		matrix = f64.Aff3{x, 0, 0, 0, y, 0}
	}
	// The matrix expects that the source starts at 0.
	origin := source.Bounds().Min
	matrix[2] -= matrix[0]*float64(origin.X) + matrix[1]*float64(origin.Y)
	matrix[5] -= matrix[3]*float64(origin.X) + matrix[4]*float64(origin.Y)

	target := image.NewRGBA(image.Rect(0, 0, w, h))
	// This is much faster, but would skip pixels of the source otherwise.
	if scale > 0.6 {
		draw.ApproxBiLinear.Transform(target, matrix, source, source.Bounds(), draw.Src, nil)
	} else {
		draw.BiLinear.Transform(target, matrix, source, source.Bounds(), draw.Src, nil)
	}
	return target
}

// The shorter side gets the size because the pictures are shown as squares.
func shrinkImage(data []byte, size int) (*Resource, error) {
	source, err := decodeImage(data)
	if err != nil {
		return nil, err
	}
	width, height := source.Bounds().Dx(), source.Bounds().Dy()
	scale := min(1, float64(size)/float64(min(width, height)))
	// Panoramas would still be large.
	scale = min(scale, float64(4*size)/float64(max(width, height)))
	target := upright(source, orientation(data), scale)

	var output bytes.Buffer
	if opaque, ok := source.(interface{ Opaque() bool }); ok && opaque.Opaque() {
		err = jpeg.Encode(&output, target, &jpeg.Options{Quality: 82})
		return &Resource{"image/jpeg", output.Bytes()}, err
	}
	err = png.Encode(&output, target)
	return &Resource{"image/png", output.Bytes()}, err
}

// The Exif orientation of a JPEG file or 1.
func orientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xff || data[1] != 0xd8 {
		return 1
	}
	for pos := 2; pos+4 <= len(data) && data[pos] == 0xff; {
		length := int(binary.BigEndian.Uint16(data[pos+2:]))
		end := pos + 2 + length
		if data[pos+1] == 0xda || length < 2 || end > len(data) {
			break
		}
		if exif, ok := bytes.CutPrefix(data[pos+4:end], []byte("Exif\x00\x00")); ok && data[pos+1] == 0xe1 {
			return exifOrientation(exif)
		}
		pos = end
	}
	return 1
}

func exifOrientation(data []byte) int {
	if len(data) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if data[0] == 'I' {
		order = binary.LittleEndian
	}
	start := uint64(order.Uint32(data[4:]))
	if start+2 > uint64(len(data)) {
		return 1
	}
	count := uint64(order.Uint16(data[start:]))
	for i := range count {
		entry := start + 2 + i*12
		if entry+12 > uint64(len(data)) {
			break
		}
		if order.Uint16(data[entry:]) == 0x0112 {
			if value := int(order.Uint16(data[entry+8:])); value >= 1 && value <= 8 {
				return value
			}
			break
		}
	}
	return 1
}
