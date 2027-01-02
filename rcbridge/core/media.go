// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rclone/rclone/fs"

	"rcbridge"
)

// Videos are played while they are being loaded. The window asks for parts of the
// file, and there is never a decrypted copy of it on the device.

// MediaPart is how much is loaded at once. This is small enough for starting fast.
const MediaPart = 1 << 20

const (
	mediaPath = "/media"
	// Reading a bit too much is faster than another request.
	mediaSkip    = 512 << 10
	mediaStreams = 3
	mediaIdle    = 30 * time.Second
)

var videoTypes = map[string]bool{
	"3gp": true, "avi": true, "m4v": true, "mkv": true, "mov": true, "mp4": true, "mpg": true, "mts": true, "webm": true,
}

// Files stay open between two parts. Otherwise, every part would need another
// request, which is slow and not every cloud likes that.
type mediaStream struct {
	id     string
	pos    int64
	in     io.ReadCloser
	cancel context.CancelFunc
	timer  *time.Timer
}

func (s *mediaStream) close() {
	s.cancel()
	s.in.Close()
}

type media struct {
	app     *App
	mutex   sync.Mutex
	streams []*mediaStream
}

// Get a file that is already open at this position. Nobody else can use it until
// it is kept again.
func (m *media) take(id string, start int64) *mediaStream {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	for i, s := range m.streams {
		if s.id == id && s.pos <= start && start-s.pos <= mediaSkip {
			s.timer.Stop()
			m.streams = slices.Delete(m.streams, i, i+1)
			return s
		}
	}
	return nil
}

func (m *media) keep(s *mediaStream) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if len(m.streams) == mediaStreams {
		m.streams[0].timer.Stop()
		m.streams[0].close()
		m.streams = slices.Delete(m.streams, 0, 1)
	}
	m.streams = append(m.streams, s)
	s.timer = time.AfterFunc(mediaIdle, func() { m.drop(s) })
}

func (m *media) drop(s *mediaStream) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if i := slices.Index(m.streams, s); i >= 0 {
		m.streams = slices.Delete(m.streams, i, i+1)
		s.close()
	}
}

func (m *media) open(id string, start int64) (*mediaStream, error) {
	// This is used for longer than a single request.
	ctx, cancel := context.WithCancel(context.Background())
	in, err := m.app.openFrom(ctx, id, start)
	if err != nil {
		cancel()
		return nil, err
	}
	return &mediaStream{id: id, pos: start, in: in, cancel: cancel}, nil
}

// Read a file from a position until its end.
func (a *App) openFrom(ctx context.Context, id string, start int64) (io.ReadCloser, error) {
	if isLocal(id) {
		file, err := openLocal(id)
		if err != nil {
			return nil, err
		}
		if _, err := file.Seek(start, io.SeekStart); err != nil {
			// Other apps may only allow reading everything in order.
			if _, err := io.CopyN(io.Discard, file, start); err != nil {
				file.Close()
				return nil, err
			}
		}
		return file, nil
	}
	if a.offline.isUsable(id) {
		if file, store, ok := a.offline.find(id); ok {
			object, err := store.NewObject(ctx, file.Copy)
			if err != nil {
				return nil, err
			}
			return object.Open(ctx, &fs.RangeOption{Start: start, End: -1})
		}
	}
	return rcbridge.RbDocOpenFrom(ctx, id, start)
}

func (s *mediaStream) read(start int64, data []byte) error {
	if start > s.pos {
		n, err := io.CopyN(io.Discard, s.in, start-s.pos)
		s.pos += n
		if err != nil {
			return err
		}
	}
	n, err := io.ReadFull(s.in, data)
	s.pos += int64(n)
	return err
}

// LoadMedia returns a part of a video. Its length is always the same for the same
// size and position. The size comes from the list, so that the caller can answer
// before anything is loaded.
func (a *App) LoadMedia(id string, size int64, start int64) ([]byte, error) {
	if a.broken != "" || !videoTypes[extension(nameOf(id))] || start < 0 || start >= size {
		return nil, errNotFound
	}
	data := make([]byte, min(MediaPart, size-start))
	if err := a.media.read(id, start, data); err != nil {
		return nil, err
	}
	return data, nil
}

func (m *media) read(id string, start int64, data []byte) error {
	s := m.take(id, start)
	if s != nil {
		if err := s.read(start, data); err == nil {
			m.keep(s)
			return nil
		}
		// The connection may have been closed in the meantime.
		s.close()
	}
	s, err := m.open(id, start)
	if err != nil {
		return err
	}
	if err := s.read(start, data); err != nil {
		s.close()
		return err
	}
	m.keep(s)
	return nil
}

func (m *media) close() {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	for _, s := range m.streams {
		s.timer.Stop()
		s.close()
	}
	m.streams = nil
}

// Reads any part of a large file. This only needs a new request when jumping to
// another position, so reading from the beginning to the end needs a single one.
type partReader struct {
	media *media
	id    string
	size  int64

	mutex sync.Mutex
	// The last ones that were used come last.
	parts []filePart
}

type filePart struct {
	start int64
	data  []byte
}

const maxParts = 4

func (r *partReader) part(start int64) ([]byte, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	for i, part := range r.parts {
		if part.start == start {
			r.parts = append(slices.Delete(r.parts, i, i+1), part)
			return part.data, nil
		}
	}
	data := make([]byte, min(MediaPart, r.size-start))
	if err := r.media.read(r.id, start, data); err != nil {
		return nil, err
	}
	if len(r.parts) == maxParts {
		r.parts = slices.Delete(r.parts, 0, 1)
	}
	r.parts = append(r.parts, filePart{start, data})
	return data, nil
}

// ReadAt implements io.ReaderAt.
func (r *partReader) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		if off < 0 || off >= r.size {
			return n, io.EOF
		}
		start := off / MediaPart * MediaPart
		data, err := r.part(start)
		if err != nil {
			return n, err
		}
		count := copy(p[n:], data[off-start:])
		n += count
		off += int64(count)
	}
	return n, nil
}

// MediaStart returns the position that is wanted by the Range header.
func MediaStart(header string) int64 {
	first, _, _ := strings.Cut(strings.TrimPrefix(header, "bytes="), "-")
	start, err := strconv.ParseInt(first, 10, 64)
	if err != nil {
		return 0
	}
	return start
}

// The window may get less than it wanted. It asks for the next part then.
func (a *App) serveMedia(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	size, _ := strconv.ParseInt(query.Get("size"), 10, 64)
	start := MediaStart(r.Header.Get("Range"))
	data, err := a.LoadMedia(query.Get("id"), size, start)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, start+int64(len(data))-1, size))
	w.Header().Set("Content-Length", fmt.Sprint(len(data)))
	w.WriteHeader(http.StatusPartialContent)
	w.Write(data)
}
