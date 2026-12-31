// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"sync"
	"unicode"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// What the user has written or drawn on the pages of a PDF file.

type pdfStroke struct {
	Points [][2]float64 `json:"points"`
	Width  float64      `json:"width"`
	Color  pdfColor     `json:"color"`
}

type pdfColor [3]float64

// Something on a page. It has only one of strokes, text, or image.
//
// Box has the positions of its top left, top right, and bottom left corner. They
// are relative to the size of the page: from 0 to 1, starting at the top left of
// the page as it is shown before the user turns it. The points of strokes are
// relative to the box, and their width to the width of the box.
type pdfMark struct {
	Box     [3][2]float64 `json:"box"`
	Strokes []pdfStroke   `json:"strokes"`
	// What is below stays visible, like with a real highlighter.
	Highlight bool     `json:"highlight"`
	Text      string   `json:"text"`
	Color     pdfColor `json:"color"`
	// Starts at 1, see addImage.
	Image int `json:"image"`
}

func (c pdfColor) String() string {
	unit := func(value float64) float64 {
		if math.IsNaN(value) {
			return 0
		}
		return min(1, max(0, value))
	}
	return fmt.Sprintf("%.3f %.3f %.3f", unit(c[0]), unit(c[1]), unit(c[2]))
}

// Converts positions in a box to the ones of the PDF file.
type pdfPlace struct{ origin, right, down [2]float64 }

func (p pdfPlace) at(x float64, y float64) (float64, float64) {
	return p.origin[0] + x*p.right[0] + y*p.down[0], p.origin[1] + x*p.right[1] + y*p.down[1]
}

// The page is shown rotated clockwise by this many steps of 90 degrees.
func newPlace(mark [3][2]float64, box *types.Rectangle, rotation int) pdfPlace {
	var corners [3][2]float64
	for i, corner := range mark {
		x, y := corner[0], corner[1]
		switch rotation {
		case 1:
			x, y = y, 1-x
		case 2:
			x, y = 1-x, 1-y
		case 3:
			x, y = 1-y, x
		}
		corners[i] = [2]float64{box.LL.X + x*box.Width(), box.UR.Y - y*box.Height()}
	}
	return pdfPlace{
		origin: corners[0],
		right:  [2]float64{corners[1][0] - corners[0][0], corners[1][1] - corners[0][1]},
		down:   [2]float64{corners[2][0] - corners[0][0], corners[2][1] - corners[0][1]},
	}
}

func (m *pdfMark) isValid(images int) bool {
	for _, corner := range m.Box {
		// It doesn't have to be on the page, but numbers have to be usable.
		if !(math.Abs(corner[0]) < 100 && math.Abs(corner[1]) < 100) {
			return false
		}
	}
	return m.Image >= 0 && m.Image <= images
}

// Adds marks to the pages of one document.
type pdfPainter struct {
	document *model.Context
	images   []*pdfImage
	// The objects that are already part of the document.
	added     map[int]types.Object
	multiply  types.Object
	resources types.Dict
	out       bytes.Buffer
}

func (p *pdfPainter) paint(page types.Dict, inherited *model.InheritedPageAttrs, marks []pdfMark, rotation int) error {
	box := inherited.MediaBox
	if inherited.CropBox != nil {
		box = inherited.CropBox
	}
	if box == nil {
		return errPDF
	}

	// Other pages may use the same resources.
	p.resources = types.NewDict()
	for name, value := range inherited.Resources {
		p.resources[name] = value
	}
	p.out.Reset()
	// Text has to stay readable below a highlighter, no matter what was first.
	for _, highlight := range []bool{true, false} {
		for i := range marks {
			mark := &marks[i]
			if mark.Highlight != highlight {
				continue
			}
			if !mark.isValid(len(p.images)) {
				return errNotFound
			}
			if err := p.paintMark(mark, newPlace(mark.Box, box, rotation)); err != nil {
				return err
			}
		}
	}
	page["Resources"] = p.resources
	return drawOnPage(p.document, page, p.out.Bytes())
}

func (p *pdfPainter) paintMark(mark *pdfMark, place pdfPlace) error {
	p.out.WriteString("q ")
	switch {
	case mark.Image > 0:
		name, err := p.addImage(mark.Image)
		if err != nil {
			return err
		}
		// Images start at the bottom left.
		x, y := place.at(0, 1)
		fmt.Fprintf(&p.out, "%.4f %.4f %.4f %.4f %.4f %.4f cm /%s Do ",
			place.right[0], place.right[1], -place.down[0], -place.down[1], x, y, name)
	case mark.Text != "":
		outline, err := newOutline(mark.Text)
		if err != nil {
			return err
		}
		fmt.Fprintf(&p.out, "%s rg\n", mark.Color)
		outline.writePDF(&p.out, place)
	default:
		if mark.Highlight {
			name, err := p.addMultiply()
			if err != nil {
				return err
			}
			fmt.Fprintf(&p.out, "/%s gs 0 J 1 j\n", name)
		} else {
			p.out.WriteString("1 J 1 j\n")
		}
		writeStrokes(&p.out, mark.Strokes, place)
	}
	p.out.WriteString("Q\n")
	return nil
}

// Add something to the resources of the page. Returns its name.
func (p *pdfPainter) addResource(kind string, prefix string, object types.Object) (string, error) {
	resources := types.NewDict()
	if old, ok := p.resources.Find(kind); ok {
		dict, err := p.document.DereferenceDict(old)
		if err != nil {
			return "", err
		}
		for name, value := range dict {
			if value == object {
				return name, nil
			}
			resources[name] = value
		}
	}
	name := prefix
	for i := 1; resources[name] != nil; i++ {
		name = fmt.Sprint(prefix, i)
	}
	resources[name] = object
	p.resources[kind] = resources
	return name, nil
}

func (p *pdfPainter) addMultiply() (string, error) {
	if p.multiply == nil {
		state := types.Dict{"Type": types.Name("ExtGState"), "BM": types.Name("Multiply")}
		ref, err := p.document.IndRefForNewObject(state)
		if err != nil {
			return "", err
		}
		p.multiply = *ref
	}
	return p.addResource("ExtGState", "MesDrivesG", p.multiply)
}

func (p *pdfPainter) addImage(number int) (string, error) {
	object := p.added[number]
	if object == nil {
		stream, err := p.images[number-1].stream(p.document)
		if err != nil {
			return "", err
		}
		ref, err := p.document.IndRefForNewObject(*stream)
		if err != nil {
			return "", err
		}
		object = *ref
		p.added[number] = object
	}
	return p.addResource("XObject", "MesDrivesI", object)
}

// Add something above everything else. What is already there may have changed the
// coordinates, so that has to be undone first.
func drawOnPage(document *model.Context, page types.Dict, content []byte) error {
	stream := func(data []byte) (types.Object, error) {
		ref, err := document.StreamDictIndRef(data)
		if err != nil {
			return nil, err
		}
		return *ref, nil
	}
	start, err := stream([]byte("q\n"))
	if err != nil {
		return err
	}
	end, err := stream(append([]byte("\nQ\n"), content...))
	if err != nil {
		return err
	}

	contents := types.Array{start}
	if old, ok := page.Find("Contents"); ok {
		object, err := document.Dereference(old)
		if err != nil {
			return err
		}
		if list, ok := object.(types.Array); ok {
			contents = append(contents, list...)
		} else if object != nil {
			contents = append(contents, old)
		}
	}
	page["Contents"] = append(contents, end)
	return nil
}

func writeStrokes(out *bytes.Buffer, strokes []pdfStroke, place pdfPlace) {
	size := math.Hypot(place.right[0], place.right[1])
	for _, stroke := range strokes {
		if len(stroke.Points) == 0 {
			continue
		}
		width := stroke.Width
		if !(width > 0 && width < 100) {
			width = 0
		}
		fmt.Fprintf(out, "%s RG %.3f w\n", stroke.Color, width*size)

		x, y := place.at(stroke.Points[0][0], stroke.Points[0][1])
		fmt.Fprintf(out, "%.2f %.2f m\n", x, y)
		startX, startY := x, y
		for i := 1; i < len(stroke.Points); i++ {
			nextX, nextY := place.at(stroke.Points[i][0], stroke.Points[i][1])
			if i == len(stroke.Points)-1 {
				fmt.Fprintf(out, "%.2f %.2f l\n", nextX, nextY)
				break
			}
			// Every point only bends the line, which looks smoother.
			middleX, middleY := (x+nextX)/2, (y+nextY)/2
			if i > 1 {
				fmt.Fprintf(out, "%.2f %.2f %.2f %.2f %.2f %.2f c\n",
					startX+(x-startX)*2/3, startY+(y-startY)*2/3,
					middleX+(x-middleX)*2/3, middleY+(y-middleY)*2/3, middleX, middleY)
			} else {
				fmt.Fprintf(out, "%.2f %.2f l\n", middleX, middleY)
			}
			startX, startY, x, y = middleX, middleY, nextX, nextY
		}
		if len(stroke.Points) == 1 {
			// A dot.
			fmt.Fprintf(out, "%.2f %.2f l\n", x, y)
		}
		out.WriteString("S\n")
	}
}

// The shapes of a text. The interface draws exactly the same ones, so the text
// has the same size everywhere, and PDF files don't need the font.
type outline struct {
	width, height float64
	segments      []outlineSegment
}

type outlineSegment struct {
	// M, L, or Q like in SVG files.
	kind   byte
	points [2][2]float64
}

const (
	maxPDFText = 5000
	// Everything is relative to the size of the font.
	lineHeight = 1.25
	baseline   = 0.95
)

var pdfFont = sync.OnceValues(func() (*sfnt.Font, error) { return sfnt.Parse(goregular.TTF) })

func newOutline(text string) (*outline, error) {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", "    ", "\u202f", "\u00a0").Replace(text)
	if len(text) > maxPDFText {
		return nil, clearError("Ce texte est trop long.")
	}
	parsed, err := pdfFont()
	if err != nil {
		return nil, err
	}

	var buffer sfnt.Buffer
	const units = 1000
	size := fixed.I(units)
	result := &outline{}
	lines := strings.Split(strings.TrimRight(text, "\n "), "\n")
	result.height = float64(len(lines)) * lineHeight
	for i, line := range lines {
		x, y := 0.0, float64(i)*lineHeight+baseline
		previous := sfnt.GlyphIndex(0)
		for _, r := range line {
			glyph, err := parsed.GlyphIndex(&buffer, r)
			if err != nil {
				return nil, err
			}
			if glyph == 0 {
				if unicode.In(r, unicode.Variation_Selector) || r == '\u200d' {
					continue
				}
				return nil, clearError("Ce caractère ne peut pas être écrit : " + string(r))
			}
			if kern, err := parsed.Kern(&buffer, previous, glyph, size, font.HintingNone); previous != 0 && err == nil {
				x += float64(kern) / 64 / units
			}
			previous = glyph

			segments, err := parsed.LoadGlyph(&buffer, glyph, size, nil)
			if err != nil {
				return nil, err
			}
			for _, segment := range segments {
				var points [3][2]float64
				for j, point := range segment.Args {
					points[j] = [2]float64{x + float64(point.X)/64/units, y + float64(point.Y)/64/units}
				}
				kind := map[sfnt.SegmentOp]byte{sfnt.SegmentOpMoveTo: 'M', sfnt.SegmentOpLineTo: 'L', sfnt.SegmentOpQuadTo: 'Q'}[segment.Op]
				if kind == 0 {
					return nil, errPDF
				}
				result.segments = append(result.segments, outlineSegment{kind, [2][2]float64{points[0], points[1]}})
			}
			advance, err := parsed.GlyphAdvance(&buffer, glyph, size, font.HintingNone)
			if err != nil {
				return nil, err
			}
			x += float64(advance) / 64 / units
		}
		result.width = max(result.width, x)
	}
	if len(result.segments) == 0 {
		return nil, clearError("Écrivez d'abord un texte.")
	}
	return result, nil
}

// The path of an SVG file. The font has a size of 100.
func (o *outline) svg() string {
	var out strings.Builder
	for _, segment := range o.segments {
		out.WriteByte(segment.kind)
		fmt.Fprintf(&out, "%.1f %.1f", segment.points[0][0]*100, segment.points[0][1]*100)
		if segment.kind == 'Q' {
			fmt.Fprintf(&out, " %.1f %.1f", segment.points[1][0]*100, segment.points[1][1]*100)
		}
	}
	return out.String()
}

func (o *outline) writePDF(out *bytes.Buffer, place pdfPlace) {
	at := func(point [2]float64) (float64, float64) { return place.at(point[0]/o.width, point[1]/o.height) }
	var x, y float64
	for _, segment := range o.segments {
		nextX, nextY := at(segment.points[0])
		switch segment.kind {
		case 'M':
			fmt.Fprintf(out, "%.3f %.3f m\n", nextX, nextY)
		case 'L':
			fmt.Fprintf(out, "%.3f %.3f l\n", nextX, nextY)
		case 'Q':
			// PDF files only have curves with two control points.
			bendX, bendY := nextX, nextY
			nextX, nextY = at(segment.points[1])
			fmt.Fprintf(out, "%.3f %.3f %.3f %.3f %.3f %.3f c\n", x+(bendX-x)*2/3, y+(bendY-y)*2/3,
				nextX+(bendX-nextX)*2/3, nextY+(bendY-nextY)*2/3, nextX, nextY)
		}
		x, y = nextX, nextY
	}
	out.WriteString("f\n")
}
