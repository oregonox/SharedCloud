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
	"math"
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
		data, err := a.readImage(t.Context(), id)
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
	expect(t, len(a.mustCall("pdf.add", params{"id": doc}).(map[string]any)["files"].([]any)), 2)
	expect(t, save("réuni", page(1, 1, 0), page(0, 1, 0), page(2, 0, 0), page(1, 0, 0), page(0, 0, 1)), "700 300 600 100 200@90")

	// The pages that were scanned.
	a.mustCall("scan.start", params{"id": "Un:"})
	a.noError(os.WriteFile(a.scanner.cameraPath(), scenePhoto(t, 0, 600, 800), 0o600))
	a.mustCall("scan", params{})
	expect(t, a.mustCall("pdf.addScan", params{"id": doc}).(map[string]any)["files"].([]any)[0].(map[string]any)["count"], 1)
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
	replaced := a.mustCall("pdf.save", input).(map[string]any)
	expect(t, []any{replaced["id"], replaced["name"], replaced["dir"]}, []any{id, "a.pdf", "Un:"})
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
	locked := a.mustCall("pdf.open", params{"ids": []string{b, a.pc + "/chiffré.pdf"}}).(map[string]any)
	expect(t, []any{locked["locked"], locked["wrong"], locked["files"]}, []any{"chiffré.pdf", false, nil})
	doc = locked["doc"].(string)
	expect(t, a.mustCall("pdf.unlock", params{"id": doc, "password": "Secret"}), params{"locked": "chiffré.pdf", "wrong": true})
	expect(t, len(a.mustCall("pdf.unlock", params{"id": doc, "password": "secret"}).(map[string]any)["files"].([]any)), 2)
	expect(t, save("ouvert", page(1, 1, 0), page(0, 0, 0)), "700 100")
	if _, message := a.call("pdf.unlock", params{"id": doc, "password": "secret"}); message == "" {
		t.Fatal("nothing is locked")
	}
	a.mustCall("pdf.close", params{"id": doc})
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
	signed["marks"] = []params{{"box": [][2]float64{{0, 0}, {1, 0}, {0, 1}}, "strokes": []params{{"points": [][2]float64{{0.1, 0.1}, {0.2, 0.3}, {0.3, 0.1}}, "width": 0.01, "color": []int{0, 0, 0}}}}}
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
	mark := pdfMark{
		Box:     [3][2]float64{{0.2, 0.1}, {0.4, 0.1}, {0.2, 0.15}},
		Strokes: []pdfStroke{{Points: [][2]float64{{0, 0}, {0.5, 0}, {1, 0}, {1, 1}}, Width: 0.1, Color: pdfColor{1, 0, 0}}},
	}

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
			{{Marks: []pdfMark{mark}}},
			{{File: 0, Turns: 1, Marks: []pdfMark{mark}}, {File: 1}},
		} {
			result, err := assemble([]*pdfFile{{path: path, Count: 1}, {path: path, Count: 1}}, nil, pages)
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

// Draw a page. Returns nothing if that isn't possible here.
func drawTestPage(t *testing.T, path string, width int, options ...string) image.Image {
	t.Helper()
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		t.Log("pages can't be drawn here")
		return nil
	}
	arguments := append([]string{"-png", "-singlefile", "-scale-to-x", fmt.Sprint(width), "-scale-to-y", "-1"}, options...)
	if message, err := exec.Command("pdftoppm", append(arguments, path, path)...).CombinedOutput(); err != nil {
		t.Fatal(string(message))
	}
	data, err := os.ReadFile(path + ".png")
	if err != nil {
		t.Fatal(err)
	}
	picture, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return picture
}

func TestPDFMarks(t *testing.T) {
	a := newTestAppFor(t, "android", map[string]string{"Un": fakeCloud})
	white := image.NewGray(image.Rect(0, 0, 1000, 1414))
	for i := range white.Pix {
		white.Pix[i] = 255
	}
	// A black line.
	for x := range 1000 {
		for y := 700; y < 720; y++ {
			white.SetGray(x, y, color.Gray{})
		}
	}
	var data bytes.Buffer
	pdf := newPDF(&data)
	for range 2 {
		a.noError(pdf.addPage(white))
	}
	a.noError(pdf.close())
	doc := a.mustCall("pdf.open", params{"ids": []string{a.write(a.pc+"/a.pdf", data.String())}}).(map[string]any)["doc"].(string)

	// The left half is transparent.
	stamp := image.NewNRGBA(image.Rect(0, 0, 200, 100))
	for x := 100; x < 200; x++ {
		for y := range 100 {
			stamp.SetNRGBA(x, y, color.NRGBA{G: 255, A: 255})
		}
	}
	var encoded bytes.Buffer
	a.noError(png.Encode(&encoded, stamp))
	picture := a.write(a.pc+"/tampon.png", encoded.String())
	a.host.Next = func() []string { return nil }
	expect(t, a.mustCall("pdf.image", params{"id": doc}), nil)
	a.host.Next = func() []string { return []string{picture} }
	expect(t, a.mustCall("pdf.image", params{"id": doc}), params{"image": 1, "width": 200, "height": 100})
	resource, err := a.Load("/pdf", doc+"/image/1")
	a.noError(err)
	expect(t, resource.Type, "image/png")
	for _, number := range []string{"0", "2", "x"} {
		if _, err := a.Load("/pdf", doc+"/image/"+number); err == nil {
			t.Fatal(number)
		}
	}

	text := a.mustCall("pdf.text", params{"text": "Évelyne Çelik, 12 € œuvre\n№ 5"}).(map[string]any)
	expect(t, text["height"], 2.5)
	if !strings.HasPrefix(text["path"].(string), "M") || text["width"].(float64) < 8 || text["width"].(float64) > 16 {
		t.Fatal(text)
	}
	for _, wrong := range []string{"", " \n ", "日本", "🙂", strings.Repeat("x", 6000)} {
		if _, message := a.call("pdf.text", params{"text": wrong}); message == "" {
			t.Fatal(wrong)
		}
	}

	box := func(x, y, width, height float64) [][2]float64 {
		return [][2]float64{{x, y}, {x + width, y}, {x, y + height}}
	}
	marks := []params{
		{"box": box(0.1, 0.1, 0.4, 0.1), "image": 1},
		{"box": box(0.1, 0.3, 0.2, 0.1), "text": "I", "color": []int{0, 0, 1}},
		{"box": box(0.1, 0.45, 0.8, 0.1), "highlight": true, "strokes": []params{
			{"points": [][2]float64{{0, 0.5}, {1, 0.5}}, "width": 0.1, "color": []int{1, 1, 0}}}},
	}
	page := params{"file": 0, "page": 0, "marks": marks}
	save := func(name string, options params) (string, map[string]any) {
		t.Helper()
		input := params{"doc": doc, "name": name, "target": a.pc, "pages": []params{page, {"file": 0, "page": 1, "marks": marks[:1]}}}
		for key, value := range options {
			input[key] = value
		}
		result := a.mustCall("pdf.save", input).(map[string]any)
		return result["id"].(string), result
	}
	path, _ := save("signé", nil)
	if drawn := drawTestPage(t, path, 500); drawn != nil {
		at := func(x, y float64) string {
			r, g, b, _ := drawn.At(int(x*500), int(y*float64(drawn.Bounds().Dy()))).RGBA()
			return fmt.Sprintf("%d%d%d", (r+0x4000)>>15, (g+0x4000)>>15, (b+0x4000)>>15)
		}
		// The colors are white, green, blue, yellow, and the line below the yellow.
		expect(t, []string{at(0.2, 0.15), at(0.4, 0.15), at(0.2, 0.35), at(0.5, 0.48), at(0.5, 0.502), at(0.5, 0.6)},
			[]string{"222", "020", "002", "220", "000", "222"})
	}

	// The password is needed for opening it again, and can be changed.
	path, _ = save("secret", params{"password": "mot de passe é"})
	content, err := os.ReadFile(path)
	a.noError(err)
	if !bytes.Contains(content, []byte("/Encrypt")) {
		t.Fatal("not encrypted")
	}
	result := a.mustCall("pdf.open", params{"ids": []string{path}}).(map[string]any)
	expect(t, result["locked"], "secret.pdf")
	doc = result["doc"].(string)
	expect(t, len(a.mustCall("pdf.unlock", params{"id": doc, "password": "mot de passe é"}).(map[string]any)["files"].([]any)), 1)
	a.mustCall("pdf.save", params{"doc": doc, "replace": true, "password": "autre", "pages": []params{{"file": 0, "page": 1}}})
	if _, err := readPDF(path, "mot de passe é"); err != errPDFPassword {
		t.Fatal(err)
	}
	document, err := readPDF(path, "autre")
	a.noError(err)
	expect(t, document.PageCount, 1)

	for _, wrong := range []params{{"image": 2}, {"image": -1}, {"box": box(1e9, 0, 1, 1), "text": "x"}, {"text": "日"}} {
		if _, message := a.call("pdf.save", params{"doc": doc, "name": "x", "target": a.pc, "pages": []params{{"file": 0, "page": 0, "marks": []params{wrong}}}}); message == "" {
			t.Fatal(wrong)
		}
	}
}

func TestShrinkPDF(t *testing.T) {
	a := newTestAppFor(t, "android", map[string]string{"Un": fakeCloud})
	// Something like a photo.
	photo := func(width, height int) *image.RGBA {
		picture := image.NewRGBA(image.Rect(0, 0, width, height))
		for y := range height {
			for x := range width {
				picture.SetRGBA(x, y, color.RGBA{uint8(x*255/width) ^ uint8(x*y%23), uint8(y * 255 / height), uint8(x * y % 61), 255})
			}
		}
		return picture
	}
	source := photo(2400, 3000)
	gray := image.NewGray(source.Rect)
	for i := range gray.Pix {
		gray.Pix[i] = source.Pix[4*i]
	}
	bits := toInk(gray)
	var data bytes.Buffer
	pdf := newPDF(&data)
	for _, page := range []image.Image{source, gray, bits} {
		a.noError(pdf.addPage(page))
	}
	a.noError(pdf.close())
	path := a.write(a.pc+"/grand.pdf", data.String())

	doc := a.mustCall("pdf.open", params{"ids": []string{path}}).(map[string]any)["doc"].(string)
	pages := []params{{"file": 0, "page": 0}, {"file": 0, "page": 1}, {"file": 0, "page": 2}}
	result := a.mustCall("pdf.save", params{"doc": doc, "name": "petit", "target": a.pc, "pages": pages, "shrink": true}).(map[string]any)
	small := result["id"].(string)
	info, err := os.Stat(small)
	a.noError(err)
	expect(t, result["size"], info.Size())
	if int(info.Size()) > data.Len()/2 {
		t.Fatal(data.Len(), info.Size())
	}

	document, err := readPDF(small, "")
	a.noError(err)
	widths := map[int]int{}
	for _, entry := range document.Table {
		if stream, ok := entry.Object.(types.StreamDict); ok && stream.Image() {
			widths[*stream.IntEntry("Width")]++
		}
	}
	// Black and white images are already as small as possible.
	expect(t, widths, map[int]int{1400: 2, 2400: 1})
	before, after := drawTestPage(t, path, 300), drawTestPage(t, small, 300)
	if before != nil {
		sum := 0.0
		for y := range before.Bounds().Dy() {
			for x := range 300 {
				_, g1, _, _ := before.At(x, y).RGBA()
				_, g2, _, _ := after.At(x, y).RGBA()
				sum += math.Abs(float64(g1)-float64(g2)) / 0xffff
			}
		}
		if average := sum / float64(300*before.Bounds().Dy()); average > 0.02 {
			t.Fatal("the page looks different", average)
		}
	}
}

// The version in the document is older than what is used in it.
func TestOldPDF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.pdf")
	data := bytes.Replace(textPDF(0, []string{"text"}), []byte("%PDF-1.4"), []byte("%PDF-1.2"), 1)
	data = bytes.Replace(data, []byte("/Resources<<"), []byte("/Resources<</ExtGState<</G1<</Type/ExtGState/LW 1>>>>"), 1)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := parsePDF(bytes.Clone(data), ""); err == nil {
		t.Fatal("the test document isn't refused anymore")
	}
	document, err := readPDF(path, "")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, document.PageCount, 1)
}
