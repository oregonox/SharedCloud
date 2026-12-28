// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/logger"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	desktop "github.com/wailsapp/wails/v2/pkg/runtime"

	"rcbridge/core"
)

const version = "1.1"

// Bridge is what the interface can access. It must not have any other exported
// functions.
type Bridge struct {
	app *core.App
	// Closed once the app is available.
	ready chan struct{}
}

// Call is explained at App.Call.
func (b *Bridge) Call(method string, input string) string {
	<-b.ready
	return b.app.Call(method, input)
}

// Everything that is logged could contain names of files.
type noLogger struct{ logger.Logger }

func (noLogger) Print(string)   {}
func (noLogger) Trace(string)   {}
func (noLogger) Debug(string)   {}
func (noLogger) Info(string)    {}
func (noLogger) Warning(string) {}
func (noLogger) Error(string)   {}
func (noLogger) Fatal(string)   {}

func main() {
	if err := run(); err != nil {
		showMessage("MesDrives n'a pas pu démarrer : " + core.Friendly(err))
		os.Exit(1)
	}
}

func run() error {
	// Unlike AppData\Roaming, this is never copied to other PCs.
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return errors.New("LOCALAPPDATA n'existe pas")
	}
	dir := filepath.Join(base, "MesDrives")

	bridge := &Bridge{ready: make(chan struct{})}
	files := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-bridge.ready
		bridge.app.ServeHTTP(w, r)
	})
	var window context.Context
	var startErr error

	err := wails.Run(&options.App{
		Title:     "MesDrives",
		Width:     1180,
		Height:    760,
		MinWidth:  720,
		MinHeight: 480,

		AssetServer:        &assetserver.Options{Handler: files},
		Bind:               []any{bridge},
		Logger:             noLogger{},
		LogLevelProduction: logger.ERROR,

		// This isn't called if the app is already running.
		OnStartup: func(ctx context.Context) {
			window = ctx
			app, err := core.NewApp(dir, &host{window: ctx}, nil)
			if err != nil {
				startErr = err
				desktop.Quit(ctx)
				return
			}
			bridge.app = app
			app.Start()
			close(bridge.ready)
		},
		OnBeforeClose: func(ctx context.Context) bool {
			if bridge.app == nil {
				return false
			}
			message := bridge.app.Busy()
			if message == "" {
				return false
			}
			answer, err := desktop.MessageDialog(ctx, desktop.MessageDialogOptions{
				Type:    desktop.QuestionDialog,
				Title:   "Quitter MesDrives ?",
				Message: message + "\n\nQuitter quand même ?",
			})
			return err == nil && answer != "Yes"
		},
		OnShutdown: func(context.Context) {
			if bridge.app != nil {
				bridge.app.Stop()
			}
		},

		// Two instances would overwrite the configuration of the other one.
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "io.github.oregonox.mesdrives",
			OnSecondInstanceLaunch: func(options.SecondInstanceData) {
				if window != nil {
					desktop.WindowUnminimise(window)
					desktop.Show(window)
				}
			},
		},
		DragAndDrop: &options.DragAndDrop{EnableFileDrop: true},
		Windows: &windows.Options{
			WebviewUserDataPath: filepath.Join(dir, "fenetre"),
			Theme:               windows.SystemDefault,
			DisablePinchZoom:    true,
			Messages:            &messages,
		},
	})
	if startErr != nil {
		return startErr
	}
	return err
}

// Implements core.Host.
type host struct {
	window context.Context
}

func (h *host) Device() (string, error) {
	data, err := json.Marshal(map[string]any{
		"platform": "windows",
		"version":  version,
		"places":   localPlaces(),
	})
	return string(data), err
}

func (h *host) Event(name string, data string) {
	desktop.EventsEmit(h.window, name, json.RawMessage(data))
}

// Everything that Android needs to know doesn't matter here.

func (h *host) ConfigPassword() (string, error) { return "", nil }
func (h *host) ConfigChanged()                  {}
func (h *host) Working(string, bool)            {}
func (h *host) SyncWanted()                     {}
func (h *host) IsUploading(string) bool         { return false }
func (h *host) Picture(string, int) ([]byte, error) {
	return nil, errors.ErrUnsupported
}

func (h *host) Protect(data []byte) ([]byte, error)   { return protect(data) }
func (h *host) Unprotect(data []byte) ([]byte, error) { return unprotect(data) }
func (h *host) Delete(path string) error              { return moveToTrash(path) }
func (h *host) OpenURL(url string) error              { return openURL(url) }
func (h *host) CopySecret(text string) error          { return copySecret(text) }
func (h *host) HideFromScreenshots(hide bool)         { setScreenProtection(hide) }

func (h *host) Open(_ string, path string, choose bool) error {
	return openFile(filepath.FromSlash(path), choose)
}

func (h *host) Pick(title string, multiple bool) (string, error) {
	var paths []string
	var err error
	options := desktop.OpenDialogOptions{Title: title}
	if multiple {
		paths, err = desktop.OpenMultipleFilesDialog(h.window, options)
	} else {
		var path string
		if path, err = desktop.OpenFileDialog(h.window, options); path != "" {
			paths = []string{path}
		}
	}
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(core.ToIDs(paths))
	return string(data), err
}

func (h *host) Save(path string, title string, name string) (bool, error) {
	target, err := desktop.SaveFileDialog(h.window, desktop.SaveDialogOptions{Title: title, DefaultFilename: name})
	if err != nil || target == "" {
		return false, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	return true, os.WriteFile(target, data, 0o600)
}

func (h *host) Call(method string, input string) (string, error) {
	var p struct{ Path string }
	if err := json.Unmarshal([]byte(input), &p); err != nil {
		return "", err
	}
	if method == "show" {
		return "", showFile(p.Path)
	}
	return "", errors.ErrUnsupported
}

var messages = windows.Messages{
	InstallationRequired: "MesDrives a besoin de WebView2, un composant gratuit de Microsoft. Cliquez sur OK pour le télécharger et l'installer. Cela se fait sans fenêtre : patientez un peu.",
	UpdateRequired:       "Le composant WebView2 de Microsoft doit être mis à jour. Cliquez sur OK pour le faire. Cela se fait sans fenêtre : patientez un peu.",
	MissingRequirements:  "Composant manquant",
	Webview2NotInstalled: "WebView2 n'est pas installé",
	Error:                "Erreur",
	FailedToInstall:      "L'installation de WebView2 a échoué. Réessayez.",
	DownloadPage:         "MesDrives a besoin de WebView2, un composant gratuit de Microsoft. Cliquez sur OK pour ouvrir la page de téléchargement. Version minimale : ",
	PressOKToInstall:     "Cliquez sur OK pour l'installer.",
	ContactAdmin:         "MesDrives a besoin de WebView2, un composant gratuit de Microsoft. Demandez à l'administrateur de ce PC de l'installer.",
	InvalidFixedWebview2: "La version de WebView2 indiquée n'est pas valide.",
	WebView2ProcessCrash: "L'affichage a cessé de fonctionner. Relancez MesDrives.",
}
