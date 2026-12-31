// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/pdfcpu/pdfcpu/pkg/font"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/text/encoding/charmap"
)

// What the bytes in the texts of a PDF file mean. Only what is needed for
// reading is supported, so nothing here is able to draw something.

type pdfCode struct {
	code   uint32
	length int
}

// A character map, which is a small program that is only used as a table here.
type pdfCMap struct {
	// The first and last code for each length in bytes.
	spaces map[int][][2]uint32
	texts  map[pdfCode]string
	ranges []pdfCodeRange
}

type pdfCodeRange struct {
	length      int
	first, last uint32
	text        string
}

const maxPDFCodes = 1 << 17

func pdfCodeOf(text tokenString) pdfCode {
	code := uint32(0)
	for i := range min(4, len(text)) {
		code = code<<8 | uint32(text[i])
	}
	return pdfCode{code, min(4, len(text))}
}

func decodeUTF16BE(text string) string {
	units := make([]uint16, 0, len(text)/2)
	for i := 0; i+1 < len(text); i += 2 {
		units = append(units, uint16(text[i])<<8|uint16(text[i+1]))
	}
	return string(utf16.Decode(units))
}

func parseCMap(data []byte) *pdfCMap {
	m := &pdfCMap{spaces: map[int][][2]uint32{}, texts: map[pdfCode]string{}}
	scanner := pdfScanner{data: data}
	var args tokenList
	each := func(count int, block func(values tokenList)) {
		for i := 0; i+count <= len(args); i += count {
			block(args[i : i+count])
		}
	}
	for {
		value := scanner.next()
		if value == nil {
			return m
		}
		operator, ok := value.(tokenOperator)
		if !ok {
			if len(args) < maxPDFCodes {
				args = append(args, value)
			}
			continue
		}
		switch operator {
		case "endcodespacerange":
			each(2, func(values tokenList) {
				first, ok1 := values[0].(tokenString)
				last, ok2 := values[1].(tokenString)
				if ok1 && ok2 && len(first) > 0 {
					a, b := pdfCodeOf(first), pdfCodeOf(last)
					m.spaces[a.length] = append(m.spaces[a.length], [2]uint32{a.code, b.code})
				}
			})
		case "endbfchar":
			each(2, func(values tokenList) {
				code, ok1 := values[0].(tokenString)
				text, ok2 := values[1].(tokenString)
				if ok1 && ok2 && len(m.texts) < maxPDFCodes {
					m.texts[pdfCodeOf(code)] = decodeUTF16BE(string(text))
				}
			})
		case "endbfrange":
			each(3, func(values tokenList) {
				first, ok1 := values[0].(tokenString)
				last, ok2 := values[1].(tokenString)
				if !ok1 || !ok2 {
					return
				}
				a, b := pdfCodeOf(first), pdfCodeOf(last)
				switch target := values[2].(type) {
				case tokenString:
					m.ranges = append(m.ranges, pdfCodeRange{a.length, a.code, b.code, decodeUTF16BE(string(target))})
				case tokenList:
					for i, text := range target {
						if text, ok := text.(tokenString); ok && len(m.texts) < maxPDFCodes {
							m.texts[pdfCode{a.code + uint32(i), a.length}] = decodeUTF16BE(string(text))
						}
					}
				}
			})
		}
		args = args[:0]
	}
}

func (m *pdfCMap) find(code pdfCode) (string, bool) {
	if text, ok := m.texts[code]; ok {
		return text, true
	}
	for _, r := range m.ranges {
		if r.length == code.length && code.code >= r.first && code.code <= r.last {
			// Only the last character changes.
			last, size := utf8.DecodeLastRuneInString(r.text)
			if size == 0 {
				return "", true
			}
			return r.text[:len(r.text)-size] + string(last+rune(code.code-r.first)), true
		}
	}
	return "", false
}

type pdfTextFont struct {
	toUnicode *pdfCMap
	// Codes have two bytes unless there is a map with something else.
	composite bool
	codes     *pdfCMap
	unicode   bool
	encoding  *[256]string
	widths    map[uint32]float64
	// For everything that isn't in widths.
	width float64
	// How large the units of the widths are.
	unit float64
}

// Names like "eacute". The font of the app knows the ones for all European
// languages.
var pdfGlyphNames = sync.OnceValue(func() map[string]string {
	names := map[string]string{
		"ff": "ff", "fi": "fi", "fl": "fl", "ffi": "ffi", "ffl": "ffl", "IJ": "IJ", "ij": "ij",
		"nbspace": " ", "nonbreakingspace": " ", "sfthyphen": "\u00ad", "softhyphen": "\u00ad",
		"middot": "·", "Euro": "€", "euro": "€",
	}
	parsed, err := sfnt.Parse(goregular.TTF)
	if err != nil {
		return names
	}
	var buffer sfnt.Buffer
	for r := rune(' '); r < 0x2700; r++ {
		index, err := parsed.GlyphIndex(&buffer, r)
		if err != nil || index == 0 {
			continue
		}
		if name, err := parsed.GlyphName(&buffer, index); err == nil && names[name] == "" {
			names[name] = string(r)
		}
	}
	return names
})

func textOfGlyph(name string) string {
	// The rest only describes a variant like small caps.
	base, _, _ := strings.Cut(name, ".")
	if text := pdfGlyphNames()[base]; text != "" {
		return text
	}
	if strings.Contains(base, "_") {
		text := ""
		for part := range strings.SplitSeq(base, "_") {
			text += textOfGlyph(part)
		}
		return text
	}
	if digits, ok := strings.CutPrefix(base, "uni"); ok && len(digits) >= 4 {
		if code, err := strconv.ParseUint(digits[:4], 16, 32); err == nil {
			return string(rune(code))
		}
	}
	if digits, ok := strings.CutPrefix(base, "u"); ok && len(digits) >= 4 && len(digits) <= 6 {
		if code, err := strconv.ParseUint(digits, 16, 32); err == nil {
			return string(rune(code))
		}
	}
	return ""
}

func encodingOf(table *charmap.Charmap) [256]string {
	var encoding [256]string
	for i := range encoding {
		if r := table.DecodeByte(byte(i)); r >= ' ' && r != utf8.RuneError {
			encoding[i] = string(r)
		}
	}
	return encoding
}

// What Type 1 fonts use if nothing else is specified.
func standardEncoding() [256]string {
	encoding := encodingOf(charmap.Windows1252)
	for i := 0x80; i < 0x100; i++ {
		encoding[i] = ""
	}
	encoding[0x27], encoding[0x60] = "’", "‘"
	for code, text := range map[int]string{
		0xa1: "¡", 0xa2: "¢", 0xa3: "£", 0xa4: "⁄", 0xa5: "¥", 0xa6: "ƒ", 0xa7: "§", 0xa8: "¤", 0xa9: "'",
		0xaa: "“", 0xab: "«", 0xac: "‹", 0xad: "›", 0xae: "fi", 0xaf: "fl", 0xb1: "–", 0xb2: "†", 0xb3: "‡",
		0xb4: "·", 0xb6: "¶", 0xb7: "•", 0xb8: "‚", 0xb9: "„", 0xba: "”", 0xbb: "»", 0xbc: "…", 0xbd: "‰",
		0xbf: "¿", 0xd0: "—", 0xe1: "Æ", 0xe3: "ª", 0xe8: "Ł", 0xe9: "Ø", 0xea: "Œ", 0xeb: "º", 0xf1: "æ",
		0xf5: "ı", 0xf8: "ł", 0xf9: "ø", 0xfa: "œ", 0xfb: "ß",
	} {
		encoding[code] = text
	}
	return encoding
}

func nameOfObject(document *model.Context, object types.Object) string {
	object, _ = document.Dereference(object)
	name, _ := object.(types.Name)
	return string(name)
}

func numberOf(document *model.Context, object types.Object) (float64, bool) {
	object, _ = document.Dereference(object)
	switch value := object.(type) {
	case types.Integer:
		return float64(value), true
	case types.Float:
		return float64(value), true
	}
	return 0, false
}

func arrayOf(document *model.Context, object types.Object) types.Array {
	object, _ = document.Dereference(object)
	array, _ := object.(types.Array)
	return array
}

func dictOf(document *model.Context, object types.Object) types.Dict {
	object, _ = document.Dereference(object)
	switch value := object.(type) {
	case types.Dict:
		return value
	case types.StreamDict:
		return value.Dict
	}
	return nil
}

func streamOf(document *model.Context, object types.Object) []byte {
	if object, _ = document.Dereference(object); object == nil {
		return nil
	}
	stream, ok := object.(types.StreamDict)
	if !ok || document.DecodeStream(&stream) != nil {
		return nil
	}
	return stream.Content
}

func loadTextFont(document *model.Context, dict types.Dict) *pdfTextFont {
	f := &pdfTextFont{widths: map[uint32]float64{}, width: 500, unit: 0.001}
	if data := streamOf(document, dict["ToUnicode"]); data != nil {
		if f.toUnicode = parseCMap(data); len(f.toUnicode.texts)+len(f.toUnicode.ranges) == 0 {
			f.toUnicode = nil
		}
	}
	kind := nameOfObject(document, dict["Subtype"])
	if kind == "Type0" {
		f.loadComposite(document, dict)
		return f
	}

	if kind == "Type3" {
		if matrix := arrayOf(document, dict["FontMatrix"]); len(matrix) > 0 {
			if unit, ok := numberOf(document, matrix[0]); ok && unit != 0 {
				f.unit = unit
			}
		}
	}
	descriptor := dictOf(document, dict["FontDescriptor"])
	if width, ok := numberOf(document, descriptor["MissingWidth"]); ok && width > 0 {
		f.width = width
	}
	encoding := f.loadEncoding(document, dict["Encoding"], kind)
	f.encoding = &encoding

	first, _ := numberOf(document, dict["FirstChar"])
	widths := arrayOf(document, dict["Widths"])
	for i, object := range widths[:min(256, len(widths))] {
		if width, ok := numberOf(document, object); ok {
			f.widths[uint32(int(first)+i)] = width
		}
	}
	if len(widths) == 0 {
		name := standardFontName(nameOfObject(document, dict["BaseFont"]))
		for code, text := range encoding {
			if r, size := utf8.DecodeRuneInString(text); size > 0 {
				if width, err := font.CharWidth(context.Background(), name, r); err == nil {
					f.widths[uint32(code)] = float64(width)
				}
			}
		}
	}
	return f
}

// These fonts don't have to be described in the document.
func standardFontName(name string) string {
	lower := strings.ToLower(name)
	bold := strings.Contains(lower, "bold")
	italic := strings.Contains(lower, "italic") || strings.Contains(lower, "oblique")
	family, slanted := "Helvetica", "Oblique"
	switch {
	case strings.Contains(lower, "times"):
		family, slanted = "Times", "Italic"
	case strings.Contains(lower, "courier"):
		family = "Courier"
	}
	switch {
	case bold && italic:
		return family + "-Bold" + slanted
	case bold:
		return family + "-Bold"
	case italic:
		return family + "-" + slanted
	case family == "Times":
		return "Times-Roman"
	}
	return family
}

func (f *pdfTextFont) loadEncoding(document *model.Context, object types.Object, kind string) [256]string {
	base := nameOfObject(document, object)
	dict := dictOf(document, object)
	if dict != nil {
		base = nameOfObject(document, dict["BaseEncoding"])
	}
	var encoding [256]string
	switch {
	case base == "MacRomanEncoding":
		encoding = encodingOf(charmap.Macintosh)
	case base == "WinAnsiEncoding" || kind == "TrueType":
		encoding = encodingOf(charmap.Windows1252)
	default:
		encoding = standardEncoding()
	}
	code := 0
	for _, object := range arrayOf(document, dict["Differences"]) {
		if number, ok := numberOf(document, object); ok {
			code = int(number)
		} else if name := nameOfObject(document, object); name != "" {
			if code >= 0 && code < 256 {
				encoding[code] = textOfGlyph(name)
			}
			code++
		}
	}
	return encoding
}

func (f *pdfTextFont) loadComposite(document *model.Context, dict types.Dict) {
	f.composite, f.width = true, 1000
	if name := nameOfObject(document, dict["Encoding"]); name != "" {
		f.unicode = strings.Contains(name, "UCS2") || strings.Contains(name, "UTF16")
	} else if data := streamOf(document, dict["Encoding"]); data != nil {
		f.codes = parseCMap(data)
	}
	descendants := arrayOf(document, dict["DescendantFonts"])
	if len(descendants) == 0 {
		return
	}
	descendant := dictOf(document, descendants[0])
	if width, ok := numberOf(document, descendant["DW"]); ok {
		f.width = width
	}
	// Either "first [width width]" or "first last width".
	widths := arrayOf(document, descendant["W"])
	for i := 0; i+1 < len(widths) && len(f.widths) < maxPDFCodes; {
		first, _ := numberOf(document, widths[i])
		if list := arrayOf(document, widths[i+1]); list != nil {
			for j, object := range list {
				if width, ok := numberOf(document, object); ok {
					f.widths[uint32(int(first)+j)] = width
				}
			}
			i += 2
			continue
		}
		last, _ := numberOf(document, widths[i+1])
		if i+2 >= len(widths) {
			break
		}
		width, _ := numberOf(document, widths[i+2])
		for code := first; code <= min(last, first+65535); code++ {
			f.widths[uint32(code)] = width
		}
		i += 3
	}
}

// Read the first character. Returns its text and its width.
func (f *pdfTextFont) next(text string) (string, float64, pdfCode) {
	length := 1
	if f.composite {
		length = f.codeLength(text)
	}
	code := pdfCodeOf(tokenString(text[:length]))
	width, ok := f.widths[code.code]
	if !ok {
		width = f.width
	}
	if f.toUnicode != nil {
		if result, ok := f.toUnicode.find(code); ok {
			return result, width * f.unit, code
		}
	}
	switch {
	case f.unicode:
		return decodeUTF16BE(text[:length]), width * f.unit, code
	case f.encoding != nil:
		return f.encoding[code.code], width * f.unit, code
	}
	return "", width * f.unit, code
}

func (f *pdfTextFont) codeLength(text string) int {
	if f.codes != nil && len(f.codes.spaces) > 0 {
		for length := 1; length <= min(4, len(text)); length++ {
			code := pdfCodeOf(tokenString(text[:length])).code
			for _, space := range f.codes.spaces[length] {
				if code >= space[0] && code <= space[1] {
					return length
				}
			}
		}
	}
	return min(2, len(text))
}
