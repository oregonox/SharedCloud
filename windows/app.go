// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rclone/rclone/fs/config"

	"rcbridge"
)

const (
	version = "1.0"

	maxTextSize  = 1 << 20
	maxImageSize = 50 << 20
)

// App is everything except the window. The interface only uses Call and the
// events, so there is no server that other programs could connect to.
type App struct {
	dir string
	// Set if the configuration can't be read.
	broken string

	state  *state
	setup  *setup
	common *common
	opened *opened

	handlers map[string]func(json.RawMessage) (any, error)

	// These depend on the window.
	emit      func(event string, data any)
	pickFiles func(title string) ([]string, error)
	pickSave  func(title string, name string) (string, error)
	hideFrom  func(protect bool)

	mutex      sync.Mutex
	search     *search
	importPath string
	transfers  []*transfer
	wake       chan struct{}
}

func newApp(dir string) (*App, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}

	a := &App{
		dir:       dir,
		state:     loadState(filepath.Join(dir, "etat.json")),
		emit:      func(string, any) {},
		pickFiles: func(string) ([]string, error) { return nil, errCancelled },
		pickSave:  func(string, string) (string, error) { return "", errCancelled },
		hideFrom:  func(bool) {},
		wake:      make(chan struct{}, 1),
	}
	a.setup = &setup{app: a}
	a.common = newCommon(a)
	a.opened = newOpened(a)
	a.addHandlers()

	if err := config.SetCacheDir(filepath.Join(dir, "cache")); err != nil {
		return nil, err
	}
	rcbridge.RbInit()
	rcbridge.RbSetLogVerbosity(0)
	if err := a.loadConfig(); err != nil {
		a.broken = "Vos connexions ne peuvent pas être lues sur ce PC. Elles sont liées à votre compte Windows et ne peuvent pas être copiées depuis un autre PC."
	}
	return a, nil
}

// Start everything that runs in the background.
func (a *App) start() {
	go a.runTransfers()
	if a.broken == "" {
		a.opened.load()
		go a.opened.loop()
		go a.common.loop()
	}
}

func (a *App) stop() {
	a.mutex.Lock()
	for _, transfer := range a.transfers {
		transfer.cancel()
	}
	if a.search != nil {
		a.search.cancel()
	}
	a.mutex.Unlock()

	a.setup.cancel()
	if a.broken == "" {
		a.common.close()
		done := make(chan struct{})
		go func() {
			<-a.common.ended
			a.opened.close()
			close(done)
		}()
		// Everything continues the next time the app is opened.
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}
}

// What would be interrupted by closing the app.
func (a *App) busy() string {
	a.mutex.Lock()
	transfers := len(a.transfers)
	a.mutex.Unlock()

	switch {
	case transfers > 0:
		return "Une copie est en cours. Si vous quittez, elle s'arrête. Les fichiers déjà copiés sont conservés."
	case a.broken == "" && a.opened.hasChanges():
		return "Un fichier modifié n'est pas encore enregistré dans le cloud. Si vous quittez, il sera envoyé à la prochaine ouverture de MesDrives."
	case a.common.isRunning():
		return "Le dossier commun est en cours de copie. Si vous quittez, la copie reprendra à la prochaine ouverture de MesDrives."
	}
	return ""
}

// The configuration.

func (a *App) configPath() string { return filepath.Join(a.dir, "rclone.conf") }
func (a *App) keyPath() string    { return filepath.Join(a.dir, "cle.bin") }

// Get the password of the configuration. Windows encrypts it for this account.
func (a *App) configPassword() (string, error) {
	data, err := os.ReadFile(a.keyPath())
	if err == nil {
		password, err := unprotect(data)
		return string(password), err
	} else if !os.IsNotExist(err) {
		return "", err
	}

	if _, err := os.Stat(a.configPath()); err == nil {
		return "", errNotFound
	}
	password := randomText(passwordAlphabet, 64)
	if data, err = protect([]byte(password)); err != nil {
		return "", err
	}
	return password, writeFile(a.keyPath(), data)
}

func (a *App) loadConfig() error {
	password, err := a.configPassword()
	if err != nil {
		// Never use the configuration of an installed rclone instead.
		rcbridge.RbConfigSetPath(filepath.Join(a.dir, "vide.conf"), nil)
		return err
	}

	var rbErr rcbridge.RbError
	if !rcbridge.RbConfigSetPath(a.configPath(), &rbErr) ||
		!rcbridge.RbConfigSetPassword(password, &rbErr) {
		return rbErr.AsError()
	}
	// rclone can't save anything before it has loaded a file.
	if _, err := os.Stat(a.configPath()); os.IsNotExist(err) {
		if err := writeFile(a.configPath(), nil); err != nil {
			return err
		}
	}
	if !rcbridge.RbConfigLoad(true, &rbErr) || !rcbridge.RbConfigSave(&rbErr) {
		return rbErr.AsError()
	}
	return nil
}

// Start again after the configuration has become unreadable.
func (a *App) reset() error {
	if a.broken == "" {
		return errBusy
	}
	suffix := ".ancien-" + time.Now().Format("20060102-150405")
	for _, path := range []string{a.configPath(), a.keyPath(), a.opened.list} {
		if err := os.Rename(path, path+suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := a.loadConfig(); err != nil {
		return err
	}
	a.broken = ""
	go a.opened.loop()
	go a.common.loop()
	return nil
}

func (a *App) importConfig(password string) error {
	a.mutex.Lock()
	path := a.importPath
	a.mutex.Unlock()
	if path == "" {
		return errCancelled
	}
	own, err := a.configPassword()
	if err != nil {
		return err
	}

	err = a.common.paused(func() error {
		var rbErr rcbridge.RbError
		if !rcbridge.RbConfigImport(path, password, a.configPath(), own, &rbErr) {
			err := rbErr.AsError()
			if strings.Contains(err.Error(), "not allowed to ask for password") {
				return clearError("Mot de passe incorrect.")
			}
			return clearError("Ce fichier n'a pas pu être importé. Choisissez celui que l'appli du téléphone a exporté.")
		}
		a.state.change(func(s *stateData) { s.Common = newCommonState() })
		return nil
	})
	if err == nil {
		a.common.request()
	}
	return err
}

func (a *App) exportConfig(password string) (bool, error) {
	if utf8.RuneCountInString(password) < 8 {
		return false, clearError("Choisissez un mot de passe d'au moins 8 caractères.")
	}
	own, err := a.configPassword()
	if err != nil {
		return false, err
	}
	path, err := a.pickSave("Enregistrer la configuration", "mesdrives.conf")
	if err != nil || path == "" {
		return false, err
	}

	var rbErr rcbridge.RbError
	if !rcbridge.RbConfigExport(path, password, a.configPath(), own, &rbErr) {
		return false, rbErr.AsError()
	}
	return true, nil
}

// The start page.

type place struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// "folder", "drive", "cloud", or "vault".
	Kind string `json:"kind"`
	// The type of the folder or of the cloud.
	Type string `json:"type,omitempty"`
	// What an encrypted folder encrypts.
	Wrapped string `json:"wrapped,omitempty"`
}

type home struct {
	Version string         `json:"version"`
	Broken  string         `json:"broken,omitempty"`
	Prefs   map[string]any `json:"prefs"`
	Common  *commonStatus  `json:"common"`
	Places  []place        `json:"places"`
	// Folders whose contents are shown decrypted elsewhere.
	Hidden []string `json:"hidden"`
}

func (a *App) home() (*home, error) {
	h := &home{
		Version: version,
		Broken:  a.broken,
		Prefs:   a.state.get().Prefs,
		Common:  &commonStatus{Clouds: []commonCloud{}},
		Places:  localPlaces(),
		Hidden:  []string{},
	}
	if a.broken != "" {
		return h, nil
	}

	configs, err := remoteConfigs()
	if err != nil {
		return nil, err
	}
	if h.Common, err = a.common.status(); err != nil {
		return nil, err
	}

	var clouds []place
	for remote, config := range configs {
		member := isCommonMember(config)
		if (member || config["type"] == typeVault) && config["remote"] != "" {
			h.Hidden = append(h.Hidden, config["remote"])
		}
		if member || config[optHardBlocked] == "true" || strings.Contains(remote, testSuffix) {
			continue
		}
		kind := "cloud"
		if config["type"] == typeVault {
			kind = "vault"
		}
		clouds = append(clouds, place{remote + ":", remote, kind, config["type"], config["remote"]})
	}
	sort.Slice(clouds, func(i, j int) bool {
		return strings.ToLower(clouds[i].Name) < strings.ToLower(clouds[j].Name)
	})
	h.Places = append(h.Places, clouds...)
	return h, nil
}

func (a *App) startSearch(places []string) error {
	h, err := a.home()
	if err != nil {
		return err
	}

	a.mutex.Lock()
	defer a.mutex.Unlock()
	if a.search != nil {
		a.search.cancel()
	}
	a.search = newSearch(places, h.Hidden, func() { a.emit("search", nil) })
	return nil
}

func (a *App) stopSearch() {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if a.search != nil {
		a.search.cancel()
		a.search = nil
	}
}

func (a *App) currentSearch() *search {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	return a.search
}

// Accounts.

func (a *App) renameConnection(from string, to string) error {
	if from == to {
		return nil
	}
	if to == "" || !isValidAccountName(to) {
		return errName
	}
	return a.common.paused(func() error {
		configs, err := remoteConfigs()
		if err != nil {
			return err
		}
		if _, ok := configs[from]; !ok {
			return errNotFound
		}
		for remote := range configs {
			// Windows would use the same folder for the cache.
			if remote != from && strings.EqualFold(remote, to) {
				return errExists
			}
		}
		if err := renameRemote(from, to); err != nil {
			return err
		}
		a.state.change(func(s *stateData) {
			if value, ok := s.Common.Success[from]; ok {
				s.Common.Success[to] = value
				delete(s.Common.Success, from)
			}
			delete(s.Common.Errors, from)
		})
		a.opened.renamed(from+":", to+":")
		return nil
	})
}

func (a *App) deleteConnection(remote string) error {
	err := a.common.paused(func() error {
		configs, err := remoteConfigs()
		if err != nil {
			return err
		}
		if _, ok := configs[remote]; !ok {
			return errNotFound
		} else if isCommonMember(configs[remote]) {
			return errBusy
		}
		// Copies of the common folder are useless without their cloud. The
		// original is kept because it is the only one with the passwords.
		for _, member := range commonMembers(configs) {
			if member.cloud == remote && !member.main {
				if err := deleteRemote(member.remote); err != nil {
					return err
				}
			}
		}
		return deleteRemote(remote)
	})
	if err == nil {
		a.common.resetCloud(remote)
		a.common.request()
	}
	return err
}

// Transfers.

func (a *App) startTransfer(request transferRequest) error {
	if len(request.Sources) == 0 || request.Target == "" {
		return errCancelled
	}
	switch request.Conflict {
	case keepBoth, replace, skip:
	default:
		return errCancelled
	}
	transfer := newTransfer(request)
	transfer.onRenamed = a.opened.renamed

	a.mutex.Lock()
	a.transfers = append(a.transfers, transfer)
	a.mutex.Unlock()
	select {
	case a.wake <- struct{}{}:
	default:
	}
	return nil
}

func (a *App) nextTransfer() (*transfer, int) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if len(a.transfers) == 0 {
		return nil, 0
	}
	return a.transfers[0], len(a.transfers) - 1
}

func (a *App) emitProgress(t *transfer) {
	_, queued := a.nextTransfer()
	a.emit("progress", params{
		"move": t.request.Move, "progress": t.getProgress(), "queued": queued,
	})
}

// One after the other, because doing several at once is not faster.
func (a *App) runTransfers() {
	for range a.wake {
		for {
			transfer, _ := a.nextTransfer()
			if transfer == nil {
				break
			}

			done := make(chan transferResult, 1)
			go func() { done <- transfer.run() }()
			ticker := time.NewTicker(300 * time.Millisecond)
			var result transferResult
			for running := true; running; {
				select {
				case result = <-done:
					running = false
				case <-ticker.C:
					a.emitProgress(transfer)
				}
			}
			ticker.Stop()

			a.mutex.Lock()
			a.transfers = a.transfers[1:]
			queued := len(a.transfers)
			a.mutex.Unlock()

			changed := append(transfer.request.parents(), transfer.request.Target)
			a.emit("transferred", params{
				"move": transfer.request.Move, "result": result, "changed": changed, "queued": queued,
			})
			a.common.changed(changed...)
		}
	}
}

func (a *App) cancelTransfers() {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	for _, transfer := range a.transfers {
		transfer.cancel()
	}
}

// Opening files.

func (a *App) open(id string, confirmed bool, chooseApp bool) (any, error) {
	if isRoot(id) {
		return nil, errName
	}
	// Nobody should start a program by accident.
	if isProgram(nameOf(id)) && !confirmed {
		return params{"program": true}, nil
	}

	path, editable := filepath.FromSlash(id), true
	if !isLocal(id) {
		var err error
		if path, editable, err = a.opened.get(id); err != nil {
			return nil, err
		}
	} else if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	return params{"readOnly": !editable}, openFile(path, chooseApp)
}

func (a *App) text(id string) (any, error) {
	var data []byte
	var err error
	if isLocal(id) {
		var info os.FileInfo
		if info, err = os.Stat(filepath.FromSlash(id)); err == nil {
			if info.Size() > maxTextSize {
				return nil, errTooLarge
			}
			data, err = os.ReadFile(filepath.FromSlash(id))
		}
	} else {
		data, err = rcbridge.RbDocRead(context.Background(), id, maxTextSize)
	}
	if err != nil {
		return nil, tooLarge(err)
	}
	return params{"text": decodeText(data)}, nil
}

// Old programs still use another encoding than UTF-8.
func decodeText(data []byte) string {
	switch {
	case len(data) >= 2 && data[0] == 0xff && data[1] == 0xfe:
		return decodeUTF16(data[2:], false)
	case len(data) >= 2 && data[0] == 0xfe && data[1] == 0xff:
		return decodeUTF16(data[2:], true)
	case utf8.Valid(data):
		return strings.TrimPrefix(string(data), "\ufeff")
	}
	return decodeWindows1252(data)
}

// ServeHTTP is called for images by the window.
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	kind := imageTypes[extension(nameOf(id))]
	if r.Method != http.MethodGet || r.URL.Path != "/image" || kind == "" || a.broken != "" {
		http.NotFound(w, r)
		return
	}

	var data []byte
	var err error
	if isLocal(id) {
		var info os.FileInfo
		if info, err = os.Stat(filepath.FromSlash(id)); err == nil {
			if info.Size() > maxImageSize {
				err = errTooLarge
			} else {
				data, err = os.ReadFile(filepath.FromSlash(id))
			}
		}
	} else {
		data, err = rcbridge.RbDocRead(r.Context(), id, maxImageSize)
	}
	if err != nil {
		http.Error(w, "failed", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", kind)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", fmt.Sprint(len(data)))
	w.Write(data)
}

// The functions that the interface can use.

type callResult struct {
	Result any    `json:"result"`
	Error  string `json:"error,omitempty"`
}

// Call is the only function that the interface can access. Everything is JSON.
func (a *App) Call(method string, input string) (output string) {
	reply := func(r callResult) string {
		data, err := json.Marshal(r)
		if err != nil {
			return `{"error":"Erreur inattendue."}`
		}
		return string(data)
	}
	defer func() {
		if r := recover(); r != nil {
			output = reply(callResult{Error: "Erreur inattendue."})
		}
	}()

	handler, ok := a.handlers[method]
	if !ok {
		return reply(callResult{Error: "Fonction inconnue."})
	}
	if a.broken != "" && method != "home" && method != "reset" {
		return reply(callResult{Error: a.broken})
	}
	result, err := handler(json.RawMessage(input))
	return reply(callResult{result, friendly(err)})
}

func with[T any](f func(T) (any, error)) func(json.RawMessage) (any, error) {
	return func(input json.RawMessage) (any, error) {
		var value T
		if err := json.Unmarshal(input, &value); err != nil {
			return nil, err
		}
		return f(value)
	}
}

func (a *App) addHandlers() {
	type none struct{}
	type idArgs struct{ ID string }
	type idsArgs struct{ IDs []string }
	type nameArgs struct{ ID, Name string }
	type passwordArgs struct{ Password, Password2 string }

	a.handlers = map[string]func(json.RawMessage) (any, error){
		"home":  with(func(none) (any, error) { return a.home() }),
		"reset": with(func(none) (any, error) { return nil, a.reset() }),
		"prefs": with(func(p map[string]any) (any, error) {
			a.state.change(func(s *stateData) {
				for key, value := range p {
					s.Prefs[key] = value
				}
			})
			return nil, nil
		}),

		"list": with(func(p struct {
			ID     string
			Forget bool
		}) (any, error) {
			if p.Forget {
				forget(p.ID)
			}
			return list(p.ID)
		}),
		"created": with(func(p idArgs) (any, error) { return listCreated(p.ID) }),
		"mkdir": with(func(p nameArgs) (any, error) {
			if err := checkNewName(p.ID, p.Name, ""); err != nil {
				return nil, err
			}
			item, err := createDir(p.ID, p.Name)
			if err == nil {
				a.common.changed(p.ID)
			}
			return item, err
		}),
		"rename": with(func(p nameArgs) (any, error) {
			if isRoot(p.ID) {
				return nil, errName
			}
			if err := checkNewName(parentID(p.ID), p.Name, p.ID); err != nil {
				return nil, err
			}
			id, err := rename(p.ID, p.Name)
			if err == nil {
				a.opened.renamed(p.ID, id)
				a.common.changed(id)
			}
			return id, err
		}),
		"delete": with(func(p idsArgs) (any, error) {
			failures := []transferFailure{}
			for _, id := range p.IDs {
				if err := remove(id); err != nil {
					failures = append(failures, transferFailure{nameOf(id), friendly(err)})
				} else {
					a.opened.deleted(id)
				}
			}
			a.common.changed(p.IDs...)
			return failures, nil
		}),

		"open": with(func(p struct {
			ID        string
			Confirmed bool
			Choose    bool
		}) (any, error) {
			return a.open(p.ID, p.Confirmed, p.Choose)
		}),
		"show": with(func(p idArgs) (any, error) {
			if !isLocal(p.ID) {
				return nil, errNotFound
			}
			return nil, showFile(filepath.FromSlash(p.ID))
		}),
		"text": with(func(p idArgs) (any, error) { return a.text(p.ID) }),

		"conflicts": with(func(p transferRequest) (any, error) { return countConflicts(p) }),
		"transfer":  with(func(p transferRequest) (any, error) { return nil, a.startTransfer(p) }),
		"cancel": with(func(none) (any, error) {
			a.cancelTransfers()
			return nil, nil
		}),
		"pick": with(func(none) (any, error) {
			paths, err := a.pickFiles("Ajouter des fichiers")
			return toIDs(paths), err
		}),
		// Files that were dragged from the Windows Explorer.
		"dropped": with(func(p struct{ Paths []string }) (any, error) { return toIDs(p.Paths), nil }),

		"search.start": with(func(p struct{ Places []string }) (any, error) {
			return nil, a.startSearch(p.Places)
		}),
		"search.find": with(func(p struct {
			Query  string
			Hidden bool
		}) (any, error) {
			if s := a.currentSearch(); s != nil {
				return s.find(p.Query, p.Hidden), nil
			}
			return nil, errCancelled
		}),
		"search.stop": with(func(none) (any, error) {
			a.stopSearch()
			return nil, nil
		}),

		"usage": with(func(p struct{ Name string }) (any, error) { return getUsage(p.Name) }),
		"connection.rename": with(func(p struct{ From, To string }) (any, error) {
			return nil, a.renameConnection(p.From, p.To)
		}),
		"connection.delete": with(func(p struct{ Name string }) (any, error) {
			return nil, a.deleteConnection(p.Name)
		}),

		"setup.google": with(func(p connectRequest) (any, error) { return a.setup.connectGoogle(p) }),
		"setup.kdrive": with(func(p connectRequest) (any, error) { return a.setup.connectKdrive(p) }),
		"setup.kdriveChoose": with(func(p struct{ Address string }) (any, error) {
			return a.setup.chooseKdrive(p.Address)
		}),
		"setup.filen": with(func(p connectRequest) (any, error) { return a.setup.connectFilen(p) }),
		"setup.cancel": with(func(none) (any, error) {
			a.setup.cancel()
			return nil, nil
		}),
		"setup.vaultClouds": with(func(none) (any, error) {
			configs, err := remoteConfigs()
			return vaultClouds(configs), err
		}),
		"setup.vault": with(func(p struct {
			Cloud, Folder string
			Existing      bool
		}) (any, error) {
			return a.setup.startVault(p.Cloud, p.Folder, p.Existing)
		}),
		"setup.commonClouds": with(func(none) (any, error) { return commonChoices() }),
		"setup.common": with(func(p struct{ Cloud string }) (any, error) {
			return a.setup.startCommon(p.Cloud)
		}),
		"setup.create": with(func(p passwordArgs) (any, error) {
			return a.setup.create(p.Password, p.Password2)
		}),
		"setup.open": with(func(p passwordArgs) (any, error) {
			return a.setup.open(p.Password, p.Password2)
		}),
		"secret.copy": with(func(p struct{ Text string }) (any, error) { return nil, copySecret(p.Text) }),
		"secret.shown": with(func(p struct{ Shown bool }) (any, error) {
			a.hideFrom(p.Shown)
			return nil, nil
		}),

		"common.sync": with(func(none) (any, error) {
			a.common.request()
			return nil, nil
		}),
		"common.stop": with(func(none) (any, error) {
			a.common.stop()
			return nil, nil
		}),
		"common.status": with(func(none) (any, error) { return a.common.status() }),
		"common.remove": with(func(none) (any, error) { return nil, a.common.remove() }),

		"import.pick": with(func(none) (any, error) {
			paths, err := a.pickFiles("Choisir la configuration du téléphone")
			if err != nil || len(paths) == 0 {
				return nil, err
			}
			a.mutex.Lock()
			defer a.mutex.Unlock()
			a.importPath = paths[0]
			return filepath.Base(paths[0]), nil
		}),
		"import": with(func(p passwordArgs) (any, error) { return nil, a.importConfig(p.Password) }),
		"export": with(func(p passwordArgs) (any, error) { return a.exportConfig(p.Password) }),
		"guide":  with(func(none) (any, error) { return nil, openURL(guideURL) }),
	}
}

const guideURL = "https://github.com/oregonox/SharedCloud/blob/main/docs/WINDOWS.md"

func toIDs(paths []string) []string {
	ids := []string{}
	for _, path := range paths {
		if filepath.IsAbs(path) {
			ids = append(ids, filepath.ToSlash(filepath.Clean(path)))
		}
	}
	return ids
}
