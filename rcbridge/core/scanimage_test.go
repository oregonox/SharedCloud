// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"image"
	"image/png"
	"math"
	"math/rand/v2"
	"os"
	"testing"
)

type scene struct {
	name    string
	corners corners
	paper   [3]float64
	table   func(x, y float64) [3]float64
	// How bright the light is at some place.
	light func(x, y float64) float64
	noise float64
	// Draws on the photo.
	extra func(x, y float64) ([3]float64, bool)
	// The content of the paper.
	content func(u, v float64) bool
}

func flat(r, g, b float64) func(x, y float64) [3]float64 {
	return func(x, y float64) [3]float64 { return [3]float64{r, g, b} }
}

// Lines of text with words, like in a letter.
func text(u, v float64) bool {
	if u < 0.12 || u > 0.88 || v < 0.1 || v > 0.75 {
		return false
	}
	row, column := int(v*60), int(u*90)
	return v*60-float64(row) < 0.45 && (row*7+column*13)%11 > 2 && row%9 != 8 && u*90-float64(column) < 0.7
}

func tableContent(u, v float64) bool {
	if u < 0.08 || u > 0.92 || v < 0.15 || v > 0.9 {
		return false
	}
	near := func(value float64, step float64) bool { return math.Mod(value, step) < 0.004 }
	return near(u-0.08, 0.2095) || near(v-0.15, 0.0745) || text(u, v) && math.Mod(v*60, 3) < 1
}

func wood(x, y float64) [3]float64 {
	v := 0.8 + 0.12*math.Sin(y*90+3*math.Sin(x*5)) + 0.08*math.Sin(y*311)
	return [3]float64{150 * v, 105 * v, 70 * v}
}

func (s scene) draw(w, h int) *image.RGBA {
	photo := image.NewRGBA(image.Rect(0, 0, w, h))
	m := squareToQuad(s.corners)
	random := rand.New(rand.NewPCG(1, 2))
	for y := range h {
		for x := range w {
			px, py := (float64(x)+0.5)/float64(w), (float64(y)+0.5)/float64(h)
			// Solve the projection for this place.
			a, b, c := m[0]-px*m[6], m[1]-px*m[7], px-m[2]
			d, e, f := m[3]-py*m[6], m[4]-py*m[7], py-m[5]
			det := a*e - b*d
			u, v := (c*e-b*f)/det, (a*f-c*d)/det

			color := s.table(px, py)
			if u >= 0 && u <= 1 && v >= 0 && v <= 1 {
				color = s.paper
				if s.content != nil && s.content(u, v) {
					color = [3]float64{45, 45, 60}
				}
			}
			if s.extra != nil {
				if other, ok := s.extra(px, py); ok {
					color = other
				}
			}
			light := 1.0
			if s.light != nil {
				light = s.light(px, py)
			}
			grain := random.NormFloat64() * s.noise
			i := photo.PixOffset(x, y)
			for c := range 3 {
				photo.Pix[i+c] = uint8(min(255, max(0, color[c]*light+grain)))
			}
			photo.Pix[i+3] = 255
		}
	}
	return photo
}

var white = [3]float64{235, 233, 228}

var straight = corners{{0.12, 0.1}, {0.9, 0.12}, {0.88, 0.9}, {0.1, 0.88}}

var scenes = []scene{
	{name: "foncé", corners: straight, paper: white, table: flat(60, 50, 45), noise: 4, content: text},
	{name: "bois", corners: corners{{0.2, 0.15}, {0.8, 0.16}, {0.93, 0.86}, {0.08, 0.88}}, paper: white, table: wood, noise: 5, content: text},
	{name: "claire", corners: straight, paper: white, table: flat(205, 200, 192), noise: 3, content: text},
	{name: "colorée", corners: straight, paper: white, table: flat(120, 160, 230), noise: 4, content: text},
	{name: "tournée", corners: corners{{0.3, 0.08}, {0.93, 0.3}, {0.7, 0.93}, {0.07, 0.7}}, paper: white, table: wood, noise: 5, content: text},
	{name: "ombre", corners: straight, paper: white, table: flat(90, 75, 60), noise: 4, content: text,
		light: func(x, y float64) float64 { return 1 - 0.55/(1+math.Exp(-30*(x+0.6*y-0.8))) }},
	{name: "tableau", corners: straight, paper: white, table: wood, noise: 4, content: tableContent},
	{name: "coupée", corners: corners{{0.1, -0.1}, {0.9, -0.1}, {0.92, 0.85}, {0.08, 0.86}}, paper: white, table: wood, noise: 4, content: text},
	{name: "doigt", corners: straight, paper: white, table: flat(70, 80, 75), noise: 4, content: text,
		extra: func(x, y float64) ([3]float64, bool) {
			return [3]float64{205, 150, 125}, math.Hypot((x-0.88)*1.5, y-0.6) < 0.09
		}},
	{name: "autre feuille", corners: corners{{0.15, 0.2}, {0.85, 0.2}, {0.85, 0.92}, {0.15, 0.92}}, paper: white, table: wood, noise: 4, content: text,
		extra: func(x, y float64) ([3]float64, bool) {
			return [3]float64{215, 212, 205}, y < 0.13 && x > 0.4 && x < 0.95
		}},
	{name: "ticket", corners: corners{{0.36, 0.06}, {0.64, 0.07}, {0.63, 0.94}, {0.35, 0.93}}, paper: white, table: wood, noise: 5, content: text},
}

func saveForLooking(t *testing.T, name string, picture image.Image) {
	if dir := os.Getenv("MESDRIVES_TEST_PICTURES"); dir != "" {
		file, err := os.Create(dir + "/" + name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		png.Encode(file, picture)
	}
}

func TestDetectPage(t *testing.T) {
	for _, s := range scenes {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			photo := s.draw(900, 1200)
			found, ok := detectPage(photo)
			worst := 0.0
			for i := range found {
				x, y := min(1, max(0, s.corners[i].X)), min(1, max(0, s.corners[i].Y))
				worst = max(worst, math.Hypot(found[i].X-x, found[i].Y-y))
			}
			t.Logf("%v %.4f %v", ok, worst, found)
			if os.Getenv("MESDRIVES_TEST_PICTURES") != "" {
				page := straighten(photo, found)
				whiten(page)
				saveForLooking(t, s.name+"-photo", photo)
				saveForLooking(t, s.name+"-page", page)
			}
			if !ok || worst > 0.02 || !found.isValid() {
				t.Error("wrong corners")
			}
		})
	}

	// There is nothing to find. The whole photo is fine too.
	for name, table := range map[string]func(x, y float64) [3]float64{"vide": flat(200, 200, 200), "seulement du bois": wood} {
		photo := scene{corners: corners{{2, 2}, {3, 2}, {3, 3}, {2, 3}}, table: table, noise: 5}.draw(600, 800)
		if found, ok := detectPage(photo); ok && area(found) < 0.9 {
			t.Errorf("%s: %v", name, found)
		}
	}
	for _, size := range [][2]int{{1, 1}, {3, 500}, {41, 41}} {
		detectPage(image.NewRGBA(image.Rect(0, 0, size[0], size[1])))
	}
}

func TestPageRatio(t *testing.T) {
	const width, height = 3000.0, 4000.0
	// Photograph a sheet that is tilted around a line in this direction.
	project := func(sheetWidth, sheetHeight, tilt, direction, focal float64) corners {
		kx, ky := math.Cos(direction), math.Sin(direction)
		var p corners
		for i, corner := range [4][2]float64{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}} {
			x, y := corner[0]*sheetWidth/2, corner[1]*sheetHeight/2
			along := kx*x + ky*y
			px := x*math.Cos(tilt) + kx*along*(1-math.Cos(tilt))
			py := y*math.Cos(tilt) + ky*along*(1-math.Cos(tilt))
			z := 420 + (kx*y-ky*x)*math.Sin(tilt)
			scale := focal * math.Hypot(width, height) / z
			p[i] = point{width/2 + px*scale, height/2 + py*scale}
		}
		return p
	}
	for _, sheet := range [][2]float64{{210, 297}, {297, 210}, {80, 200}, {150, 150}} {
		for _, tilt := range []float64{0, 0.2, 0.5, 0.75} {
			for direction := 0.0; direction < 6; direction += 0.5 {
				expected := sheet[1] / sheet[0]
				ratio := pageRatio(project(sheet[0], sheet[1], tilt, direction, 0.6), width, height)
				if math.Abs(ratio/expected-1) > 1e-6 {
					t.Fatal(sheet, tilt, direction, ratio)
				}
				// Other cameras are close enough.
				ratio = pageRatio(project(sheet[0], sheet[1], tilt, direction, 0.53), width, height)
				if math.Abs(ratio/expected-1) > 0.07 {
					t.Fatal(sheet, tilt, direction, ratio)
				}
			}
		}
	}
	// The whole photo.
	if ratio := pageRatio(corners{{0, 0}, {width, 0}, {width, height}, {0, height}}, width, height); math.Abs(ratio-height/width) > 1e-9 {
		t.Fatal(ratio)
	}
	// The corners of the photo in the test for Android.
	if ratio := pageRatio(corners{{520, 480}, {2500, 560}, {2760, 3500}, {260, 3420}}, width, height); ratio < 1.33 || ratio > 1.5 {
		t.Fatal(ratio)
	}
}
