// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"image/jpeg"
	"io"
)

// Writes a PDF file that has one image per page and nothing else. There is
// nothing in it about the device or the time.
type pdfWriter struct {
	out     *bufio.Writer
	size    int64
	offsets []int64
	pages   []int
	err     error
}

// The first two objects are written at the end.
const (
	pdfCatalog = 1
	pdfPages   = 2
)

func newPDF(out io.Writer) *pdfWriter {
	p := &pdfWriter{out: bufio.NewWriter(out), offsets: make([]int64, pdfPages)}
	// The second line tells other programs that this isn't text.
	p.write([]byte("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n"))
	return p
}

func (p *pdfWriter) write(data []byte) {
	if p.err == nil {
		var n int
		n, p.err = p.out.Write(data)
		p.size += int64(n)
	}
}

func (p *pdfWriter) print(format string, args ...any) { p.write(fmt.Appendf(nil, format, args...)) }

func (p *pdfWriter) object(number int, format string, args ...any) {
	p.offsets[number-1] = p.size
	p.print("%d 0 obj\n", number)
	p.print(format, args...)
	p.print("\nendobj\n")
}

func (p *pdfWriter) stream(header string, data []byte) int {
	p.offsets = append(p.offsets, p.size)
	number := len(p.offsets)
	p.print("%d 0 obj\n<<%s /Length %d>>\nstream\n", number, header, len(data))
	p.write(data)
	p.print("\nendstream\nendobj\n")
	return number
}

const (
	a4Width  = 595.28
	a4Height = 841.89
)

// Pages have the size of A4 or fit in it.
func pageSize(width int, height int) (float64, float64) {
	w, h := a4Width, a4Height
	if width > height {
		w, h = h, w
	}
	scale := min(w/float64(width), h/float64(height))
	pw, ph := float64(width)*scale, float64(height)*scale
	if w-pw < 2 && h-ph < 2 {
		// The difference is only caused by whole pixels.
		return w, h
	}
	return pw, ph
}

func (p *pdfWriter) addPage(page image.Image) error {
	width, height := page.Bounds().Dx(), page.Bounds().Dy()
	header := fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d", width, height)

	var data bytes.Buffer
	switch page := page.(type) {
	case *bitImage:
		header += " /ColorSpace /DeviceGray /BitsPerComponent 1 /Filter /FlateDecode"
		writer := zlib.NewWriter(&data)
		writer.Write(page.bits)
		writer.Close()
	default:
		space := "/DeviceRGB"
		if _, ok := page.(*image.Gray); ok {
			space = "/DeviceGray"
		}
		header += " /ColorSpace " + space + " /BitsPerComponent 8 /Filter /DCTDecode"
		if err := jpeg.Encode(&data, page, &jpeg.Options{Quality: 80}); err != nil {
			return err
		}
	}
	picture := p.stream(header, data.Bytes())

	w, h := pageSize(width, height)
	content := p.stream("", fmt.Appendf(nil, "%.2f 0 0 %.2f 0 0 cm /I Do", w, h))
	p.offsets = append(p.offsets, 0)
	number := len(p.offsets)
	p.object(number, "<</Type /Page /Parent %d 0 R /MediaBox [0 0 %.2f %.2f] /Contents %d 0 R /Resources <</XObject <</I %d 0 R>>>>>>",
		pdfPages, w, h, content, picture)
	p.pages = append(p.pages, number)
	return p.err
}

func (p *pdfWriter) close() error {
	var kids bytes.Buffer
	for _, page := range p.pages {
		fmt.Fprintf(&kids, "%d 0 R ", page)
	}
	p.object(pdfPages, "<</Type /Pages /Count %d /Kids [%s]>>", len(p.pages), kids.String())
	p.object(pdfCatalog, "<</Type /Catalog /Pages %d 0 R>>", pdfPages)

	start := p.size
	p.print("xref\n0 %d\n0000000000 65535 f \n", len(p.offsets)+1)
	for _, offset := range p.offsets {
		p.print("%010d 00000 n \n", offset)
	}
	p.print("trailer\n<</Size %d /Root %d 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(p.offsets)+1, pdfCatalog, start)
	if p.err == nil {
		p.err = p.out.Flush()
	}
	return p.err
}
