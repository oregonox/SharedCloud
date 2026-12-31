// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Showing PDF files, changing their pages, and signing them. The host only
// draws the pages. The interface knows what was changed, and nothing happens to
// the original before saving.

const (
	errPDF          = clearError("Ce PDF ne peut pas être lu. Il est peut-être abîmé ou protégé par un mot de passe.")
	errPDFProtected = clearError("L'auteur de ce PDF a interdit de le modifier.")
	errPDFLarge     = clearError("Ce document est trop grand pour être modifié sur le téléphone.")
	errPDFChanged   = clearError("L'original a changé depuis que vous l'avez ouvert. Enregistrez plutôt une copie.")
	errPDFEmpty     = clearError("Un PDF doit avoir au moins une page.")
	errPDFClosed    = clearError("Ce document n'est plus ouvert.")

	// The whole document has to be in the memory for changing it.
	maxPDFSize  = 150 << 20
	maxPDFPages = 5000
	maxPDFWidth = 3000
)

type pdfFile struct {
	path string
	// These are used by the interface.
	Count int `json:"count"`
	// The size of the first page, which is only used until pages are loaded.
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	// Certificates only match the original.
	Certified bool `json:"certified"`
}

type pdfDocument struct {
	dir string
	// The original if there is only one.
	id    string
	stat  Item
	files []*pdfFile
}

type pdfEditor struct {
	app   *App
	dir   string
	mutex sync.Mutex
	last  int
	open  map[string]*pdfDocument
}

func newPDFEditor(app *App) *pdfEditor {
	e := &pdfEditor{app: app, dir: filepath.Join(app.dir, "pdf"), open: map[string]*pdfDocument{}}
	// Android may have ended the app while a document was open.
	os.RemoveAll(e.dir)
	return e
}

// A line that was drawn by the user. All positions are relative to the size of
// the page: from 0 to 1, starting at the top left of the page as it is shown
// before turning it.
type pdfStroke struct {
	Points [][2]float64 `json:"points"`
	// Relative to the width of the page.
	Width float64    `json:"width"`
	Color [3]float64 `json:"color"`
}

type pdfPage struct {
	File int `json:"file"`
	// Starts at 0.
	Page    int         `json:"page"`
	Turns   int         `json:"turns"`
	Strokes []pdfStroke `json:"strokes"`
}

func (e *pdfEditor) get(doc string) (*pdfDocument, error) {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if document := e.open[doc]; document != nil {
		return document, nil
	}
	return nil, errPDFClosed
}

func isPDF(name string) bool { return extension(name) == "pdf" }

// Load documents and images as a single document.
func (e *pdfEditor) load(ids []string) (any, error) {
	if len(ids) == 0 {
		return nil, errCancelled
	}
	e.mutex.Lock()
	e.last++
	doc := strconv.Itoa(e.last)
	document := &pdfDocument{dir: filepath.Join(e.dir, doc)}
	e.mutex.Unlock()

	if err := os.MkdirAll(document.dir, 0o700); err != nil {
		return nil, err
	}
	if len(ids) == 1 && isPDF(nameOf(ids[0])) {
		document.id = ids[0]
		var err error
		if document.stat, err = newTransfer(transferRequest{}).stat(ids[0]); err != nil {
			os.RemoveAll(document.dir)
			return nil, err
		}
	}
	files, err := e.addFiles(document, ids)
	if err != nil {
		os.RemoveAll(document.dir)
		return nil, err
	}

	e.mutex.Lock()
	e.open[doc] = document
	e.mutex.Unlock()
	return params{"doc": doc, "files": files}, nil
}

func (e *pdfEditor) close(doc string) error {
	e.mutex.Lock()
	document := e.open[doc]
	delete(e.open, doc)
	e.mutex.Unlock()
	if document == nil {
		return nil
	}
	_, err := e.app.host.Call("pdfClose", "{}")
	return errors.Join(err, os.RemoveAll(document.dir))
}

// Get the files of a document. The mutex must not be held.
func (e *pdfEditor) files(document *pdfDocument) []*pdfFile {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	return slices.Clone(document.files)
}

func (e *pdfEditor) addFiles(document *pdfDocument, ids []string) ([]*pdfFile, error) {
	files := []*pdfFile{}
	for _, id := range ids {
		path := e.newPath(document, "pdf")
		var err error
		if isPDF(nameOf(id)) {
			err = e.app.fetch(id, path)
		} else {
			err = e.app.imageToPDF(id, path)
		}
		if err != nil {
			return nil, err
		}
		file, err := e.app.inspectPDF(path)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}

	e.mutex.Lock()
	document.files = append(document.files, files...)
	e.mutex.Unlock()
	return files, nil
}

// The file doesn't exist yet.
func (e *pdfEditor) newPath(document *pdfDocument, kind string) string {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	e.last++
	return filepath.Join(document.dir, strconv.Itoa(e.last)+"."+kind)
}

// Add pages from files that the user chooses. Returns an empty list if the user
// doesn't want to.
func (e *pdfEditor) add(doc string) (any, error) {
	document, err := e.get(doc)
	if err != nil {
		return nil, err
	}
	ids, err := e.app.pick("Ajouter des pages", true)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if name := nameOf(id); !isPDF(name) && imageTypes[extension(name)] == "" && !e.app.pictures {
			return nil, clearError("Choisissez un PDF ou une image.")
		}
	}
	return e.addFiles(document, ids)
}

// Add the pages that were scanned.
func (e *pdfEditor) addScan(doc string) (any, error) {
	document, err := e.get(doc)
	if err != nil {
		return nil, err
	}
	path := e.newPath(document, "pdf")
	if err := e.app.scanner.moveTo(path); err != nil {
		return nil, err
	}
	file, err := e.app.inspectPDF(path)
	if err != nil {
		return nil, err
	}
	e.mutex.Lock()
	document.files = append(document.files, file)
	e.mutex.Unlock()
	return []*pdfFile{file}, e.app.scanner.clear()
}

// Copy any file to a private one.
func (a *App) fetch(id string, path string) error {
	if !isLocal(id) {
		return a.Download(id, path)
	}
	in, err := openLocal(id)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func (a *App) imageToPDF(id string, path string) error {
	data, err := readImage(context.Background(), id)
	if err != nil {
		return tooLarge(err)
	}
	source, err := decodeImage(data)
	if err != nil {
		// Android knows more types.
		picture, pictureErr := a.picture(id, pictureSize)
		if pictureErr != nil {
			return clearError("« " + nameOf(id) + " » ne peut pas être ajouté : ce n'est ni un PDF ni une image lisible.")
		}
		data = picture.Data
		if source, err = decodeImage(data); err != nil {
			return err
		}
	}
	size := max(source.Bounds().Dx(), source.Bounds().Dy())
	page := upright(source, orientation(data), min(1, float64(scanPhotoSize)/float64(size)))
	makeOpaque(page.Pix)

	var output bytes.Buffer
	pdf := newPDF(&output)
	if err := pdf.addPage(page); err != nil {
		return err
	}
	if err := pdf.close(); err != nil {
		return err
	}
	return writeFile(path, output.Bytes())
}

// Paper is white, but the color below transparent pixels is not stored.
func makeOpaque(pix []uint8) {
	for i := 0; i < len(pix); i += 4 {
		if missing := 255 - pix[i+3]; missing > 0 {
			// The colors are already multiplied.
			for c := range 4 {
				pix[i+c] += missing
			}
		}
	}
}

// Whether the system is able to show the document.
func (a *App) inspectPDF(path string) (*pdfFile, error) {
	input, err := json.Marshal(params{"path": path})
	if err != nil {
		return nil, err
	}
	output, err := a.host.Call("pdfInfo", string(input))
	if err != nil {
		return nil, errPDF
	}
	file := &pdfFile{path: path}
	if err := json.Unmarshal([]byte(output), file); err != nil {
		return nil, err
	}
	if file.Count < 1 || !(file.Width > 0 && file.Height > 0) {
		return nil, errPDF
	}

	in, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	file.Certified, err = contains(in, []byte("/ByteRange"))
	return file, err
}

func contains(in io.Reader, text []byte) (bool, error) {
	buffer := make([]byte, 1<<16)
	kept := 0
	for {
		n, err := io.ReadFull(in, buffer[kept:])
		if bytes.Contains(buffer[:kept+n], text) {
			return true, nil
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return false, nil
		} else if err != nil {
			return false, err
		}
		kept = copy(buffer, buffer[len(buffer)-len(text)+1:])
	}
}

// Get the picture of a page: "<document>/<file>/<page>/<width>".
func (e *pdfEditor) picture(name string) (*Resource, error) {
	doc, rest, _ := strings.Cut(name, "/")
	var file, page, width int
	if n, err := fmt.Sscanf(rest, "%d/%d/%d", &file, &page, &width); n != 3 || err != nil {
		return nil, errNotFound
	}
	document, err := e.get(doc)
	if err != nil {
		return nil, err
	}
	files := e.files(document)
	if file < 0 || file >= len(files) || page < 0 || page >= files[file].Count || width < 1 {
		return nil, errNotFound
	}

	target := e.newPath(document, "jpg")
	defer os.Remove(target)
	input, err := json.Marshal(params{
		"path": files[file].path, "page": page, "width": min(width, maxPDFWidth), "target": target,
	})
	if err != nil {
		return nil, err
	}
	if _, err := e.app.host.Call("pdfPage", string(input)); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(target)
	return &Resource{"image/jpeg", data}, err
}

type pdfSave struct {
	Doc   string
	Name  string
	Pages []pdfPage
	// Replace the original instead of creating another file.
	Replace bool
	// Where a new file is created.
	Target string
}

func (e *pdfEditor) save(p pdfSave) (any, error) {
	document, err := e.get(p.Doc)
	if err != nil {
		return nil, err
	}
	target, conflict := p.Target, keepBoth
	var name string
	if p.Replace {
		if document.id == "" {
			return nil, errNotFound
		}
		name, target, conflict = nameOf(document.id), parentID(document.id), replace
	} else if name, err = pdfName(p.Name); err != nil {
		return nil, err
	}
	if target == "" {
		return nil, errNotFound
	}

	path, err := e.create(document, p.Pages)
	if err != nil {
		return nil, err
	}
	// Transfers use the name of the source.
	dir := path + ".dossier"
	defer os.RemoveAll(dir)
	defer os.Remove(path)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, err
	}
	named := filepath.Join(dir, name)
	if err := os.Rename(path, named); err != nil {
		return nil, err
	}

	if p.Replace {
		current, err := newTransfer(transferRequest{}).stat(document.id)
		if err != nil {
			return nil, err
		}
		if current.Size != document.stat.Size || current.Modified != document.stat.Modified {
			return nil, errPDFChanged
		}
	}
	e.app.host.Working("transfer", true)
	defer e.app.host.Working("transfer", false)
	id, err := e.app.saveInto(named, target, conflict)
	if err != nil {
		return nil, err
	}
	return params{"id": id, "name": nameOf(id), "dir": target}, nil
}

// Save a finished file in a folder. Returns its ID.
func (a *App) saveInto(path string, target string, conflict conflictMode) (string, error) {
	transfer := newTransfer(transferRequest{
		Sources: []string{filepath.ToSlash(path)}, Target: target, Conflict: conflict,
	})
	transfer.isUploading = a.host.IsUploading
	result := transfer.run()
	if len(result.Failures) > 0 {
		return "", errors.New(result.Failures[0].Message)
	}
	if result.Files != 1 || len(transfer.written) != 1 {
		return "", errNotFound
	}
	a.common.changed(target)
	for id := range transfer.written {
		return id, nil
	}
	return "", errNotFound
}

// Nothing in here needs the network or reads other files.
func pdfConfiguration() *model.Configuration {
	conf := model.NewStatelessConfiguration()
	conf.Offline = true
	return conf
}

// The library may meet things in old or broken documents that it doesn't expect.
func guarded[T any](block func() (T, error)) (result T, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errPDF
		}
	}()
	return block()
}

// What authors can allow, see "User access permissions" in ISO 32000.
const (
	pdfMayModify   = 1 << 3
	pdfMayAnnotate = 1 << 5
	pdfMayFill     = 1 << 8
	pdfMayAssemble = 1 << 10
)

func readPDF(path string, permissions int) (*model.Context, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	conf := pdfConfiguration()
	conf.Cmd = model.LISTINFO
	document, err := api.ReadValidateAndOptimize(context.Background(), bytes.NewReader(data), conf, nil)
	if err != nil {
		return nil, errPDF
	}
	if document.E != nil && document.E.P&permissions == 0 {
		return nil, errPDFProtected
	}
	return document, nil
}

// Write a new document with these pages. Returns its path.
func (e *pdfEditor) create(document *pdfDocument, pages []pdfPage) (string, error) {
	files := e.files(document)
	if len(pages) == 0 {
		return "", errPDFEmpty
	}
	if len(pages) > maxPDFPages {
		return "", errPDFLarge
	}
	used := map[int]bool{}
	for _, page := range pages {
		if page.File < 0 || page.File >= len(files) || page.Page < 0 || page.Page >= files[page.File].Count {
			return "", errNotFound
		}
		used[page.File] = true
	}
	size := int64(0)
	for i := range used {
		info, err := os.Stat(files[i].path)
		if err != nil {
			return "", err
		}
		size += info.Size()
	}
	if size > maxPDFSize {
		return "", errPDFLarge
	}

	result, err := guarded(func() (*model.Context, error) { return assemble(files, pages) })
	if err != nil {
		return "", err
	}
	path := e.newPath(document, "pdf")
	_, err = guarded(func() (any, error) {
		out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, err
		}
		return nil, errors.Join(api.WriteContext(context.Background(), result, out), out.Close())
	})
	if err == nil {
		// Never replace a document with something that can't be read.
		var written *pdfFile
		if written, err = e.app.inspectPDF(path); err == nil && written.Count != len(pages) {
			err = errPDF
		}
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

func assemble(files []*pdfFile, pages []pdfPage) (*model.Context, error) {
	ctx := context.Background()
	first := pages[0].File

	// Bookmarks and everything else are kept if there are still the same pages.
	isSame := len(pages) == files[first].Count
	permissions := pdfMayModify | pdfMayAnnotate | pdfMayFill
	for i, page := range pages {
		isSame = isSame && page.File == first && page.Page == i
		if page.Turns%4 != 0 {
			permissions = pdfMayModify | pdfMayAssemble
		}
	}
	var result *model.Context
	var err error
	if isSame {
		if result, err = readPDF(files[first].path, permissions); err != nil {
			return nil, err
		}
	} else if result, err = collect(files, pages); err != nil {
		return nil, err
	}
	if result.PageCount != len(pages) {
		return nil, errPDF
	}

	for i, page := range pages {
		if page.Turns%4 == 0 && len(page.Strokes) == 0 {
			continue
		}
		dict, _, inherited, err := result.PageDict(ctx, i+1, false)
		if err != nil {
			return nil, err
		}
		rotation := ((inherited.Rotate%360 + 360) % 360) / 90
		if len(page.Strokes) > 0 {
			box := inherited.MediaBox
			if inherited.CropBox != nil {
				box = inherited.CropBox
			}
			if box == nil {
				return nil, errPDF
			}
			if err := drawOnPage(result, dict, drawStrokes(page.Strokes, box, rotation)); err != nil {
				return nil, err
			}
		}
		dict["Rotate"] = types.Integer(((rotation+page.Turns)%4 + 4) % 4 * 90)
	}
	return result, nil
}

// Take pages out of one or more documents.
func collect(files []*pdfFile, pages []pdfPage) (*model.Context, error) {
	ctx := context.Background()
	result, err := pdfcpu.CreateContextWithXRefTable(pdfConfiguration(), types.PaperSize["A4"])
	if err != nil {
		return nil, err
	}

	// Every document is only copied once, so that its pages can share fonts and
	// images. The order is changed afterwards.
	var order []int
	for i, file := range files {
		var numbers []int
		for j, page := range pages {
			if page.File == i {
				if slices.Contains(numbers, page.Page+1) {
					return nil, errDuplicate
				}
				numbers = append(numbers, page.Page+1)
				order = append(order, j)
			}
		}
		if len(numbers) == 0 {
			continue
		}
		source, err := readPDF(file.path, pdfMayModify|pdfMayAssemble)
		if err != nil {
			return nil, err
		}
		if err := pdfcpu.AddPages(ctx, source, result, numbers, false); err != nil {
			return nil, err
		}
	}

	root, err := result.Pages()
	if err != nil {
		return nil, err
	}
	tree, err := result.DereferenceDict(*root)
	if err != nil {
		return nil, err
	}
	kids := tree.ArrayEntry("Kids")
	if len(kids) != len(pages) {
		return nil, errPDF
	}
	sorted := make(types.Array, len(kids))
	for i, j := range order {
		sorted[j] = kids[i]
	}
	tree["Kids"] = sorted
	result.PageCount = len(pages)
	return result, nil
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

// Turn lines into the commands of PDF files. The page is shown rotated clockwise
// by this many steps of 90 degrees.
func drawStrokes(strokes []pdfStroke, box *types.Rectangle, rotation int) []byte {
	shownWidth := box.Width()
	if rotation%2 == 1 {
		shownWidth = box.Height()
	}
	place := func(p [2]float64) (float64, float64) {
		x, y := p[0], p[1]
		switch rotation {
		case 1:
			x, y = y, 1-x
		case 2:
			x, y = 1-x, 1-y
		case 3:
			x, y = 1-y, x
		}
		return box.LL.X + x*box.Width(), box.UR.Y - y*box.Height()
	}
	unit := func(value float64) float64 {
		if math.IsNaN(value) {
			return 0
		}
		return min(1, max(0, value))
	}

	var out bytes.Buffer
	out.WriteString("q 1 J 1 j\n")
	for _, stroke := range strokes {
		if len(stroke.Points) == 0 {
			continue
		}
		fmt.Fprintf(&out, "%.3f %.3f %.3f RG %.3f w\n",
			unit(stroke.Color[0]), unit(stroke.Color[1]), unit(stroke.Color[2]), unit(stroke.Width)*shownWidth)

		x, y := place(stroke.Points[0])
		fmt.Fprintf(&out, "%.2f %.2f m\n", x, y)
		startX, startY := x, y
		for i := 1; i < len(stroke.Points); i++ {
			nextX, nextY := place(stroke.Points[i])
			if i == len(stroke.Points)-1 {
				fmt.Fprintf(&out, "%.2f %.2f l\n", nextX, nextY)
				break
			}
			// Every point only bends the line, which looks smoother.
			middleX, middleY := (x+nextX)/2, (y+nextY)/2
			if i > 1 {
				fmt.Fprintf(&out, "%.2f %.2f %.2f %.2f %.2f %.2f c\n",
					startX+(x-startX)*2/3, startY+(y-startY)*2/3,
					middleX+(x-middleX)*2/3, middleY+(y-middleY)*2/3, middleX, middleY)
			} else {
				fmt.Fprintf(&out, "%.2f %.2f l\n", middleX, middleY)
			}
			startX, startY, x, y = middleX, middleY, nextX, nextY
		}
		if len(stroke.Points) == 1 {
			// A dot.
			fmt.Fprintf(&out, "%.2f %.2f l\n", x, y)
		}
		out.WriteString("S\n")
	}
	out.WriteString("Q\n")
	return out.Bytes()
}

// Every system can use these names.
func pdfName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !strings.HasSuffix(strings.ToLower(name), ".pdf") {
		name += ".pdf"
	}
	if strings.TrimSpace(name[:len(name)-len(".pdf")]) == "" || !isValidLocalName(name) {
		return "", errName
	}
	return name, nil
}
