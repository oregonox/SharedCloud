// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestMedia(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud})
	video := make([]byte, 3*MediaPart+12345)
	rand.New(rand.NewSource(1)).Read(video)
	a.write(a.clouds+"/Un/film.mp4", string(video))
	local := filepath.Join(t.TempDir(), "film.MOV")
	a.noError(os.WriteFile(local, video, 0o600))
	size := int64(len(video))

	for _, id := range []string{"Un:film.mp4", filepath.ToSlash(local)} {
		// In order, and then like someone who moves to other positions.
		for _, start := range []int64{0, MediaPart, 2 * MediaPart, 3 * MediaPart, size - 1, 100, 100 + MediaPart + 5000, 17, 0} {
			data, err := a.LoadMedia(id, size, start)
			a.noError(err)
			if !bytes.Equal(data, video[start:min(size, start+MediaPart)]) {
				t.Errorf("wrong part of %s at %d", id, start)
			}
		}
		if len(a.media.streams) > mediaStreams {
			t.Error("too many open files")
		}
		for _, start := range []int64{-1, size, size + 5} {
			if _, err := a.LoadMedia(id, size, start); err == nil {
				t.Errorf("%d was accepted", start)
			}
		}
	}

	// Reading in order only needs one open file.
	stream := a.media.streams[len(a.media.streams)-1]
	_, err := a.LoadMedia(stream.id, size, stream.pos)
	a.noError(err)
	expect(t, a.media.streams[len(a.media.streams)-1] == stream, true)
	// The connection was closed in the meantime.
	stream.in.Close()
	data, err := a.LoadMedia(stream.id, size, stream.pos)
	a.noError(err)
	expect(t, len(data), MediaPart)
	for _, s := range append([]*mediaStream{}, a.media.streams...) {
		a.media.drop(s)
	}
	expect(t, len(a.media.streams), 0)

	request := httptest.NewRequest(http.MethodGet, "/media?size="+fmt.Sprint(size)+"&id="+url.QueryEscape("Un:film.mp4"), nil)
	request.Header.Set("Range", "bytes=3145728-")
	response := httptest.NewRecorder()
	a.ServeHTTP(response, request)
	expect(t, response.Code, http.StatusPartialContent)
	expect(t, response.Header().Get("Content-Range"), fmt.Sprintf("bytes 3145728-%d/%d", size-1, size))
	expect(t, bytes.Equal(response.Body.Bytes(), video[3*MediaPart:]), true)

	// This must not be a way to read other files.
	a.write(a.clouds+"/Un/secret.txt", "secret")
	if _, err := a.LoadMedia("Un:secret.txt", 6, 0); err == nil {
		t.Error("another file was read")
	}
}
