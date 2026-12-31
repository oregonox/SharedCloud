// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Every page has its own height, so that it can be recognized.
func numberedPDF(t *testing.T, heights ...int) []byte {
	t.Helper()
	var output bytes.Buffer
	pdf := newPDF(&output)
	for _, height := range heights {
		if err := pdf.addPage(image.NewGray(image.Rect(0, 0, 400, height))); err != nil {
			t.Fatal(err)
		}
	}
	if err := pdf.close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

// The heights and how the pages are turned, like "300 200@90".
func describePDF(t *testing.T, data []byte) string {
	t.Helper()
	document, err := api.ReadAndValidate(t.Context(), bytes.NewReader(data), pdfConfiguration())
	if err != nil {
		t.Fatal(err)
	}
	var pages []string
	for i := range document.PageCount {
		_, _, page, err := document.PageDict(t.Context(), i+1, false)
		if err != nil {
			t.Fatal(err)
		}
		text := fmt.Sprintf("%.0f", page.MediaBox.Height()/page.MediaBox.Width()*400)
		if page.Rotate != 0 {
			text += fmt.Sprintf("@%d", page.Rotate)
		}
		pages = append(pages, text)
	}
	return strings.Join(pages, " ")
}

func TestPDF(t *testing.T) {
	a := newTestAppFor(t, "android", map[string]string{"Un": fakeCloud})
	read := func(id string) []byte {
		data, err := readImage(t.Context(), id)
		a.noError(err)
		return data
	}
	put := func(name string, data []byte) string {
		source := a.write(a.pc+"/envoi/"+name, string(data))
		expect(t, a.transfer("Un:", false, replace, source).Failures, []any{})
		return "Un:" + name
	}
	page := func(file int, page int, turns int) params {
		return params{"file": file, "page": page, "turns": turns}
	}
	open := func(ids ...string) (string, []any) {
		result := a.mustCall("pdf.open", params{"ids": ids}).(map[string]any)
		return result["doc"].(string), result["files"].([]any)
	}

	id := put("a.pdf", numberedPDF(t, 200, 300, 500))
	doc, files := open(id)
	first := files[0].(map[string]any)
	expect(t, []any{len(files), first["count"], first["certified"], first["width"].(float64) > first["height"].(float64)}, []any{1, 3, false, true})

	// The pictures of the pages.
	resource, err := a.Load("/pdf", doc+"/0/1/600")
	a.noError(err)
	config, kind, err := image.DecodeConfig(bytes.NewReader(resource.Data))
	a.noError(err)
	expect(t, []any{config.Width, kind}, []any{600, "jpeg"})
	for _, name := range []string{"", "9/0/0/100", doc + "/1/0/100", doc + "/0/3/100", doc + "/0/-1/100", doc + "/0/0/0", doc + "/x"} {
		if _, err := a.Load("/pdf", name); err == nil {
			t.Fatal(name)
		}
	}

	save := func(name string, pages ...params) string {
		t.Helper()
		result := a.mustCall("pdf.save", params{"doc": doc, "name": name, "target": "Un:", "pages": pages}).(map[string]any)
		return describePDF(t, read(result["id"].(string)))
	}
	expect(t, save("même", page(0, 0, 0), page(0, 1, 1), page(0, 2, -1)), "200 300@90 500@270")
	expect(t, save("ordre", page(0, 2, 0), page(0, 0, 2)), "500 200@180")
	expect(t, describePDF(t, read(id)), "200 300 500")

	// Add another document and an image.
	b := a.write(a.pc+"/b.pdf", string(numberedPDF(t, 100, 700)))
	picture := image.NewNRGBA(image.Rect(0, 0, 400, 600))
	var encoded bytes.Buffer
	a.noError(png.Encode(&encoded, picture))
	c := a.write(a.pc+"/c.png", encoded.String())
	a.host.Next = func() []string { return []string{b, c} }
	expect(t, len(a.mustCall("pdf.add", params{"id": doc}).([]any)), 2)
	expect(t, save("réuni", page(1, 1, 0), page(0, 1, 0), page(2, 0, 0), page(1, 0, 0), page(0, 0, 1)), "700 300 600 100 200@90")

	// The pages that were scanned.
	a.mustCall("scan.start", params{"id": "Un:"})
	a.noError(os.WriteFile(a.scanner.cameraPath(), scenePhoto(t, 0, 600, 800), 0o600))
	a.mustCall("scan", params{})
	expect(t, a.mustCall("pdf.addScan", params{"id": doc}).([]any)[0].(map[string]any)["count"], 1)
	expect(t, a.mustCall("scan", params{}), nil)
	expect(t, save("scan", page(0, 0, 0), page(3, 0, 0)), "200 566")

	// What isn't possible.
	for _, pages := range [][]params{{}, {page(0, 3, 0)}, {page(4, 0, 0)}, {page(-1, 0, 0)}, {page(0, 1, 0), page(0, 1, 0)}} {
		if _, message := a.call("pdf.save", params{"doc": doc, "name": "x", "target": "Un:", "pages": pages}); message == "" {
			t.Fatal(pages)
		}
	}
	if _, message := a.call("pdf.save", params{"doc": doc, "name": "a/b", "target": "Un:", "pages": []params{page(0, 0, 0)}}); message != string(errName) {
		t.Fatal(message)
	}

	// Replace the original, but only if it is still the same.
	input := params{"doc": doc, "replace": true, "pages": []params{page(0, 1, 0)}}
	put("a.pdf", numberedPDF(t, 100, 100, 100, 100))
	if _, message := a.call("pdf.save", input); message != string(errPDFChanged) {
		t.Fatal(message)
	}
	a.mustCall("pdf.close", params{"id": doc})
	if _, message := a.call("pdf.save", input); message != string(errPDFClosed) {
		t.Fatal(message)
	}
	doc, _ = open(id)
	input["doc"] = doc
	expect(t, a.mustCall("pdf.save", input), params{"id": id, "name": "a.pdf", "dir": "Un:"})
	expect(t, describePDF(t, read(id)), "100")
	a.mustCall("pdf.close", params{"id": doc})
	if left, _ := os.ReadDir(filepath.Join(a.dir, "pdf")); len(left) > 0 {
		t.Fatal("the copies were not deleted")
	}

	// Several documents become a new one.
	doc, files = open(id, b)
	expect(t, len(files), 2)
	input["doc"] = doc
	if _, message := a.call("pdf.save", input); message == "" {
		t.Fatal("there is no original")
	}
	a.mustCall("pdf.close", params{"id": doc})

	// Files that can't be read.
	if _, message := a.call("pdf.open", params{"ids": []string{a.write(a.pc+"/faux.pdf", "%PDF-1.4 nothing")}}); message != string(errPDF) {
		t.Fatal(message)
	}
	conf := model.NewStatelessConfiguration()
	conf.UserPW, conf.OwnerPW = "secret", "secret"
	a.noError(api.EncryptFile(context.Background(), b, a.pc+"/chiffré.pdf", conf))
	if _, message := a.call("pdf.open", params{"ids": []string{a.pc + "/chiffré.pdf"}}); message != string(errPDF) {
		t.Fatal(message)
	}
	// Everybody can read this one, but the author doesn't want any changes.
	conf = model.NewStatelessConfiguration()
	conf.OwnerPW, conf.Permissions = "secret", model.PermissionsNone
	a.noError(api.EncryptFile(context.Background(), b, a.pc+"/bloqué.pdf", conf))
	doc, _ = open(a.pc + "/bloqué.pdf")
	if _, message := a.call("pdf.save", params{"doc": doc, "name": "x", "target": "Un:", "pages": []params{page(0, 1, 0)}}); message != string(errPDFProtected) {
		t.Fatal(message)
	}
	a.mustCall("pdf.close", params{"id": doc})

	// Filling out forms is allowed here, which includes signing them.
	conf.Permissions = model.PermissionsNone + model.PermissionFillRev3
	a.noError(api.EncryptFile(context.Background(), b, a.pc+"/formulaire.pdf", conf))
	doc, _ = open(a.pc + "/formulaire.pdf")
	signed := page(0, 0, 0)
	signed["strokes"] = []params{{"points": [][2]float64{{0.1, 0.1}, {0.2, 0.3}, {0.3, 0.1}}, "width": 0.01, "color": []int{0, 0, 0}}}
	expect(t, save("signé", signed, page(0, 1, 0)), "100 700")
	if _, message := a.call("pdf.save", params{"doc": doc, "name": "x", "target": "Un:", "pages": []params{page(0, 1, 0), page(0, 0, 0)}}); message != string(errPDFProtected) {
		t.Fatal(message)
	}
}

// Whatever the author has done with the page, signatures are where the user has
// put them.
func TestPDFStrokes(t *testing.T) {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		t.Log("pages can't be drawn here")
	}
	dir := t.TempDir()
	stroke := pdfStroke{Points: [][2]float64{{0.2, 0.1}, {0.3, 0.1}, {0.4, 0.1}, {0.4, 0.15}}, Width: 0.02, Color: [3]float64{1, 0, 0}}

	for rotation := range 4 {
		data := numberedPDF(t, 600)
		document, err := api.ReadAndValidate(t.Context(), bytes.NewReader(data), pdfConfiguration())
		if err != nil {
			t.Fatal(err)
		}
		dict, _, _, _ := document.PageDict(t.Context(), 1, false)
		dict["Rotate"] = types.Integer(rotation * 90)
		// Not everything of the page is visible.
		dict["CropBox"] = types.NewRectangle(50, 100, 450, 750).Array()
		// Other programs don't always clean up.
		if err := document.AppendContent(dict, []byte("0.5 0 0 0.5 30 30 cm")); err != nil {
			t.Fatal(err)
		}
		path := fmt.Sprintf("%s/%d.pdf", dir, rotation)
		if err := api.WriteContextFile(t.Context(), document, path); err != nil {
			t.Fatal(err)
		}

		for _, pages := range [][]pdfPage{
			{{Strokes: []pdfStroke{stroke}}},
			{{File: 0, Turns: 1, Strokes: []pdfStroke{stroke}}, {File: 1}},
		} {
			result, err := assemble([]*pdfFile{{path: path, Count: 1}, {path: path, Count: 1}}, pages)
			if err != nil {
				t.Fatal(err)
			}
			output := path + ".neu.pdf"
			if err := api.WriteContextFile(t.Context(), result, output); err != nil {
				t.Fatal(err)
			}
			written, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			expect(t, len(strings.Fields(describePDF(t, written))), len(pages))
			if _, err := exec.LookPath("pdftoppm"); err != nil {
				continue
			}
			if message, err := exec.Command("pdftoppm", "-png", "-singlefile", "-cropbox", "-scale-to-x", "400", "-scale-to-y", "-1", output, output).CombinedOutput(); err != nil {
				t.Fatal(string(message))
			}
			file, err := os.ReadFile(output + ".png")
			if err != nil {
				t.Fatal(err)
			}
			picture, _, err := image.Decode(bytes.NewReader(file))
			if err != nil {
				t.Fatal(err)
			}
			at := func(x, y float64) bool {
				if pages[0].Turns == 1 {
					x, y = 1-y, x
				}
				r, g, _, _ := color.RGBAModel.Convert(picture.At(int(x*float64(picture.Bounds().Dx())), int(y*float64(picture.Bounds().Dy())))).RGBA()
				return r > 0xc000 && g < 0x4000
			}
			expect(t, []bool{at(0.2, 0.1), at(0.3, 0.1), at(0.4, 0.147), at(0.1, 0.1), at(0.3, 0.2), at(0.9, 0.9)},
				[]bool{true, true, true, false, false, false})
		}
	}
}

func TestContains(t *testing.T) {
	for _, size := range []int{0, 1<<16 - 5, 1<<16 - 1, 1 << 16, 200_000} {
		text := strings.Repeat("x", size) + "/ByteRange"
		for input, expected := range map[string]bool{text: true, text + "[0]": true, text[:len(text)-1]: false} {
			found, err := contains(strings.NewReader(input), []byte("/ByteRange"))
			if err != nil || found != expected {
				t.Error(size, len(input), found, err)
			}
		}
	}
}
