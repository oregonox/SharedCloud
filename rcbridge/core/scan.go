// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const (
	errNoScan    = clearError("Ce scan n'existe plus.")
	errPhoto     = clearError("Cette photo ne peut pas être lue. Reprenez-la.")
	errScanPages = clearError("Ce scan a trop de pages. Enregistrez-le, puis commencez-en un autre.")

	maxScanPages = 100
	// The photo that a page is made of.
	scanPhotoSize = 3600
	// What is shown while editing.
	scanPreviewSize = 1400
)

const (
	modeColor = "color"
	modeGray  = "gray"
	// Only black and white.
	modeInk = "ink"
	// Exactly like in the photo.
	modePhoto = "photo"
)

type scanPage struct {
	ID      string  `json:"id"`
	Corners corners `json:"corners"`
	// Whether a sheet was found.
	Found bool   `json:"found"`
	Mode  string `json:"mode"`
	// Clockwise in steps of 90 degrees.
	Turns int `json:"turns"`
	// The size of the preview of the photo.
	Width  int `json:"width"`
	Height int `json:"height"`
	// Changes with everything above, so that old pictures aren't shown.
	Version int `json:"version"`
}

// The pages of a document that isn't saved yet. Android may end the app while
// the camera is open, so everything is in files.
type scanSession struct {
	Target string     `json:"target"`
	Pages  []scanPage `json:"pages"`
	// The page that the next photo is for. It is a new one if this is empty.
	Replace string `json:"replace,omitempty"`
	Last    int    `json:"last"`
}

type scanChange struct {
	ID      string
	Corners *corners
	Mode    string
	Turns   *int
}

type scanner struct {
	app   *App
	dir   string
	mutex sync.Mutex
}

func (s *scanner) path(name string) string { return filepath.Join(s.dir, name) }

// Written by the camera.
func (s *scanner) cameraPath() string { return s.path("photo.jpg") }

func (s *scanner) read() (*scanSession, error) {
	data, err := os.ReadFile(s.path("scan.json"))
	if os.IsNotExist(err) {
		return nil, errNoScan
	} else if err != nil {
		return nil, err
	}
	session := &scanSession{}
	if json.Unmarshal(data, session) != nil {
		return nil, errNoScan
	}
	if session.Pages == nil {
		session.Pages = []scanPage{}
	}
	return session, nil
}

func (s *scanner) write(session *scanSession) error {
	data, err := json.Marshal(session)
	if err != nil {
		return err
	}
	return writeFile(s.path("scan.json"), data)
}

func (session *scanSession) find(id string) (*scanPage, error) {
	i := slices.IndexFunc(session.Pages, func(page scanPage) bool { return page.ID == id })
	if i < 0 {
		return nil, errNoScan
	}
	return &session.Pages[i], nil
}

// Get the document that isn't saved yet. This is null if there is none.
func (s *scanner) load() (*scanSession, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	session, err := s.read()
	if err == nil {
		// Android has ended the app while the camera was open. The other pages are
		// still there if this doesn't work.
		session, _ = s.importPhoto(session)
	}
	if err != nil || len(session.Pages) == 0 {
		// There is nothing to continue with.
		return nil, s.removeFiles()
	}
	return session, nil
}

func (s *scanner) start(target string) (*scanSession, error) {
	if target == "" {
		return nil, errNotFound
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()

	if err := s.removeFiles(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, err
	}
	session := &scanSession{Target: target, Pages: []scanPage{}}
	return session, s.write(session)
}

func (s *scanner) removeFiles() error { return os.RemoveAll(s.dir) }

func (s *scanner) clear() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.removeFiles()
}

// Take a photo with the camera. Nothing changes if the user doesn't.
func (s *scanner) photo(replace string) (*scanSession, error) {
	s.mutex.Lock()
	session, err := s.read()
	if err == nil && replace != "" {
		_, err = session.find(replace)
	} else if err == nil && len(session.Pages) >= maxScanPages {
		err = errScanPages
	}
	if err == nil {
		session.Replace = replace
		err = s.write(session)
	}
	if err == nil {
		err = os.Remove(s.cameraPath())
		if os.IsNotExist(err) {
			err = nil
		}
	}
	s.mutex.Unlock()
	if err != nil {
		return nil, err
	}

	input, err := json.Marshal(params{"path": s.cameraPath()})
	if err != nil {
		return nil, err
	}
	output, err := s.app.host.Call("camera", string(input))
	if err != nil {
		return nil, err
	}

	s.mutex.Lock()
	defer s.mutex.Unlock()
	if session, err = s.read(); err != nil {
		return nil, err
	}
	if output != "true" {
		os.Remove(s.cameraPath())
		return session, nil
	}
	return s.importPhoto(session)
}

// Turn the photo of the camera into a page. The mutex must be held.
func (s *scanner) importPhoto(session *scanSession) (*scanSession, error) {
	data, err := os.ReadFile(s.cameraPath())
	if os.IsNotExist(err) {
		return session, nil
	} else if err != nil {
		return session, err
	}
	// Don't try the same photo again if this fails.
	if err := os.Remove(s.cameraPath()); err != nil {
		return session, err
	}
	if len(data) == 0 {
		return session, nil
	}
	source, err := decodeImage(data)
	if err != nil {
		return session, errPhoto
	}
	size := max(source.Bounds().Dx(), source.Bounds().Dy())
	photo := upright(source, orientation(data), min(1, float64(scanPhotoSize)/float64(size)))
	source, data = nil, nil

	session.Last++
	page := scanPage{ID: strconv.Itoa(session.Last), Mode: modeColor}
	page.Corners, page.Found = detectPage(photo)
	preview := scaledTo(photo, scanPreviewSize)
	page.Width, page.Height = preview.Rect.Dx(), preview.Rect.Dy()
	if err := s.writePhoto(page.ID, photo, 92); err != nil {
		return session, err
	}
	if err := s.writePhoto(page.ID+"-petit", preview, 88); err != nil {
		return session, err
	}

	if old, err := session.find(session.Replace); err == nil {
		page.Mode = old.Mode
		s.removePhotos(old.ID)
		*old = page
	} else {
		if len(session.Pages) > 0 {
			page.Mode = session.Pages[len(session.Pages)-1].Mode
		}
		session.Pages = append(session.Pages, page)
	}
	session.Replace = ""
	return session, s.write(session)
}

func (s *scanner) writePhoto(name string, photo image.Image, quality int) error {
	var output bytes.Buffer
	if err := jpeg.Encode(&output, photo, &jpeg.Options{Quality: quality}); err != nil {
		return err
	}
	return writeFile(s.path(name+".jpg"), output.Bytes())
}

func (s *scanner) removePhotos(id string) {
	os.Remove(s.path(id + ".jpg"))
	os.Remove(s.path(id + "-petit.jpg"))
}

func (s *scanner) change(change scanChange) (*scanSession, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	session, err := s.read()
	if err != nil {
		return nil, err
	}
	page, err := session.find(change.ID)
	if err != nil {
		return nil, err
	}
	if change.Corners != nil {
		if !change.Corners.isValid() {
			return nil, clearError("Ces quatre coins ne forment pas une page.")
		}
		page.Corners = *change.Corners
	}
	switch change.Mode {
	case modeColor, modeGray, modeInk, modePhoto:
		page.Mode = change.Mode
	}
	if change.Turns != nil {
		page.Turns = (*change.Turns%4 + 4) % 4
	}
	page.Version++
	return session, s.write(session)
}

func (s *scanner) remove(id string) (*scanSession, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	session, err := s.read()
	if err != nil {
		return nil, err
	}
	s.removePhotos(id)
	session.Pages = slices.DeleteFunc(session.Pages, func(page scanPage) bool { return page.ID == id })
	return session, s.write(session)
}

// An image that is only black and white. The bits are in the order of PDF files.
type bitImage struct {
	rect   image.Rectangle
	stride int
	bits   []byte
}

func toInk(gray *image.Gray) *bitImage {
	w, h := gray.Rect.Dx(), gray.Rect.Dy()
	result := &bitImage{gray.Rect, (w + 7) / 8, make([]byte, (w+7)/8*h)}
	parallelRows(h, func(y int) {
		for x := range w {
			if gray.Pix[y*gray.Stride+x] >= 150 {
				result.bits[y*result.stride+x/8] |= 0x80 >> (x % 8)
			}
		}
	})
	return result
}

func (b *bitImage) ColorModel() color.Model { return color.GrayModel }
func (b *bitImage) Bounds() image.Rectangle { return b.rect }
func (b *bitImage) At(x, y int) color.Color {
	if b.bits[y*b.stride+x/8]&(0x80>>(x%8)) != 0 {
		return color.Gray{Y: 255}
	}
	return color.Gray{}
}

// Create the final page or its preview.
func (s *scanner) render(page scanPage, preview bool) (image.Image, error) {
	name := page.ID + ".jpg"
	if preview {
		name = page.ID + "-petit.jpg"
	}
	data, err := os.ReadFile(s.path(name))
	if err != nil {
		return nil, err
	}
	source, err := decodeImage(data)
	if err != nil {
		return nil, err
	}
	result := turned(straighten(upright(source, 1, 1), page.Corners), page.Turns)
	if page.Mode == modePhoto {
		return result, nil
	}
	whiten(result)
	switch page.Mode {
	case modeGray:
		return toGray(result), nil
	case modeInk:
		if preview {
			// Smooth letters show better what the large version looks like.
			return toGray(result), nil
		}
		return toInk(toGray(result)), nil
	}
	return result, nil
}

// Get the preview of a photo or a page: "<id>/photo" or "<id>/<version>".
func (s *scanner) picture(name string) (*Resource, error) {
	id, kind, _ := strings.Cut(name, "/")
	s.mutex.Lock()
	session, err := s.read()
	var page scanPage
	if err == nil {
		var found *scanPage
		if found, err = session.find(id); err == nil {
			page = *found
		}
	}
	s.mutex.Unlock()
	if err != nil {
		return nil, err
	}

	if kind == "photo" {
		data, err := os.ReadFile(s.path(page.ID + "-petit.jpg"))
		return &Resource{"image/jpeg", data}, err
	}
	result, err := s.render(page, true)
	if err != nil {
		return nil, err
	}
	var output bytes.Buffer
	if page.Mode == modeInk {
		gray := result.(*image.Gray)
		// Show clearly that there are no shades.
		for i, value := range gray.Pix {
			gray.Pix[i] = uint8(min(255, max(0, (int(value)-150)*4+128)))
		}
		err = png.Encode(&output, gray)
		return &Resource{"image/png", output.Bytes()}, err
	}
	err = jpeg.Encode(&output, result, &jpeg.Options{Quality: 85})
	return &Resource{"image/jpeg", output.Bytes()}, err
}

// Write the document into a file in a new folder. The mutex must be held.
func (s *scanner) create(session *scanSession, name string) (string, error) {
	if len(session.Pages) == 0 {
		return "", errNoScan
	}
	dir := s.path("pdf")
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	defer file.Close()

	pdf := newPDF(file)
	for i, page := range session.Pages {
		s.app.emit("scanning", params{"page": i + 1, "pages": len(session.Pages)})
		result, err := s.render(page, false)
		if err != nil {
			return "", err
		}
		if err := pdf.addPage(result); err != nil {
			return "", err
		}
	}
	if err := pdf.close(); err != nil {
		return "", err
	}
	return path, file.Close()
}

// Every system can use these names.
func scanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !strings.HasSuffix(strings.ToLower(name), ".pdf") {
		name += ".pdf"
	}
	if strings.TrimSpace(name[:len(name)-len(".pdf")]) == "" || !isValidLocalName(name) {
		return "", errName
	}
	return name, nil
}

// Save the document in the folder where the scan was started. The pages are
// only deleted if that worked. Returns the ID of the file.
func (s *scanner) save(name string) (any, error) {
	name, err := scanName(name)
	if err != nil {
		return nil, err
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()

	session, err := s.read()
	if err != nil {
		return nil, err
	}
	s.app.host.Working("transfer", true)
	defer s.app.host.Working("transfer", false)

	path, err := s.create(session, name)
	if err != nil {
		return nil, err
	}
	transfer := newTransfer(transferRequest{
		Sources:  []string{filepath.ToSlash(path)},
		Target:   session.Target,
		Conflict: keepBoth,
	})
	transfer.isUploading = s.app.host.IsUploading
	result := transfer.run()
	if len(result.Failures) > 0 {
		return nil, errors.New(result.Failures[0].Message)
	}
	if result.Files != 1 || len(transfer.written) != 1 {
		return nil, errNotFound
	}
	s.app.common.changed(session.Target)

	var id string
	for id = range transfer.written {
	}
	s.removeFiles()
	return params{"id": id, "name": nameOf(id), "dir": session.Target}, nil
}

// Let the user choose another place, for example if the cloud can't be reached.
// Returns whether that worked.
func (s *scanner) export(name string) (any, error) {
	name, err := scanName(name)
	if err != nil {
		return nil, err
	}
	s.mutex.Lock()
	session, err := s.read()
	var path string
	if err == nil {
		path, err = s.create(session, name)
	}
	s.mutex.Unlock()
	if err != nil {
		return nil, err
	}
	saved, err := s.app.host.Save(path, "Enregistrer le scan", name)
	if err == nil && saved {
		err = s.clear()
	}
	return saved, err
}
