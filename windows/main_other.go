// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build !windows

// Shows the interface in a normal browser. This is only for testing because
// every program on the computer could connect to it.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
)

func main() {
	dir := os.Getenv("MESDRIVES_TEST_DIR")
	address := os.Getenv("MESDRIVES_TEST_ADDRESS")
	if dir == "" || address == "" {
		fmt.Fprintln(os.Stderr, "Cette appli est faite pour Windows. Voir docs/WINDOWS.md.")
		os.Exit(1)
	}

	app, err := newApp(dir)
	if err != nil {
		panic(err)
	}

	var mutex sync.Mutex
	clients := map[chan string]bool{}
	app.emit = func(event string, data any) {
		message, _ := json.Marshal([]any{event, data})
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
	app.pickFiles = func(string) ([]string, error) {
		path, err := os.ReadFile(os.Getenv("MESDRIVES_TEST_PICK"))
		return []string{string(path)}, err
	}
	app.pickSave = func(string, string) (string, error) { return os.Getenv("MESDRIVES_TEST_SAVE"), nil }
	app.start()

	http.Handle("/", http.FileServer(http.Dir("ui")))
	http.Handle("/image", app)
	http.HandleFunc("/call", func(w http.ResponseWriter, r *http.Request) {
		input, _ := io.ReadAll(r.Body)
		io.WriteString(w, app.Call(r.URL.Query().Get("method"), string(input)))
	})
	http.HandleFunc("/started", func(w http.ResponseWriter, r *http.Request) {
		select {
		case path := <-startedPrograms:
			io.WriteString(w, path)
		default:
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
