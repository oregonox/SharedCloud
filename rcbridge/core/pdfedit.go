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
	"os"
	"path/filepath"
	"regexp"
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
	errPDFPassword  = clearError("Ce mot de passe n'est pas le bon.")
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
	// In bytes.
	Size int64 `json:"size"`

	// What the author allows if only the password for reading is known.
	restricted  bool
	permissions int

	// Only read when it is needed.
	texts func() ([]pdfPageText, error)
}

type pdfDocument struct {
	dir string
	// The original if there is only one.
	id    string
	stat  Item
	files []*pdfFile
	// What the user puts on the pages.
	images []*pdfImage

	// These are protected by their own mutex because passwords take a while.
	adding  sync.Mutex
	waiting []string
	locked  string
	added   []*pdfFile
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

type pdfPage struct {
	File int `json:"file"`
	// Starts at 0.
	Page  int       `json:"page"`
	Turns int       `json:"turns"`
	Marks []pdfMark `json:"marks"`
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

// Load documents and images as a single document. Returns either all files or
// which one needs a password, see unlock.
func (e *pdfEditor) load(ids []string) (any, error) {
	if len(ids) == 0 {
		return nil, errCancelled
	}
	e.mutex.Lock()
	e.last++
	doc := strconv.Itoa(e.last)
	document := &pdfDocument{dir: filepath.Join(e.dir, doc)}
	e.open[doc] = document
	e.mutex.Unlock()

	result, err := func() (params, error) {
		if err := os.MkdirAll(document.dir, 0o700); err != nil {
			return nil, err
		}
		if len(ids) == 1 && isPDF(nameOf(ids[0])) {
			document.id = ids[0]
			var err error
			if document.stat, err = newTransfer(transferRequest{}).stat(ids[0]); err != nil {
				return nil, err
			}
		}
		return e.addFiles(document, ids)
	}()
	if err != nil {
		return nil, errors.Join(err, e.close(doc))
	}
	result["doc"] = doc
	return result, nil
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

// Files are only added together. If one of them needs a password, nothing is
// added before it is known.
func (e *pdfEditor) addFiles(document *pdfDocument, ids []string) (params, error) {
	document.adding.Lock()
	defer document.adding.Unlock()
	document.waiting, document.locked, document.added = ids, "", []*pdfFile{}
	return e.continueAdding(document, "")
}

func (e *pdfEditor) unlock(doc string, password string) (any, error) {
	document, err := e.get(doc)
	if err != nil {
		return nil, err
	}
	document.adding.Lock()
	defer document.adding.Unlock()
	if document.locked == "" {
		return nil, errNotFound
	}
	return e.continueAdding(document, password)
}

func (e *pdfEditor) continueAdding(document *pdfDocument, password string) (params, error) {
	for len(document.waiting) > 0 {
		id := document.waiting[0]
		var file *pdfFile
		var err error
		if document.locked != "" {
			file, err = e.app.decryptPDF(document.locked, e.newPath(document, "pdf"), password)
			if errors.Is(err, errPDFPassword) {
				return params{"locked": nameOf(id), "wrong": true}, nil
			}
		} else {
			path := e.newPath(document, "pdf")
			if isPDF(nameOf(id)) {
				err = e.app.fetch(id, path)
			} else {
				err = e.app.imageToPDF(id, path)
			}
			if err == nil {
				file, err = e.app.inspectPDF(path)
			}
			if errors.Is(err, errPDF) {
				if _, readErr := readPDF(path, ""); errors.Is(readErr, errPDFPassword) {
					document.locked = path
					return params{"locked": nameOf(id), "wrong": false}, nil
				}
			}
		}
		if err != nil {
			return nil, err
		}
		document.waiting, document.locked = document.waiting[1:], ""
		document.added = append(document.added, file)
	}

	e.mutex.Lock()
	document.files = append(document.files, document.added...)
	e.mutex.Unlock()
	return params{"files": document.added}, nil
}

// Create a copy that the system can show. It is deleted together with all others.
func (a *App) decryptPDF(path string, target string, password string) (*pdfFile, error) {
	if password == "" {
		return nil, errPDFPassword
	}
	document, err := readPDF(path, password)
	if err != nil {
		return nil, err
	}
	// Whoever has the main password may do everything.
	restricted, permissions := document.OwnerPW == "", document.E.P
	document.Cmd = model.DECRYPT
	if err := writePDF(document, target); err != nil {
		return nil, err
	}
	file, err := a.inspectPDF(target)
	if err != nil {
		return nil, err
	}
	file.restricted, file.permissions = restricted, permissions
	return file, os.Remove(path)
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
	return params{"files": []*pdfFile{file}}, e.app.scanner.clear()
}

// Find a text in all files of a document.
func (e *pdfEditor) search(doc string, query string) (any, error) {
	document, err := e.get(doc)
	if err != nil {
		return nil, err
	}
	matches, hasText := []pdfMatch{}, false
	for i, file := range e.files(document) {
		pages, err := file.texts()
		if err != nil {
			return nil, err
		}
		hasText = hasText || slices.ContainsFunc(pages, func(p pdfPageText) bool { return len(p.boxes) > 0 })
		for _, match := range searchPages(pages, query) {
			match.File = i
			matches = append(matches, match)
		}
	}
	return params{"matches": matches, "hasText": hasText}, nil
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
	page, err := a.readPicture(id, scanPhotoSize)
	if err != nil {
		return err
	}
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
	info, err := in.Stat()
	if err != nil {
		return nil, err
	}
	file.Size = info.Size()
	file.texts = sync.OnceValues(func() ([]pdfPageText, error) { return readPDFTextFile(path, "") })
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
	if number, ok := strings.CutPrefix(rest, "image/"); ok {
		return e.image(doc, number)
	}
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

func (e *pdfEditor) image(doc string, number string) (*Resource, error) {
	document, err := e.get(doc)
	if err != nil {
		return nil, err
	}
	e.mutex.Lock()
	images := document.images
	e.mutex.Unlock()
	i, err := strconv.Atoi(number)
	if err != nil || i < 1 || i > len(images) {
		return nil, errNotFound
	}
	data, err := os.ReadFile(images[i-1].path)
	return &Resource{images[i-1].kind, data}, err
}

type pdfSave struct {
	Doc   string
	Name  string
	Pages []pdfPage
	// Replace the original instead of creating another file.
	Replace bool
	// Where a new file is created.
	Target string
	// Make the images smaller.
	Shrink bool
	// Everybody needs it for opening the new file.
	Password string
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

	path, err := e.create(document, p)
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
	info, err := os.Stat(named)
	if err != nil {
		return nil, err
	}
	e.app.host.Working("transfer", true)
	defer e.app.host.Working("transfer", false)
	id, err := e.app.saveInto(named, target, conflict)
	if err != nil {
		return nil, err
	}
	return params{"id": id, "name": nameOf(id), "dir": target, "size": info.Size()}, nil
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
	a.changed(target)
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

// The password may be the one for reading or for changing the document.
func readPDF(path string, password string) (*model.Context, error) {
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
	document, err := parsePDF(data, password)
	// Many old documents use things that are newer than the version they claim
	// to have. All other programs accept this.
	if version := pdfVersion.FindIndex(data[:min(len(data), 1024)]); errors.Is(err, errPDF) && version != nil {
		copy(data[version[0]:], "%PDF-1.7")
		document, err = parsePDF(data, password)
	}
	return document, err
}

var pdfVersion = regexp.MustCompile(`%PDF-1\.[0-6]`)

func parsePDF(data []byte, password string) (*model.Context, error) {
	return guarded(func() (*model.Context, error) {
		conf := pdfConfiguration()
		conf.Cmd = model.LISTINFO
		conf.OwnerPW = password
		document, err := api.ReadValidateAndOptimize(context.Background(), bytes.NewReader(data), conf, nil)
		if errors.Is(err, pdfcpu.ErrWrongPassword) && password != "" {
			conf = pdfConfiguration()
			conf.Cmd = model.LISTINFO
			conf.UserPW = password
			document, err = api.ReadValidateAndOptimize(context.Background(), bytes.NewReader(data), conf, nil)
		}
		if errors.Is(err, pdfcpu.ErrWrongPassword) {
			return nil, errPDFPassword
		} else if err != nil {
			return nil, errPDF
		}
		return document, nil
	})
}

func writePDF(document *model.Context, path string) error {
	_, err := guarded(func() (any, error) {
		out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, err
		}
		return nil, errors.Join(api.WriteContext(context.Background(), document, out), out.Close())
	})
	return err
}

// Read a document for changing it.
func (f *pdfFile) read(permissions int) (*model.Context, error) {
	if f.restricted && f.permissions&permissions == 0 {
		return nil, errPDFProtected
	}
	document, err := readPDF(f.path, "")
	if err == nil && document.E != nil && document.E.P&permissions == 0 {
		return nil, errPDFProtected
	}
	return document, err
}

// Write a new document with these pages. Returns its path.
func (e *pdfEditor) create(document *pdfDocument, p pdfSave) (string, error) {
	pages := p.Pages
	e.mutex.Lock()
	files, images := slices.Clone(document.files), slices.Clone(document.images)
	e.mutex.Unlock()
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

	result, err := guarded(func() (*model.Context, error) {
		result, err := assemble(files, images, pages)
		if err == nil && p.Shrink {
			shrinkPDFImages(result)
		}
		return result, err
	})
	if err != nil {
		return "", err
	}
	if p.Password != "" && result.E != nil {
		// The author has already protected it in another way.
		return "", errPDFProtected
	}

	path := e.newPath(document, "pdf")
	err = writePDF(result, path)
	if err == nil {
		// Never replace a document with something that can't be read.
		var written *pdfFile
		if written, err = e.app.inspectPDF(path); err == nil && written.Count != len(pages) {
			err = errPDF
		}
	}
	if err == nil && p.Password != "" {
		plain := path
		path = e.newPath(document, "pdf")
		err = errors.Join(encryptPDF(plain, path, p.Password), os.Remove(plain))
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// Protect a document with AES-256, which other programs know too.
func encryptPDF(path string, target string, password string) error {
	_, err := guarded(func() (any, error) {
		conf := pdfConfiguration()
		conf.UserPW, conf.OwnerPW = password, password
		conf.Permissions = model.PermissionsAll
		return nil, api.EncryptFile(context.Background(), path, target, conf)
	})
	if err != nil {
		return err
	}
	// The password must work.
	_, err = readPDF(target, password)
	return err
}

func assemble(files []*pdfFile, images []*pdfImage, pages []pdfPage) (*model.Context, error) {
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
		if result, err = files[first].read(permissions); err != nil {
			return nil, err
		}
	} else if result, err = collect(files, pages); err != nil {
		return nil, err
	}
	if result.PageCount != len(pages) {
		return nil, errPDF
	}

	painter := &pdfPainter{document: result, images: images, added: map[int]types.Object{}}
	for i, page := range pages {
		if page.Turns%4 == 0 && len(page.Marks) == 0 {
			continue
		}
		dict, _, inherited, err := result.PageDict(ctx, i+1, false)
		if err != nil {
			return nil, err
		}
		rotation := ((inherited.Rotate%360 + 360) % 360) / 90
		if len(page.Marks) > 0 {
			if err := painter.paint(dict, inherited, page.Marks, rotation); err != nil {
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
		source, err := file.read(pdfMayModify | pdfMayAssemble)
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
