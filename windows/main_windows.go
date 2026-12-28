// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"context"
	"embed"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/logger"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	desktop "github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed ui
var uiFiles embed.FS

// Bridge is what the interface can access. It must not have any other exported
// functions.
type Bridge struct {
	app *App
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
		showMessage("MesDrives n'a pas pu démarrer : " + friendly(err))
		os.Exit(1)
	}
}

func run() error {
	// Unlike AppData\Roaming, this is never copied to other PCs.
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return errNotFound
	}
	dir := filepath.Join(base, "MesDrives")
	assets, err := fs.Sub(uiFiles, "ui")
	if err != nil {
		return err
	}

	bridge := &Bridge{ready: make(chan struct{})}
	images := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-bridge.ready
		bridge.app.ServeHTTP(w, r)
	})
	var window context.Context
	var startErr error

	err = wails.Run(&options.App{
		Title:     "MesDrives",
		Width:     1180,
		Height:    760,
		MinWidth:  720,
		MinHeight: 480,

		AssetServer:        &assetserver.Options{Assets: assets, Handler: images},
		Bind:               []any{bridge},
		Logger:             noLogger{},
		LogLevelProduction: logger.ERROR,

		// This isn't called if the app is already running.
		OnStartup: func(ctx context.Context) {
			window = ctx
			app, err := newApp(dir)
			if err != nil {
				startErr = err
				desktop.Quit(ctx)
				return
			}
			connectWindow(app, ctx)
			bridge.app = app
			app.start()
			close(bridge.ready)
		},
		OnBeforeClose: func(ctx context.Context) bool {
			if bridge.app == nil {
				return false
			}
			message := bridge.app.busy()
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
				bridge.app.stop()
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

func connectWindow(app *App, window context.Context) {
	app.emit = func(event string, data any) { desktop.EventsEmit(window, event, data) }
	app.hideFrom = setScreenProtection
	app.pickFiles = func(title string) ([]string, error) {
		return desktop.OpenMultipleFilesDialog(window, desktop.OpenDialogOptions{Title: title})
	}
	app.pickSave = func(title string, name string) (string, error) {
		return desktop.SaveFileDialog(window, desktop.SaveDialogOptions{Title: title, DefaultFilename: name})
	}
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
