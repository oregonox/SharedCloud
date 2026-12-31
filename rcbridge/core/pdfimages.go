// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"image/png"
	"os"

	"github.com/pdfcpu/pdfcpu/pkg/filter"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Images on the pages of PDF files, and making files smaller.

const (
	// The longer side of images that are put on a page.
	maxMarkImage = 1800
	// About 150 pixels per inch if the image has the size of an A4 page.
	smallPDFImage   = 1750
	smallPDFQuality = 62
)

// Something that the user puts on pages, for example a stamp or a logo.
type pdfImage struct {
	path string
	kind string
	// These are used by the interface.
	Number int `json:"image"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Read any image that the app or the system knows.
func (a *App) readPicture(id string, size int) (*image.RGBA, error) {
	data, err := a.readImage(context.Background(), id)
	if err != nil {
		return nil, tooLarge(err)
	}
	source, err := decodeImage(data)
	if err != nil {
		// Android knows more types.
		picture, pictureErr := a.picture(id, pictureSize)
		if pictureErr != nil {
			return nil, clearError("« " + nameOf(id) + " » n'est pas une image lisible.")
		}
		data = picture.Data
		if source, err = decodeImage(data); err != nil {
			return nil, err
		}
	}
	longest := max(source.Bounds().Dx(), source.Bounds().Dy())
	return upright(source, orientation(data), min(1, float64(size)/float64(longest))), nil
}

// Let the user choose an image. Returns nothing if the user doesn't want to.
func (e *pdfEditor) addImage(doc string) (any, error) {
	document, err := e.get(doc)
	if err != nil {
		return nil, err
	}
	ids, err := e.app.pick("Choisir une image", false)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	picture, err := e.app.readPicture(ids[0], maxMarkImage)
	if err != nil {
		return nil, err
	}

	var data bytes.Buffer
	added := &pdfImage{kind: "image/jpeg", Width: picture.Rect.Dx(), Height: picture.Rect.Dy()}
	if picture.Opaque() {
		err = jpeg.Encode(&data, picture, &jpeg.Options{Quality: 85})
	} else {
		added.kind = "image/png"
		err = png.Encode(&data, picture)
	}
	if err != nil {
		return nil, err
	}
	added.path = e.newPath(document, "image")
	if err := writeFile(added.path, data.Bytes()); err != nil {
		return nil, err
	}

	e.mutex.Lock()
	defer e.mutex.Unlock()
	document.images = append(document.images, added)
	added.Number = len(document.images)
	return added, nil
}

func (i *pdfImage) stream(document *model.Context) (*types.StreamDict, error) {
	data, err := os.ReadFile(i.path)
	if err != nil {
		return nil, err
	}
	if i.kind == "image/jpeg" {
		return model.CreateDCTImageStreamDict(document.XRefTable, data, i.Width, i.Height, 8, model.DeviceRGBCS)
	}
	decoded, err := decodeImage(data)
	if err != nil {
		return nil, err
	}
	colors := make([]byte, 0, 3*i.Width*i.Height)
	alpha := make([]byte, 0, i.Width*i.Height)
	source, ok := decoded.(*image.NRGBA)
	if !ok {
		return nil, errImage
	}
	for y := range i.Height {
		for x := range i.Width {
			c := source.NRGBAAt(x, y)
			colors, alpha = append(colors, c.R, c.G, c.B), append(alpha, c.A)
		}
	}
	return model.CreateFlateImageStreamDict(document.XRefTable, colors, alpha, i.Width, i.Height, 8, model.DeviceRGBCS)
}

// Make the images of a document smaller. Everything that isn't a usual photo or
// scan stays as it is.
func shrinkPDFImages(document *model.Context) {
	for _, entry := range document.Table {
		if entry == nil || entry.Free {
			continue
		}
		stream, ok := entry.Object.(types.StreamDict)
		if !ok || !stream.Image() {
			continue
		}
		if smaller := shrinkPDFImage(document, stream); smaller != nil {
			entry.Object = *smaller
		}
	}
}

// Returns nil if the image can't be changed or wouldn't get smaller.
func shrinkPDFImage(document *model.Context, stream types.StreamDict) *types.StreamDict {
	// These depend on the exact colors or size.
	if _, ok := stream.Find("Decode"); ok {
		return nil
	}
	if mask := stream.BooleanEntry("ImageMask"); mask != nil && *mask {
		return nil
	}
	if mask, ok := stream.Find("Mask"); ok {
		if object, err := document.Dereference(mask); err != nil {
			return nil
		} else if _, ok := object.(types.StreamDict); !ok {
			return nil
		}
	}
	if mask, ok := stream.Find("SMask"); ok {
		object, err := document.Dereference(mask)
		soft, ok := object.(types.StreamDict)
		if err != nil || !ok {
			return nil
		}
		if _, ok := soft.Find("Matte"); ok {
			return nil
		}
	}

	width, height, bits := stream.IntEntry("Width"), stream.IntEntry("Height"), stream.IntEntry("BitsPerComponent")
	components := pdfComponents(document, stream)
	if width == nil || height == nil || *width < 1 || *height < 1 || *width > maxImagePixels/(*height) ||
		bits == nil || *bits != 8 || components == 0 || len(stream.FilterPipeline) != 1 || len(stream.Raw) < 20_000 {
		return nil
	}

	var source image.Image
	switch stream.FilterPipeline[0].Name {
	case filter.DCT:
		if len(stream.FilterPipeline[0].DecodeParms) > 0 {
			return nil
		}
		decoded, err := decodeImage(stream.Raw)
		if err != nil || decoded.Bounds().Dx() != *width || decoded.Bounds().Dy() != *height {
			return nil
		}
		_, isGray := decoded.(*image.Gray)
		_, isCMYK := decoded.(*image.CMYK)
		if isCMYK || isGray != (components == 1) {
			return nil
		}
		source = decoded
	case filter.Flate:
		if stream.Decode() != nil || len(stream.Content) < *width**height*components {
			return nil
		}
		if components == 1 {
			source = &image.Gray{Pix: stream.Content, Stride: *width, Rect: image.Rect(0, 0, *width, *height)}
		} else {
			colors := image.NewRGBA(image.Rect(0, 0, *width, *height))
			for i := range *width * *height {
				copy(colors.Pix[4*i:], stream.Content[3*i:3*i+3])
				colors.Pix[4*i+3] = 0xff
			}
			source = colors
		}
	default:
		return nil
	}

	scale := min(1, float64(smallPDFImage)/float64(max(*width, *height)))
	scaled := upright(source, 1, scale)
	var target image.Image = scaled
	if components == 1 {
		gray := image.NewGray(scaled.Rect)
		for i := range gray.Pix {
			gray.Pix[i] = scaled.Pix[4*i]
		}
		target = gray
	}
	var data bytes.Buffer
	if jpeg.Encode(&data, target, &jpeg.Options{Quality: smallPDFQuality}) != nil || data.Len() > len(stream.Raw)*9/10 {
		return nil
	}

	smaller, err := model.CreateDCTImageStreamDict(document.XRefTable, data.Bytes(), scaled.Rect.Dx(), scaled.Rect.Dy(), 8, model.DeviceRGBCS)
	if err != nil {
		return nil
	}
	// The colors, transparency, and everything else are the same.
	for name, value := range stream.Dict {
		switch name {
		case "Width", "Height", "Filter", "DecodeParms", "Length", "BitsPerComponent":
		default:
			smaller.Dict[name] = value
		}
	}
	return smaller
}

// 1 for gray, 3 for colors, and 0 for everything else.
func pdfComponents(document *model.Context, stream types.StreamDict) int {
	object, ok := stream.Find("ColorSpace")
	if !ok {
		return 0
	}
	object, err := document.Dereference(object)
	if err != nil {
		return 0
	}
	name, _ := object.(types.Name)
	list, _ := object.(types.Array)
	if len(list) > 0 {
		first, err := document.Dereference(list[0])
		if err != nil {
			return 0
		}
		name, _ = first.(types.Name)
	}
	switch name {
	case "DeviceRGB", "CalRGB":
		return 3
	case "DeviceGray", "CalGray":
		return 1
	case "ICCBased":
		if len(list) < 2 {
			return 0
		}
		profile, err := document.Dereference(list[1])
		if err != nil {
			return 0
		}
		if profile, ok := profile.(types.StreamDict); ok {
			if n := profile.IntEntry("N"); n != nil && (*n == 1 || *n == 3) {
				return *n
			}
		}
	}
	return 0
}
