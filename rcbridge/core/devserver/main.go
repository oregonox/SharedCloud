// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// Shows the interface in a normal browser. This is only for testing because
// every program on the computer could connect to it.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"rcbridge/core"
	"rcbridge/core/fakehost"
)

func main() {
	dir := os.Getenv("MESDRIVES_TEST_DIR")
	address := os.Getenv("MESDRIVES_TEST_ADDRESS")
	root := os.Getenv("MESDRIVES_TEST_PC")
	platform := os.Getenv("MESDRIVES_TEST_PLATFORM")
	if dir == "" || address == "" || !filepath.IsAbs(root) {
		fmt.Fprintln(os.Stderr, "Ce programme sert seulement aux tests de MesDrives.")
		os.Exit(1)
	}
	if platform == "" {
		platform = "windows"
	}

	host := fakehost.New(root, platform)
	var mutex sync.Mutex
	clients := map[chan string]bool{}
	host.Emit = func(event string, data string) {
		message, _ := json.Marshal([]any{event, json.RawMessage(data)})
		mutex.Lock()
		defer mutex.Unlock()
		for client := range clients {
			select {
			case client <- string(message):
			default:
			}
		}
	}
	// The next file that will be "chosen" is written in there.
	host.Next = func() []string {
		path, err := os.ReadFile(os.Getenv("MESDRIVES_TEST_PICK"))
		if err != nil {
			return nil
		}
		return []string{string(path)}
	}
	host.Target = func() string { return os.Getenv("MESDRIVES_TEST_SAVE") }

	var docs core.Documents
	if host.Docs != nil {
		docs = host.Docs
	}
	app, err := core.NewApp(dir, host, docs)
	if err != nil {
		panic(err)
	}
	app.Start()

	http.Handle("/image", app)
	http.Handle("/thumbnail", app)
	http.Handle("/photo", app)
	http.Handle("/cover", app)
	http.Handle("/media", app)
	http.Handle("/scan", app)
	http.Handle("/pdf", app)
	// The files can be changed without compiling this again.
	if files := os.Getenv("MESDRIVES_TEST_UI"); files != "" {
		http.Handle("/", http.FileServer(http.Dir(files)))
	} else {
		http.Handle("/", app)
	}
	http.HandleFunc("/call", func(w http.ResponseWriter, r *http.Request) {
		input, _ := io.ReadAll(r.Body)
		io.WriteString(w, app.Call(r.URL.Query().Get("method"), string(input)))
	})
	http.HandleFunc("/started", func(w http.ResponseWriter, r *http.Request) {
		select {
		case path := <-host.Started:
			io.WriteString(w, path)
		case <-time.After(100 * time.Millisecond):
		}
	})
	http.HandleFunc("/events", func(w http.ResponseWriter, r *http.Request) {
		client := make(chan string, 1000)
		mutex.Lock()
		clients[client] = true
		mutex.Unlock()
		defer func() {
			mutex.Lock()
			delete(clients, client)
			mutex.Unlock()
		}()

		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		for {
			select {
			case message := <-client:
				fmt.Fprintf(w, "data: %s\n\n", message)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	})
	panic(http.ListenAndServe(address, nil))
}
