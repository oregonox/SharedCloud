// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Every corner has another color, so that every direction looks different.
var cornerColors = [4]color.NRGBA{{220, 30, 30, 255}, {30, 200, 30, 255}, {40, 40, 220, 255}, {230, 220, 40, 255}}

func cornerImage(width, height int) *image.NRGBA {
	target := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i, c := range cornerColors {
		x, y := i%2*width/2, i/2*height/2
		draw.Draw(target, image.Rect(x, y, x+(width+1)/2, y+(height+1)/2), image.NewUniform(c), image.Point{}, draw.Src)
	}
	return target
}

// The numbers of the colors from left to right and top to bottom.
func cornersOf(t *testing.T, source image.Image) string {
	t.Helper()
	result := ""
	b := source.Bounds()
	for i := range 4 {
		r, g, blue, _ := source.At(b.Min.X+b.Dx()/4+i%2*b.Dx()/2, b.Min.Y+b.Dy()/4+i/2*b.Dy()/2).RGBA()
		best, bestDistance := -1, math.MaxFloat64
		for j, c := range cornerColors {
			d := math.Hypot(math.Hypot(float64(r>>8)-float64(c.R), float64(g>>8)-float64(c.G)), float64(blue>>8)-float64(c.B))
			if d < bestDistance {
				best, bestDistance = j, d
			}
		}
		if bestDistance > 25 {
			t.Errorf("color %d is off by %f", i, bestDistance)
		}
		result += fmt.Sprint(best)
	}
	return result
}

// A photo like the ones of cameras, with colors that are stored for 2x2 pixels.
func cameraPhoto(t *testing.T, width, height int, orientation int, taken string) []byte {
	t.Helper()
	exif := append([]byte{}, exifPrefix...)
	exif = append(exif, "II*\x00\x08\x00\x00\x00"...)
	entry := func(tag, kind uint16, count, value uint32) {
		exif = binary.LittleEndian.AppendUint16(exif, tag)
		exif = binary.LittleEndian.AppendUint16(exif, kind)
		exif = binary.LittleEndian.AppendUint32(exif, count)
		exif = binary.LittleEndian.AppendUint32(exif, value)
	}
	exif = binary.LittleEndian.AppendUint16(exif, 2)
	entry(0x0112, 3, 1, uint32(orientation))
	entry(0x8769, 4, 1, 38)
	// This is where the small preview would be.
	exif = binary.LittleEndian.AppendUint32(exif, 1234)
	exif = binary.LittleEndian.AppendUint16(exif, 1)
	entry(0x9003, 2, 20, 56)
	exif = binary.LittleEndian.AppendUint32(exif, 0)
	exif = append(append(exif, taken...), 0)

	data, err := encodePhoto(cornerImage(width, height), exif, [][]byte{[]byte("ICC_PROFILE\x00\x01\x01colors")})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestPhotoDirections(t *testing.T) {
	whole := photoCrop{0, 0, 1, 1}
	// This is what upright() does, which is used for everything that is shown.
	for orientation := 1; orientation <= 8; orientation++ {
		for _, size := range []image.Point{{64, 48}, {61, 47}} {
			data := cameraPhoto(t, size.X, size.Y, orientation, "2024:05:03 14:22:33")
			source, err := decodeImage(data)
			if err != nil {
				t.Fatal(err)
			}
			shown := upright(source, orientation, 1)
			turns := exifTurnings[orientation]
			part, err := whole.in(turns, size.X, size.Y)
			if err != nil {
				t.Fatal(err)
			}
			for _, source := range []image.Image{source, cornerImage(size.X, size.Y)} {
				changed := cropImage(source, turns, part)
				expect(t, changed.Bounds(), shown.Bounds())
				expect(t, cornersOf(t, changed), cornersOf(t, shown))
			}
		}
	}

	// The source is 01 above 23.
	for _, test := range []struct {
		turns  int
		mirror bool
		want   string
	}{{0, false, "0123"}, {1, false, "2031"}, {2, false, "3210"}, {3, false, "1302"}, {0, true, "1032"}, {1, true, "0213"}} {
		turns := exifTurnings[1]
		for range test.turns {
			turns = turns.then(quarterTurn)
		}
		if test.mirror {
			turns = turns.then(mirroring)
		}
		part, _ := whole.in(turns, 40, 30)
		expect(t, cornersOf(t, cropImage(cornerImage(40, 30), turns, part)), test.want)
	}
}

func TestEditPhoto(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	taken := time.Date(2024, 5, 3, 14, 22, 33, 0, time.Local)
	modified := time.Date(2025, 1, 2, 3, 4, 5, 0, time.Local)
	folder := filepath.Join(t.TempDir(), "Photos")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(folder, "IMG_1.jpg")
	original := cameraPhoto(t, 400, 300, 6, "2024:05:03 14:22:33")
	if err := os.WriteFile(local, original, 0o600); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(local, modified, modified)

	// This is shown as 300 x 400 with 20 above 31. The crop is the right half.
	change := photoChange{ID: filepath.ToSlash(local), Crop: photoCrop{0.5, 0, 0.5, 1}}
	result := a.mustCall("photo.edit", change).(map[string]any)
	expect(t, result["name"], any("IMG_1 (modifiée).jpg"))
	data, err := os.ReadFile(filepath.FromSlash(result["id"].(string)))
	a.noError(err)
	photo, err := jpeg.Decode(bytes.NewReader(data))
	a.noError(err)
	expect(t, photo.Bounds(), image.Rect(0, 0, 150, 400))
	if c := cornersOf(t, photo); c != "0011" {
		t.Errorf("wrong part: %s", c)
	}
	expect(t, orientation(data), 1)
	_, colors := photoDetails(data)
	expect(t, len(colors), 1)
	date, err := a.readTaken(t.Context(), result["id"].(string), time.Local)
	a.noError(err)
	expect(t, date, taken.UnixMilli())
	info, err := os.Stat(filepath.FromSlash(result["id"].(string)))
	a.noError(err)
	expect(t, info.ModTime().Unix(), modified.Unix())

	// Nothing happened to the original, and names are never used twice.
	now, err := os.ReadFile(local)
	a.noError(err)
	expect(t, bytes.Equal(now, original), true)
	change.ID = result["id"].(string)
	change.Turns = -1
	again := a.mustCall("photo.edit", change).(map[string]any)
	expect(t, again["name"], any("IMG_1 (modifiée) (1).jpg"))

	// In a cloud, and with transparent parts.
	var output bytes.Buffer
	transparent := cornerImage(20, 10)
	transparent.Set(0, 0, color.Transparent)
	a.noError(png.Encode(&output, transparent))
	a.write(a.clouds+"/Un/Dossier/dessin.png", output.String())
	result = a.mustCall("photo.edit", photoChange{ID: "Un:Dossier/dessin.png", Turns: 1, Crop: photoCrop{0, 0, 1, 1}}).(map[string]any)
	expect(t, result["id"], any("Un:Dossier/dessin (modifiée).png"))
	data, err = os.ReadFile(a.clouds + "/Un/Dossier/dessin (modifiée).png")
	a.noError(err)
	source, err := png.Decode(bytes.NewReader(data))
	a.noError(err)
	expect(t, source.Bounds(), image.Rect(0, 0, 10, 20))
	expect(t, isOpaque(source), false)

	// Broken input.
	for _, crop := range []photoCrop{{-1, 0, 1, 1}, {0, 0, 2, 1}} {
		if _, message := a.call("photo.edit", photoChange{ID: filepath.ToSlash(local), Crop: crop}); message == "" {
			t.Error("invalid part was accepted")
		}
	}
	a.write(a.clouds+"/Un/faux.jpg", "text")
	if _, message := a.call("photo.edit", photoChange{ID: "Un:faux.jpg", Crop: photoCrop{0, 0, 1, 1}}); message != errEditPhoto.Error() {
		t.Error(message)
	}
	for data := original; len(data) > 20; data = data[:len(data)*3/4] {
		exif, _ := photoDetails(data)
		if exif != nil {
			straightenExif(exif[:len(exif)/2])
		}
	}
	expect(t, len(dateExif(taken)) > 0, true)
	dated, err := encodePhoto(cornerImage(10, 10), dateExif(taken), nil)
	a.noError(err)
	date, err = takenFromFile(bytes.NewReader(dated), time.Local)
	a.noError(err)
	expect(t, date, taken.UnixMilli())
}
