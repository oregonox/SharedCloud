// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func scenePhoto(t *testing.T, number int, w, h int) []byte {
	t.Helper()
	var output bytes.Buffer
	if err := jpeg.Encode(&output, scenes[number].draw(w, h), nil); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

// Check everything that a program needs for opening the file. Returns the size
// of the pages.
func checkPDF(t *testing.T, data []byte) []string {
	t.Helper()
	text := string(data)
	tail := regexp.MustCompile(`(?s)trailer\n<</Size (\d+) /Root 1 0 R>>\nstartxref\n(\d+)\n%%EOF\n$`).FindStringSubmatch(text)
	if !strings.HasPrefix(text, "%PDF-1.4\n") || tail == nil {
		t.Fatal("not a PDF file")
	}
	start, _ := strconv.Atoi(tail[2])
	lines := strings.Split(text[start:], "\n")
	expect(t, lines[:3], []string{"xref", "0 " + tail[1], "0000000000 65535 f "})
	count, _ := strconv.Atoi(tail[1])
	for i := 1; i < count; i++ {
		offset, _ := strconv.Atoi(lines[i+2][:10])
		if !strings.HasPrefix(text[offset:], strconv.Itoa(i)+" 0 obj\n") {
			t.Fatal("wrong offset of object", i)
		}
	}
	for _, match := range regexp.MustCompile(`/Length (\d+)>>\nstream\n`).FindAllStringSubmatchIndex(text, -1) {
		length, _ := strconv.Atoi(text[match[2]:match[3]])
		if !strings.HasPrefix(text[match[1]+length:], "\nendstream\n") {
			t.Fatal("wrong length")
		}
	}

	var sizes []string
	for _, match := range regexp.MustCompile(`/MediaBox \[0 0 ([\d. ]+)\]`).FindAllStringSubmatch(text, -1) {
		sizes = append(sizes, match[1])
	}
	return sizes
}

func TestScan(t *testing.T) {
	a := newTestAppFor(t, "android", map[string]string{"Un": fakeCloud})
	step := a.mustCall("setup.vault", params{"cloud": "Un", "folder": "Coffre"}).(map[string]any)
	end := func(name string) string { return step[name].(string)[len(step[name].(string))-4:] }
	result := a.mustCall("setup.create", params{"password": end("password"), "password2": end("password2")}).(map[string]any)
	vault := result["remote"].(string) + ":"
	files := filepath.Join(a.dir, "scan")

	var next []string
	a.host.Next = func() []string { return next }
	take := func(number int, w, h int) {
		path := a.pc + "/photo.jpg"
		a.noError(os.WriteFile(path, scenePhoto(t, number, w, h), 0o600))
		next = []string{path}
	}
	pages := func(session any) []any { return session.(map[string]any)["pages"].([]any) }
	page := func(session any, i int) map[string]any { return pages(session)[i].(map[string]any) }

	expect(t, a.mustCall("scan", params{}), nil)
	if _, message := a.call("scan.photo", params{}); message != string(errNoScan) {
		t.Fatal(message)
	}

	// The user can close the camera without taking a photo.
	expect(t, len(pages(a.mustCall("scan.start", params{"id": vault}))), 0)
	expect(t, len(pages(a.mustCall("scan.photo", params{}))), 0)

	take(1, 1200, 1600)
	first := page(a.mustCall("scan.photo", params{}), 0)
	expect(t, []any{first["found"], first["mode"], first["width"], first["height"]}, []any{true, "color", 1050, 1400})
	corner := first["corners"].([]any)[0].(map[string]any)
	if x, y := corner["x"].(float64), corner["y"].(float64); x < 0.18 || x > 0.22 || y < 0.13 || y > 0.17 {
		t.Fatal(corner)
	}
	id := first["id"].(string)

	// Everything that can be changed.
	for _, change := range []params{
		{"mode": "gray"}, {"turns": 5}, {"mode": "ink"},
		{"corners": []params{{"x": 0.1, "y": 0.1}, {"x": 0.9, "y": 0.1}, {"x": 0.9, "y": 0.6}, {"x": 0.1, "y": 0.6}}},
	} {
		change["id"] = id
		a.mustCall("scan.change", change)
	}
	twisted := []params{{"x": 0.9, "y": 0.1}, {"x": 0.1, "y": 0.1}, {"x": 0.9, "y": 0.6}, {"x": 0.1, "y": 0.6}}
	if _, message := a.call("scan.change", params{"id": id, "corners": twisted}); message == "" {
		t.Fatal("twisted page")
	}
	first = page(a.mustCall("scan", params{}), 0)
	expect(t, []any{first["turns"], first["mode"], first["version"]}, []any{1, "ink", 4})
	for _, name := range []string{"/photo", "/4"} {
		resource, err := a.Load("/scan", id+name)
		a.noError(err)
		config, _, err := image.DecodeConfig(bytes.NewReader(resource.Data))
		a.noError(err)
		// The page is wide, but was turned.
		if config.Width >= config.Height {
			t.Fatal(name, config.Width, config.Height)
		}
	}
	for _, name := range []string{"", "9/1", "../etat"} {
		if _, err := a.Load("/scan", name); err == nil {
			t.Fatal(name)
		}
	}

	// The next page starts like the last one.
	take(3, 900, 1200)
	expect(t, page(a.mustCall("scan.photo", params{}), 1)["mode"], "ink")
	a.mustCall("scan.change", params{"id": "2", "mode": "color"})

	// Take a photo again.
	take(10, 900, 1200)
	again := a.mustCall("scan.photo", params{"id": id})
	expect(t, []any{len(pages(again)), page(again, 0)["id"], page(again, 0)["mode"], page(again, 0)["turns"]}, []any{2, "3", "ink", 0})

	// Android has ended the app while the camera was open.
	take(4, 900, 1200)
	a.noError(os.Rename(next[0], a.scanner.cameraPath()))
	expect(t, page(a.mustCall("scan", params{}), 2)["found"], true)
	a.mustCall("scan.change", params{"id": "4", "mode": "gray"})

	// Something that isn't a photo doesn't destroy the other pages.
	next = []string{a.write(a.pc+"/photo.jpg", "nothing")}
	if _, message := a.call("scan.photo", params{}); message != string(errPhoto) {
		t.Fatal(message)
	}
	a.write(a.scanner.cameraPath(), "nothing")
	expect(t, len(pages(a.mustCall("scan", params{}))), 3)
	a.host.Next = func() []string { return nil }

	for _, name := range []string{"", " ", ".pdf", "a/b", "a:b", "CON"} {
		if _, message := a.call("scan.save", params{"name": name}); message != string(errName) {
			t.Fatal(name, message)
		}
	}
	for _, name := range []string{"Facture d'été.pdf", "Facture d'été (1).pdf"} {
		result := a.mustCall("scan.save", params{"name": " Facture d'été "}).(map[string]any)
		expect(t, result, params{"id": vault + name, "name": name, "dir": vault})
		data, err := a.readImage(t.Context(), vault+name)
		a.noError(err)
		if strings.HasSuffix(name, "été.pdf") {
			sizes := checkPDF(t, data)
			expect(t, len(sizes), 3)
			expect(t, sizes[1], "595.28 841.89")
			t.Log(len(data), sizes)
			if dir := os.Getenv("MESDRIVES_TEST_PICTURES"); dir != "" {
				a.noError(os.WriteFile(dir+"/scan.pdf", data, 0o600))
			}

			// Nothing is left behind.
			if _, err := os.Stat(files); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("the photos were not deleted")
			}
			expect(t, a.mustCall("scan", params{}), nil)
			a.mustCall("scan.start", params{"id": vault})
			a.noError(os.WriteFile(a.scanner.cameraPath(), scenePhoto(t, 0, 600, 800), 0o600))
			expect(t, len(pages(a.mustCall("scan", params{}))), 1)
		}
	}
	expect(t, a.host.IsWorking("transfer"), 0)

	// The pages are kept if the folder can't be used, so they can be saved
	// elsewhere.
	a.mustCall("scan.start", params{"id": "Autre:Dossier"})
	a.noError(os.WriteFile(a.scanner.cameraPath(), scenePhoto(t, 0, 600, 800), 0o600))
	a.mustCall("scan", params{})
	if _, message := a.call("scan.save", params{"name": "a"}); message == "" {
		t.Fatal("saved nowhere")
	}
	expect(t, len(pages(a.mustCall("scan", params{}))), 1)
	expect(t, a.mustCall("scan.export", params{"name": "a"}), false)
	a.host.Target = func() string { return a.pc + "/ailleurs.pdf" }
	expect(t, a.mustCall("scan.export", params{"name": "a"}), true)
	data, err := os.ReadFile(a.pc + "/ailleurs.pdf")
	a.noError(err)
	checkPDF(t, data)
	expect(t, a.mustCall("scan", params{}), nil)

	// The user doesn't want the scan anymore.
	a.mustCall("scan.start", params{"id": vault})
	a.noError(os.WriteFile(a.scanner.cameraPath(), scenePhoto(t, 0, 600, 800), 0o600))
	a.mustCall("scan", params{})
	expect(t, len(pages(a.mustCall("scan.remove", params{"id": "1"}))), 0)
	a.mustCall("scan.cancel", params{})
	if _, err := os.Stat(files); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the photos were not deleted")
	}
}
