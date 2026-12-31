// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A small document with a line of text for every string.
func textPDF(rotate int, pages ...[]string) []byte {
	var out bytes.Buffer
	var offsets []int
	object := func(content string) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offsets), content)
	}
	out.WriteString("%PDF-1.4\n")
	object("<</Type/Catalog/Pages 2 0 R>>")
	var kids strings.Builder
	for i := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", 4+2*i)
	}
	object(fmt.Sprintf("<</Type/Pages/Count %d/Kids[%s]/MediaBox[0 0 200 400]/Rotate %d>>", len(pages), kids.String(), rotate))
	object("<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>")
	for i, lines := range pages {
		object(fmt.Sprintf("<</Type/Page/Parent 2 0 R/Resources<</Font<</F1 3 0 R>>>>/Contents %d 0 R>>", 5+2*i))
		var content strings.Builder
		content.WriteString("BT /F1 10 Tf 12 TL 20 300 Td\n")
		for _, line := range lines {
			fmt.Fprintf(&content, "<%x> Tj T*\n", line)
		}
		content.WriteString("ET")
		object(fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", content.Len(), content.String()))
	}
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, start)
	return out.Bytes()
}

func officeFile(t *testing.T, parts map[string]string) string {
	t.Helper()
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for name, content := range parts {
		part, err := archive.Create(name)
		if err == nil {
			_, err = part.Write([]byte(content))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestPDFText(t *testing.T) {
	// "é" is one byte in this encoding.
	document := [][]string{{"Contrat d'assurance", "Une phrase qui conti-", "nue ici, \xe9t\xe9"}, {}, {"Fin de l'assurance"}}
	for _, rotate := range []int{0, 90, 180, 270} {
		pages, err := readPDFText(textPDF(rotate, document...), "")
		if err != nil {
			t.Fatal(err)
		}
		expect(t, []string{pages[0].text, pages[1].text, pages[2].text},
			[]string{"Contrat d'assurance\nUne phrase qui conti-\nnue ici, été", "", "Fin de l'assurance"})

		matches := searchPages(pages, "Assurance")
		if len(matches) != 2 || matches[0].Page != 0 || matches[1].Page != 2 || len(matches[0].Boxes) != 1 {
			t.Fatal(matches)
		}
		// Turn the page back to how it is stored.
		box := matches[0].Boxes[0]
		for range (360 - rotate) / 90 % 4 {
			box = [4]float64{1 - box[3], box[0], 1 - box[1], box[2]}
		}
		x, y, width := box[0]*200, 400-box[3]*400, (box[2]-box[0])*200
		if x < 60 || x > 70 || y < 297 || y > 299 || width < 45 || width > 55 {
			t.Fatal(rotate, box, x, y, width)
		}
		// A word in two lines.
		if matches = searchPages(pages, "continue ICI"); len(matches) != 1 || len(matches[0].Boxes) != 2 {
			t.Fatal(matches)
		}
		// There is no such phrase.
		if matches = searchPages(pages, "ete contrat"); len(matches) != 2 {
			t.Fatal(matches)
		}
		expect(t, len(searchPages(pages, "rien")), 0)
	}
	if _, err := readPDFText([]byte("%PDF-1.4 nothing"), ""); err == nil {
		t.Fatal("not a PDF")
	}
}

func TestPDFFonts(t *testing.T) {
	m := parseCMap([]byte(`/CIDInit /ProcSet findresource begin begincmap 1 begincodespacerange <0000> <FFFF>
		endcodespacerange 2 beginbfchar <0003> <0020> <0010> <00660069> endbfchar
		2 beginbfrange <0020> <0022> <0041> <0030> <0031> [<00E9> <D83DDE00>] endbfrange endcmap`))
	font := &pdfTextFont{composite: true, codes: m, toUnicode: m, widths: map[uint32]float64{0x20: 700}, width: 1000, unit: 0.001}
	text, all := "\x00\x20\x00\x22\x00\x03\x00\x10\x00\x30\x00\x31", ""
	for text != "" {
		part, _, code := font.next(text)
		all += part
		text = text[code.length:]
	}
	expect(t, all, "AC fié😀")
	expect(t, []string{textOfGlyph("eacute"), textOfGlyph("f_f_i"), textOfGlyph("uni00E9.sc"), textOfGlyph("u1F600"), textOfGlyph("g12")},
		[]string{"é", "ffi", "é", "😀", ""})

	scanner := pdfScanner{data: []byte("[(a\\(b\\051\\\nc) -12.5 <4 1>] TJ % note\n/A#20b <</K [1 2]>> BDC")}
	expect(t, scanner.next(), []any{"a(b)c", -12.5, "A"})
	expect(t, []any{scanner.next(), scanner.next(), scanner.next(), scanner.next(), scanner.next()},
		[]any{"TJ", "A b", map[string]any{"K": []int{1, 2}}, "BDC", nil})
	scanner = pdfScanner{data: []byte("\x01 EI \x02\x03 EI Q")}
	scanner.skipImage()
	expect(t, scanner.next(), "Q")
	// Nothing may crash or take forever.
	for _, broken := range []string{"[[[[", "<<", "(((", "<", "/", strings.Repeat("[", 100000), "\\", "<< /a"} {
		scanner = pdfScanner{data: []byte(broken)}
		for range len(broken) + 1 {
			scanner.next()
		}
	}
}

func TestDocumentText(t *testing.T) {
	dir := t.TempDir()
	read := func(name string, content string) string {
		t.Helper()
		path := filepath.Join(dir, "x")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		text, err := readDocumentText(path, name)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(strings.Fields(text), " ")
	}
	const word = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
	expect(t, read("a.docx", officeFile(t, map[string]string{
		"word/document.xml": `<?xml version="1.0"?><w:document ` + word + `><w:body><w:p><w:r><w:t>Con</w:t></w:r><w:r><w:t xml:space="preserve">trat </w:t><w:tab/><w:t>signé</w:t></w:r></w:p>
			<w:p><w:r><w:instrText>PAGE</w:instrText><w:delText>non</w:delText><w:t>Suite &amp; fin</w:t></w:r></w:p></w:body></w:document>`,
		"word/header1.xml":  `<w:hdr ` + word + `><w:p><w:r><w:t>En-tête</w:t></w:r></w:p></w:hdr>`,
		"word/settings.xml": `<w:settings ` + word + `>non</w:settings>`,
	})), "Contrat signé Suite & fin En-tête")
	expect(t, read("a.xlsx", officeFile(t, map[string]string{
		"xl/sharedStrings.xml":     `<sst><si><t>Loyer</t></si><si><r><t>Jan</t></r><r><t>vier</t></r></si></sst>`,
		"xl/worksheets/sheet1.xml": `<worksheet><sheetData><row><c t="s"><v>0</v></c><c><f>1+1</f><v>850.5</v></c><c t="inlineStr"><is><t>ici</t></is></c></row></sheetData></worksheet>`,
	})), "Loyer Janvier 850.5 ici")
	expect(t, read("a.pptx", officeFile(t, map[string]string{
		"ppt/slides/slide10.xml": `<p:sld xmlns:p="p" xmlns:a="a"><a:p><a:r><a:t>dix</a:t></a:r></a:p></p:sld>`,
		"ppt/slides/slide2.xml":  `<p:sld xmlns:p="p" xmlns:a="a"><a:p><a:r><a:t>deux</a:t></a:r></a:p></p:sld>`,
	})), "deux dix")
	expect(t, read("a.odt", officeFile(t, map[string]string{
		"content.xml": `<office:document-content xmlns:office="o" xmlns:text="t" xmlns:number="urn:oasis:names:tc:opendocument:xmlns:datastyle:1.0"><number:date-style><number:text>non</number:text></number:date-style><office:text><text:h>Titre</text:h><text:p>Un<text:s text:c="3"/>mot<text:line-break/>puis <text:span>deux</text:span></text:p></office:text></office:document-content>`,
	})), "Titre Un mot puis deux")
	expect(t, read("a.TXT", "caf\xe9"), "café")
	expect(t, read("a.pdf", string(textPDF(0, []string{"un"}, []string{"deux"}))), "un deux")
	expect(t, read("a.pdf", string(textPDF(0, []string{}))), "")
	// This is still a PDF.
	if _, err := readDocumentText(filepath.Join(dir, "x"), "a.docx"); err == nil {
		t.Fatal("not a document")
	}
}

func TestTextQuery(t *testing.T) {
	find := func(query string, text string) snippet {
		q := newTextQuery(query)
		if !q.matches(foldText(text)) {
			return snippet{}
		}
		return q.snippet(text)
	}
	expect(t, find("ASSURANCE", "Page une\fVotre contrat\n d’assurance  habitation\fFin"),
		snippet{Before: "Votre contrat d’", Match: "assurance", After: " habitation", Page: 2})
	expect(t, find("coeur ete", "Cet été-là, le Cœur"), snippet{Before: "Cet été-là, le ", Match: "Cœur"})
	// Only the start of words counts.
	expect(t, find("art", "partir"), snippet{})
	expect(t, find("art", "partir en article"), snippet{Before: "partir en ", Match: "art", After: "icle"})
	expect(t, find("docu ment", "un docu-\nment"), snippet{})
	expect(t, find("document", "un docu-\nment"), snippet{Before: "un ", Match: "docu- ment"})
	long := find("milieu", strings.Repeat("avant ", 50)+"milieu"+strings.Repeat(" après", 50))
	if !strings.HasPrefix(long.Before, "…avant ") || !strings.HasSuffix(long.After, " après…") || len([]rune(long.Before)) > 52 {
		t.Fatal(long)
	}
}

func last4(password any) string {
	text := password.(string)
	return text[len(text)-4:]
}

func TestContents(t *testing.T) {
	for _, platform := range []string{"windows", "android"} {
		t.Run(platform, func(t *testing.T) {
			a := newTestAppFor(t, platform, map[string]string{"Cloud": fakeCloud})
			defer a.Stop()
			step := a.mustCall("setup.vault", params{"cloud": "Cloud", "folder": "Coffre"}).(map[string]any)
			vault := a.mustCall("setup.create", params{"password": last4(step["password"]), "password2": last4(step["password2"])}).(map[string]any)["remote"].(string)
			cloud := a.clouds + "/Cloud/"
			a.write(cloud+"Papiers/contrat.pdf", string(textPDF(0, []string{"Page un"}, []string{"Votre assurance habitation"})))
			a.write(cloud+"Papiers/scan.pdf", string(textPDF(0, []string{})))
			a.write(cloud+"Papiers/cassé.docx", "rien")
			a.write(cloud+"Papiers/photo.jpg", "assurance")
			a.write(cloud+"Autres/autre.txt", "assurance")
			a.write(a.pc+"/Documents/note.txt", "Assurance de la voiture")
			local := a.write(a.pc+"/lettre.txt", "Mon assurance secrète")
			expect(t, a.transfer(vault+":", false, keepBoth, filepath.ToSlash(local)).Files, 1)
			forget(vault + ":")

			status := func() map[string]any { return a.mustCall("contents", params{}).(map[string]any) }
			settled := func(documents int) func() bool {
				return func() bool {
					s := status()
					return s["reading"] == false && s["documents"] == float64(documents)
				}
			}
			find := func(query string) string {
				t.Helper()
				result := a.mustCall("contents.find", params{"query": query, "places": []string{"Cloud:", vault + ":", a.pc}, "hidden": false})
				var found []string
				for _, item := range result.(map[string]any)["items"].([]any) {
					item := item.(map[string]any)
					s := item["snippet"].(map[string]any)
					found = append(found, fmt.Sprint(item["place"], ">", item["name"], ":", s["before"], "[", s["match"], "]", s["after"]))
				}
				return strings.ReplaceAll(strings.Join(found, "|"), a.pc, "PC")
			}
			a.Start()
			expect(t, find("assurance"), "")

			// Nothing is downloaded without Wi-Fi.
			a.host.SetMetered(true)
			a.mustCall("contents.set", params{"id": "Cloud:Papiers", "add": true})
			a.wait("waiting", func() bool { s := status(); return s["waiting"] == true && s["reading"] == false })
			expect(t, find("assurance"), "")
			a.mustCall("contents.set", params{"id": a.pc + "/Documents", "add": true})
			a.wait("local", settled(1))
			expect(t, find("assurance"), "PC>note.txt:[Assurance] de la voiture")

			// Hidden files are only found on request, but the place itself may be hidden.
			a.write(a.pc+"/Documents/.caché/note.txt", "assurance cachée")
			a.mustCall("contents.set", params{"id": a.pc + "/Documents", "add": true})
			a.wait("hidden", settled(2))
			expect(t, find("cachée"), "")
			for place, total := range map[string]int{a.pc + "/Documents/.caché": 1, a.pc + "/Documents": 0} {
				result, err := a.contents.search("cachée", []string{place}, false)
				a.noError(err)
				expect(t, result.Total, total)
			}
			a.noError(os.RemoveAll(filepath.FromSlash(a.pc + "/Documents/.caché")))
			a.mustCall("contents.check", params{})
			a.wait("removed", settled(1))

			a.host.SetMetered(false)
			a.mustCall("contents.check", params{})
			a.wait("cloud", settled(2))
			s := status()
			expect(t, []any{s["empty"], s["failed"], s["waiting"]}, []any{1, 1, false})
			a.mustCall("contents.set", params{"id": a.pc + "/Documents", "add": false})
			expect(t, find("assur habi"), "Cloud:>contrat.pdf:Votre [assur]ance habitation")
			expect(t, find("voiture"), "")

			// Encrypted folders can be chosen too, but nothing is readable.
			a.mustCall("contents.set", params{"id": vault + ":", "add": true})
			a.wait("vault", settled(2))
			expect(t, find("secrete"), vault+":>lettre.txt:Mon assurance [secrète]")
			a.noError(filepath.Walk(a.contents.dir, func(path string, info os.FileInfo, err error) error {
				if err != nil || info.IsDir() {
					return err
				}
				data, err := os.ReadFile(path)
				if bytes.Contains(data, []byte("assurance")) || bytes.Contains(data, []byte("lettre")) || strings.Contains(path, "lettre") {
					t.Fatal(path + " is not encrypted")
				}
				return err
			}))

			// Texts follow their documents.
			a.mustCall("rename", params{"id": "Cloud:Papiers", "name": "Dossiers"})
			a.wait("renamed", settled(2))
			expect(t, status()["folders"], []string{"Cloud:Dossiers", vault + ":"})
			expect(t, find("habitation"), "Cloud:>contrat.pdf:Votre assurance [habitation]")
			a.write(cloud+"Dossiers/nouveau.md", "Une nouvelle assurance")
			a.mustCall("mkdir", params{"id": "Cloud:Dossiers", "name": "Vide"})
			a.wait("added", settled(3))
			a.mustCall("delete", params{"ids": []string{"Cloud:Dossiers/contrat.pdf"}})
			expect(t, find("habitation"), "")

			// They are still there after closing the app.
			other := newContents(a.App)
			result, err := other.search("nouvelle", []string{"Cloud:"}, false)
			a.noError(err)
			expect(t, result.Total, 1)

			a.mustCall("connection.delete", params{"name": vault})
			expect(t, status()["folders"], []string{"Cloud:Dossiers"})
			expect(t, find("secrete"), "")
			a.mustCall("contents.set", params{"id": "Cloud:", "add": true})
			expect(t, status()["folders"], []string{"Cloud:"})
			a.wait("whole cloud", settled(2))
			a.mustCall("contents.set", params{"id": "Cloud:", "add": false})
			a.wait("nothing", func() bool { _, err := os.Stat(a.contents.dir); return os.IsNotExist(err) })
			expect(t, find("assurance"), "")
		})
	}
}
