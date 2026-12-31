// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package fakehost

import (
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"golang.org/x/image/draw"
)

// Android draws the pages of PDF files. This uses poppler instead if it is
// installed, and white pages otherwise.
func drawPDF(method string, input string) (string, error) {
	var p struct {
		Path   string
		Target string
		Page   int
		Width  int
	}
	if err := json.Unmarshal([]byte(input), &p); err != nil || method == "pdfClose" {
		return "", err
	}

	file, err := os.Open(p.Path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	conf := model.NewStatelessConfiguration()
	conf.Cmd = model.LISTINFO
	// The system isn't strict either.
	document, err := api.ReadContext(context.Background(), file, conf)
	if err == nil {
		err = document.EnsurePageCount()
	}
	if err != nil {
		return "", err
	}
	_, _, page, err := document.PageDict(context.Background(), p.Page+1, false)
	if err != nil {
		return "", err
	}
	box := page.MediaBox
	if page.CropBox != nil {
		box = page.CropBox
	}
	width, height := box.Width(), box.Height()
	if page.Rotate%180 != 0 {
		width, height = height, width
	}

	if method == "pdfInfo" {
		data, err := json.Marshal(map[string]any{"count": document.PageCount, "width": width, "height": height})
		return string(data), err
	}

	if _, err := exec.LookPath("pdftoppm"); err == nil {
		number := strconv.Itoa(p.Page + 1)
		return "", exec.Command("pdftoppm", "-f", number, "-l", number, "-singlefile", "-cropbox", "-jpeg",
			"-scale-to-x", strconv.Itoa(p.Width), "-scale-to-y", "-1", p.Path, strings.TrimSuffix(p.Target, ".jpg")).Run()
	}
	picture := image.NewGray(image.Rect(0, 0, p.Width, int(float64(p.Width)*height/width)))
	draw.Draw(picture, picture.Rect, image.White, image.Point{}, draw.Src)
	target, err := os.Create(p.Target)
	if err != nil {
		return "", err
	}
	defer target.Close()
	return "", jpeg.Encode(target, picture, nil)
}
