// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"archive/zip"
	"cmp"
	"encoding/xml"
	"io"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Reading the text of documents.

const (
	// Documents above this size are mostly pictures, and all of them have to be
	// downloaded.
	maxDocumentSize = 60 << 20
	maxDocumentText = 2 << 20
	// The parts of a document are compressed.
	maxDocumentPart = 64 << 20
)

// Which files of a document contain its text. These can end with a star.
var documentParts = map[string][]string{
	"docx": {"word/document.xml", "word/footnotes.xml", "word/endnotes.xml", "word/header*.xml", "word/footer*.xml", "word/comments.xml"},
	"xlsx": {"xl/sharedStrings.xml", "xl/worksheets/sheet*.xml"},
	"pptx": {"ppt/slides/slide*.xml", "ppt/notesSlides/notesSlide*.xml"},
	"odt":  {"content.xml", "styles.xml"},
}

// Different names for the same kind of document.
var documentKinds = map[string]string{
	"pdf":  "pdf",
	"docx": "docx", "docm": "docx", "dotx": "docx",
	"xlsx": "xlsx", "xlsm": "xlsx",
	"pptx": "pptx", "pptm": "pptx", "ppsx": "pptx",
	"odt": "odt", "ott": "odt", "ods": "odt", "ots": "odt", "odp": "odt", "otp": "odt",
	"txt": "txt", "text": "txt", "md": "txt", "csv": "txt", "log": "txt",
}

func documentExtensions() []string {
	var extensions []string
	for extension := range documentKinds {
		extensions = append(extensions, extension)
	}
	return extensions
}

// Read the text of a private copy. Pages of PDF files are separated by form
// feeds. The text is empty if there is none, for example in scanned documents.
func readDocumentText(file string, name string) (string, error) {
	var text string
	var err error
	switch kind := documentKinds[extension(name)]; kind {
	case "":
		return "", errNotFound
	case "txt":
		text, err = readPlainText(file)
	case "pdf":
		var pages []pdfPageText
		pages, err = readPDFTextFile(file, "")
		var out strings.Builder
		for i, page := range pages {
			if i > 0 {
				out.WriteByte('\f')
			}
			if out.WriteString(page.text); out.Len() > maxDocumentText {
				break
			}
		}
		text = out.String()
	default:
		text, err = readOfficeText(file, documentParts[kind])
	}
	if err != nil || strings.TrimSpace(text) == "" {
		return "", err
	}
	if len(text) > maxDocumentText {
		text = text[:maxDocumentText]
	}
	return strings.ToValidUTF8(text, ""), nil
}

func readPlainText(file string) (string, error) {
	in, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer in.Close()
	data, err := io.ReadAll(io.LimitReader(in, maxDocumentText))
	if err != nil {
		return "", err
	}
	// Don't let half a character look like another encoding.
	if len(data) == maxDocumentText {
		for i := 0; i < utf8.UTFMax && !utf8.Valid(data[len(data)-utf8.UTFMax:]); i++ {
			data = data[:len(data)-1]
		}
	}
	return decodeText(data), nil
}

func readOfficeText(file string, parts []string) (string, error) {
	archive, err := zip.OpenReader(file)
	if err != nil {
		return "", errPDF
	}
	defer archive.Close()

	var out strings.Builder
	for _, pattern := range parts {
		var files []*zip.File
		for _, f := range archive.File {
			if ok, _ := path.Match(pattern, f.Name); ok {
				files = append(files, f)
			}
		}
		// The names are numbered.
		slices.SortFunc(files, func(a, b *zip.File) int {
			return cmp.Or(cmp.Compare(len(a.Name), len(b.Name)), cmp.Compare(a.Name, b.Name))
		})
		for _, f := range files {
			if out.Len() > maxDocumentText {
				return out.String(), nil
			}
			in, err := f.Open()
			if err != nil {
				return "", err
			}
			err = readXMLText(io.LimitReader(in, maxDocumentPart), &out)
			in.Close()
			if err != nil && out.Len() == 0 {
				return "", err
			}
			out.WriteByte('\n')
		}
	}
	return out.String(), nil
}

// All of these formats use similar names. Everything that isn't text is only in
// attributes, except for what is skipped here.
func readXMLText(in io.Reader, out *strings.Builder) error {
	decoder := xml.NewDecoder(in)
	decoder.Strict = false
	decoder.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	isSheet, shared := false, false
	for out.Len() <= maxDocumentText {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		switch token := token.(type) {
		case xml.StartElement:
			if strings.HasSuffix(token.Name.Space, ":datastyle:1.0") {
				// How numbers and dates look like.
				if err := decoder.Skip(); err != nil {
					return err
				}
				continue
			}
			switch token.Name.Local {
			case "worksheet":
				isSheet = true
			case "c":
				// Texts of cells are only numbers here.
				shared = slices.ContainsFunc(token.Attr, func(a xml.Attr) bool { return a.Name.Local == "t" && a.Value == "s" })
			case "tab", "s":
				if token.Name.Local == "s" {
					count := 1
					for _, attribute := range token.Attr {
						if attribute.Name.Local == "c" {
							count, _ = strconv.Atoi(attribute.Value)
						}
					}
					if count < 1 {
						continue
					}
				}
				out.WriteByte(' ')
			case "br", "cr", "line-break":
				out.WriteByte('\n')
			case "instrText", "f", "delText", "binary-data", "settings", "rPh", "tracked-changes":
				if err := decoder.Skip(); err != nil {
					return err
				}
			}
		case xml.EndElement:
			switch token.Name.Local {
			case "p", "h", "si", "row", "table-row":
				out.WriteByte('\n')
			case "tc", "c", "table-cell":
				out.WriteByte(' ')
			}
		case xml.CharData:
			if isSheet && shared {
				continue
			}
			// XML files can be indented.
			if text := string(token); strings.TrimSpace(text) != "" || !strings.Contains(text, "\n") {
				out.WriteString(text)
			}
		}
	}
	return nil
}
