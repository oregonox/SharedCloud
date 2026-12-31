// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"context"
	"math"
	"os"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Reading the text of PDF files. They only contain where every character is
// drawn, so spaces and lines have to be guessed.

const (
	maxPageText     = 1 << 20
	maxPDFOperators = 5_000_000
)

// Where a part of the text is on the page as it is shown before the user turns
// it: left, top, right, bottom as fractions of its size.
type pdfTextBox struct {
	start int
	box   [4]float64
}

type pdfPageText struct {
	text string
	// In the same order as the text. Spaces and line breaks have none.
	boxes []pdfTextBox
}

type matrix [6]float64

// Do a first, then b.
func (a matrix) then(b matrix) matrix {
	return matrix{
		a[0]*b[0] + a[1]*b[2], a[0]*b[1] + a[1]*b[3],
		a[2]*b[0] + a[3]*b[2], a[2]*b[1] + a[3]*b[3],
		a[4]*b[0] + a[5]*b[2] + b[4], a[4]*b[1] + a[5]*b[3] + b[5],
	}
}

func (a matrix) at(x float64, y float64) (float64, float64) {
	return a[0]*x + a[2]*y + a[4], a[1]*x + a[3]*y + a[5]
}

type pdfTextState struct {
	page    matrix
	font    *pdfTextFont
	size    float64
	spacing float64
	words   float64
	scale   float64
	leading float64
	rise    float64
}

type pdfTextReader struct {
	document *model.Context
	// Fonts are used by many pages.
	fonts     map[string]*pdfTextFont
	operators int

	// Converts to fractions of the page.
	place func(x float64, y float64) (float64, float64)
	out   strings.Builder
	boxes []pdfTextBox
	// Where the last character ended and the direction of its line.
	hasLast    bool
	endX, endY float64
	dirX, dirY float64
	height     float64
}

// Read the text of all pages. Pages that are broken are empty.
func readPDFText(data []byte, password string) ([]pdfPageText, error) {
	return guarded(func() ([]pdfPageText, error) {
		conf := pdfConfiguration()
		conf.Cmd = model.LISTINFO
		conf.UserPW = password
		// This is more tolerant than validating, and nothing is written.
		document, err := api.ReadContext(context.Background(), bytes.NewReader(data), conf)
		if err == nil {
			err = document.EnsurePageCount()
		}
		if err != nil {
			return nil, errPDF
		}

		reader := &pdfTextReader{document: document, fonts: map[string]*pdfTextFont{}}
		pages := make([]pdfPageText, min(document.PageCount, maxPDFPages))
		for i := range pages {
			pages[i], _ = guarded(func() (pdfPageText, error) { return reader.read(i + 1) })
		}
		return pages, nil
	})
}

func readPDFTextFile(path string, password string) ([]pdfPageText, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxPDFSize {
		return nil, errPDFLarge
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return readPDFText(data, password)
}

func (r *pdfTextReader) read(number int) (pdfPageText, error) {
	page, _, inherited, err := r.document.PageDict(context.Background(), number, false)
	if err != nil {
		return pdfPageText{}, err
	}
	box := inherited.MediaBox
	if inherited.CropBox != nil {
		box = inherited.CropBox
	}
	if box == nil || !(box.Width() > 0 && box.Height() > 0) {
		return pdfPageText{}, errPDF
	}
	content, err := r.document.PageContent(page, number)
	if err != nil {
		return pdfPageText{}, err
	}

	rotation := ((inherited.Rotate/90)%4 + 4) % 4
	// The opposite of newPlace.
	r.place = func(x float64, y float64) (float64, float64) {
		u, v := (x-box.LL.X)/box.Width(), (box.UR.Y-y)/box.Height()
		switch rotation {
		case 1:
			return 1 - v, u
		case 2:
			return 1 - u, 1 - v
		case 3:
			return v, 1 - u
		}
		return u, v
	}
	r.out.Reset()
	r.boxes, r.hasLast = nil, false
	// Whatever was read before something breaks is still useful.
	guarded(func() (any, error) {
		r.run(content, inherited.Resources, pdfTextState{page: matrix{1, 0, 0, 1, 0, 0}, scale: 1}, 0)
		return nil, nil
	})
	return pdfPageText{r.out.String(), r.boxes}, nil
}

func (r *pdfTextReader) font(resources types.Dict, name string) *pdfTextFont {
	object := dictOf(r.document, resources["Font"])[name]
	key := ""
	if ref, ok := object.(types.IndirectRef); ok {
		key = ref.String()
		if font := r.fonts[key]; font != nil {
			return font
		}
	}
	dict := dictOf(r.document, object)
	if dict == nil {
		return nil
	}
	font := loadTextFont(r.document, dict)
	if key != "" {
		r.fonts[key] = font
	}
	return font
}

func (r *pdfTextReader) run(content []byte, resources types.Dict, state pdfTextState, depth int) {
	var stack []pdfTextState
	var args tokenList
	line, text := matrix{1, 0, 0, 1, 0, 0}, matrix{1, 0, 0, 1, 0, 0}
	number := func(i int) float64 {
		if i < len(args) {
			if value, ok := args[i].(float64); ok && !math.IsInf(value, 0) {
				return value
			}
		}
		return 0
	}
	numbers := func() matrix {
		return matrix{number(0), number(1), number(2), number(3), number(4), number(5)}
	}
	move := func(x float64, y float64) {
		line = matrix{1, 0, 0, 1, x, y}.then(line)
		text = line
	}
	show := func(value any) {
		if value, ok := value.(tokenString); ok {
			text = r.show(string(value), &state, text)
		}
	}

	scanner := pdfScanner{data: content}
	for {
		value := scanner.next()
		if value == nil {
			return
		}
		operator, ok := value.(tokenOperator)
		if !ok {
			if len(args) < 64 {
				args = append(args, value)
			}
			continue
		}
		if r.operators++; r.operators > maxPDFOperators || r.out.Len() > maxPageText {
			return
		}
		switch operator {
		case "q":
			if len(stack) < 1000 {
				stack = append(stack, state)
			}
		case "Q":
			if len(stack) > 0 {
				state = stack[len(stack)-1]
				stack = stack[:len(stack)-1]
			}
		case "cm":
			state.page = numbers().then(state.page)
		case "BT":
			line = matrix{1, 0, 0, 1, 0, 0}
			text = line
		case "Tf":
			if len(args) > 1 {
				name, _ := args[0].(tokenName)
				state.font, state.size = r.font(resources, string(name)), number(1)
			}
		case "Tc":
			state.spacing = number(0)
		case "Tw":
			state.words = number(0)
		case "Tz":
			state.scale = number(0) / 100
		case "TL":
			state.leading = number(0)
		case "Ts":
			state.rise = number(0)
		case "Td":
			move(number(0), number(1))
		case "TD":
			state.leading = -number(1)
			move(number(0), number(1))
		case "Tm":
			line = numbers()
			text = line
		case "T*":
			move(0, -state.leading)
		case "Tj":
			if len(args) > 0 {
				show(args[0])
			}
		case "'":
			move(0, -state.leading)
			if len(args) > 0 {
				show(args[0])
			}
		case "\"":
			state.words, state.spacing = number(0), number(1)
			move(0, -state.leading)
			if len(args) > 2 {
				show(args[2])
			}
		case "TJ":
			if len(args) > 0 {
				list, _ := args[0].(tokenList)
				for _, part := range list {
					if offset, ok := part.(float64); ok {
						text = matrix{1, 0, 0, 1, -offset / 1000 * state.size * state.scale, 0}.then(text)
					} else {
						show(part)
					}
				}
			}
		case "Do":
			if name, ok := first(args).(tokenName); ok && depth < 8 {
				r.runForm(dictOf(r.document, resources["XObject"])[string(name)], resources, state, depth)
			}
		case "ID":
			scanner.skipImage()
		}
		args = args[:0]
	}
}

func first(args tokenList) any {
	if len(args) == 0 {
		return nil
	}
	return args[0]
}

// Forms are drawings that can be used several times.
func (r *pdfTextReader) runForm(object types.Object, resources types.Dict, state pdfTextState, depth int) {
	dict := dictOf(r.document, object)
	if nameOfObject(r.document, dict["Subtype"]) != "Form" {
		return
	}
	content := streamOf(r.document, object)
	if own := dictOf(r.document, dict["Resources"]); own != nil {
		resources = own
	}
	if values := arrayOf(r.document, dict["Matrix"]); len(values) == 6 {
		var m matrix
		for i, value := range values {
			m[i], _ = numberOf(r.document, value)
		}
		state.page = m.then(state.page)
	}
	r.run(content, resources, state, depth+1)
}

// Returns where the next text would be.
func (r *pdfTextReader) show(value string, state *pdfTextState, text matrix) matrix {
	if state.font == nil {
		return text
	}
	for value != "" && r.out.Len() <= maxPageText {
		part, width, code := state.font.next(value)
		value = value[code.length:]
		advance := width*state.size + state.spacing
		if code.length == 1 && code.code == ' ' {
			advance += state.words
		}
		r.add(part, width*state.size*state.scale, state.size, matrix{1, 0, 0, 1, 0, state.rise}.then(text).then(state.page))
		text = matrix{1, 0, 0, 1, advance * state.scale, 0}.then(text)
	}
	return text
}

func (r *pdfTextReader) add(text string, width float64, size float64, m matrix) {
	x, y := m.at(0, 0)
	endX, endY := m.at(width, 0)
	upX, upY := m[2]*size, m[3]*size
	height := math.Hypot(upX, upY)
	length := math.Hypot(m[0], m[1])
	if !(height > 0 && length > 0) || math.IsInf(height, 0) {
		return
	}
	dirX, dirY := m[0]/length, m[1]/length

	text = strings.Map(func(c rune) rune {
		if c < ' ' || c >= 0xfff0 && c <= 0xffff || c >= 0xe000 && c < 0xf900 {
			// These only have a meaning in this font.
			return -1
		}
		return c
	}, text)
	if strings.TrimSpace(text) == "" {
		// The position of the next character shows whether this was a space.
		if text != "" && r.hasLast {
			r.space(" ")
		}
		return
	}

	if r.hasLast {
		dx, dy := x-r.endX, y-r.endY
		along, across := dx*r.dirX+dy*r.dirY, dx*r.dirY-dy*r.dirX
		large := max(height, r.height)
		switch {
		case math.Abs(across) > 0.5*large || dirX*r.dirX+dirY*r.dirY < 0.9:
			r.space("\n")
		case along > 0.18*min(height, r.height) || along < -0.5*large:
			r.space(" ")
		}
	}

	box := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, corner := range [4][2]float64{
		{x - 0.22*upX, y - 0.22*upY}, {endX - 0.22*upX, endY - 0.22*upY},
		{x + 0.8*upX, y + 0.8*upY}, {endX + 0.8*upX, endY + 0.8*upY},
	} {
		u, v := r.place(corner[0], corner[1])
		box = [4]float64{min(box[0], u), min(box[1], v), max(box[2], u), max(box[3], v)}
	}
	r.boxes = append(r.boxes, pdfTextBox{r.out.Len(), box})
	r.out.WriteString(text)
	r.hasLast = true
	r.endX, r.endY, r.dirX, r.dirY, r.height = endX, endY, dirX, dirY, height
}

func (r *pdfTextReader) space(kind string) {
	text := r.out.String()
	if text == "" || strings.HasSuffix(text, "\n") {
		return
	}
	if last := text[len(text)-1]; last == ' ' {
		if kind == " " {
			return
		}
	}
	r.out.WriteString(kind)
}
