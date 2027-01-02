// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rclone/rclone/fs/config"

	"rcbridge"
)

const (
	configName = "rclone.conf"

	maxTextSize   = 1 << 20
	maxImageSize  = 50 << 20
	maxConfigSize = 10 << 20
	thumbnailSize = 192
	photoSize     = 384
	coverSize     = 1080
	pictureSize   = 2560
)

// App is everything except the window. The interface only uses Call and the
// events, so there is no server that other programs could connect to.
type App struct {
	host Host
	dir  string
	// Whether the host has loaded the configuration by itself. It also decides
	// when the common folder is updated because Android limits what can be done
	// in the background.
	attached bool
	// Whether files of clouds have to be downloaded for opening them. Android
	// lets other apps access them directly.
	downloads bool
	// Whether the host can create pictures.
	pictures bool
	// Set if the configuration can't be read.
	broken string

	state   *state
	setup   *setup
	common  *common
	opened  *opened
	scanner *scanner
	pdf     *pdfEditor

	contents *contents
	backup   *backup
	offline  *offline
	thumbs   *thumbs
	google   *google
	shared   *shared
	trash    *trash
	media    *media
	dates    *dates

	// New photos that are being copied or were just copied. Nothing else may use
	// their names because two things could be adding photos at the same time.
	reserved reservedNames

	handlers map[string]func(json.RawMessage) (any, error)

	mutex     sync.Mutex
	search    *search
	importID  string
	cleaning  *cleanRun
	transfers []*transfer
	wake      chan struct{}
}

// NewApp prepares everything. There can only be one App because the configuration
// of rclone is global. The documents are nil if all folders have a path.
func NewApp(dir string, host Host, docs Documents) (*App, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	password, err := host.ConfigPassword()
	if err != nil {
		return nil, err
	}

	a := &App{
		host:     host,
		dir:      dir,
		attached: password != "",
		state:    loadState(filepath.Join(dir, "etat.json")),
		wake:     make(chan struct{}, 1),
	}
	d, _, err := a.device()
	if err != nil {
		return nil, err
	}
	a.downloads = d.Platform != platformAndroid
	a.pictures = d.Pictures
	documents = docs
	configChanged = host.ConfigChanged
	a.setup = &setup{app: a}
	a.common = newCommon(a)
	a.opened = newOpened(a)
	a.scanner = &scanner{app: a, dir: filepath.Join(dir, "scan")}
	a.pdf = newPDFEditor(a)
	a.contents = newContents(a)
	a.backup = newBackup(a)
	a.offline = newOffline(a)
	a.thumbs = newThumbs(a)
	a.google = newGoogle(a)
	a.shared = newShared(a)
	a.trash = &trash{app: a}
	a.media = &media{app: a}
	// Only if the app was closed by force.
	os.RemoveAll(filepath.Join(dir, editDir))
	a.dates = newDates(a)
	a.addHandlers()
	if a.attached {
		return a, nil
	}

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
func (a *App) Start() {
	go a.runTransfers()
	go a.trash.expire()
	if a.broken == "" {
		a.startReading()
	}
	if !a.attached && a.broken == "" {
		a.opened.load()
		go a.opened.loop()
		go a.common.loop()
	}
}

func (a *App) startReading() {
	a.contents.start()
	a.backup.worker.start()
	a.offline.worker.start()
	a.google.worker.start()
	a.shared.worker.start()
	time.AfterFunc(thumbDelay, a.thumbs.worker.start)
	a.arrange()
}

// Tell the host what has to be done while the app is closed.
func (a *App) arrange() {
	s := a.state.get()
	input, _ := json.Marshal(params{
		"photos":  s.Backup.Enabled,
		"files":   len(s.Offline) > 0 || s.Google.Active,
		"metered": s.Backup.Enabled && s.Backup.Mobile || len(s.Offline) > 0 && s.OfflineMobile,
	})
	// Not every system can do that.
	a.host.Call("background", string(input))
}

// RunBackground does what was arranged and returns whether nothing is missing
// anymore. This blocks for as long as it takes.
func (a *App) RunBackground() bool {
	if a.broken != "" {
		return true
	}
	photos := a.backup.worker.runNow()
	files := a.offline.worker.runNow()
	google := a.google.worker.runNow()
	// These can wait, so this is no reason for trying it again soon.
	a.shared.refresh()
	if a.thumbs.worker.isOld(thumbInterval) {
		a.thumbs.worker.runNow()
	}
	return photos && files && google
}

// StopBackground interrupts RunBackground.
func (a *App) StopBackground() {
	a.backup.worker.stop()
	a.offline.worker.stop()
	a.thumbs.worker.stop()
	a.google.worker.stop()
	a.shared.worker.stop()
}

// CancelBackground is for the user. It also prevents that this starts again
// immediately.
func (a *App) CancelBackground() {
	a.backup.cancel()
	a.offline.cancel()
	a.thumbs.cancel()
	a.google.cancel()
}

// Stop ends everything that Start has started. This is only needed if the whole
// program ends.
func (a *App) Stop() {
	a.mutex.Lock()
	for _, transfer := range a.transfers {
		transfer.cancel()
	}
	if a.search != nil {
		a.search.cancel()
	}
	a.mutex.Unlock()

	a.setup.cancel()
	a.contents.close()
	a.backup.worker.close()
	a.offline.worker.close()
	a.thumbs.worker.close()
	a.google.worker.close()
	a.shared.worker.close()
	syncs := !a.attached && a.broken == ""
	if syncs {
		a.common.close()
	}
	done := make(chan struct{})
	go func() {
		if syncs {
			<-a.common.ended
			a.opened.close()
		}
		a.contents.wait()
		a.backup.worker.wait()
		a.offline.worker.wait()
		a.thumbs.worker.wait()
		a.google.worker.wait()
		a.shared.worker.wait()
		close(done)
	}()
	// Everything continues the next time the app is opened.
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}

// Busy returns what would be interrupted by closing the app.
func (a *App) Busy() string {
	a.mutex.Lock()
	transfers := len(a.transfers)
	a.mutex.Unlock()

	switch {
	case transfers > 0:
		return "Une copie est en cours. Si vous quittez, elle s'arrête. Les fichiers déjà copiés sont conservés."
	case a.broken == "" && a.opened.hasChanges():
		return "Un fichier modifié n'est pas encore enregistré dans le cloud. Si vous quittez, il sera envoyé à la prochaine ouverture de MesDrives."
	case a.common.isRunning():
		return "Un dossier commun est en cours de copie. Si vous quittez, la copie reprendra à la prochaine ouverture de MesDrives."
	}
	return ""
}

// The configuration.

func (a *App) configPath() string {
	if a.attached {
		return config.GetConfigPath()
	}
	return filepath.Join(a.dir, configName)
}

func (a *App) keyPath() string { return filepath.Join(a.dir, "cle.bin") }

// Get the password of the configuration. Windows encrypts it for this account.
func (a *App) configPassword() (string, error) {
	if a.attached {
		return a.host.ConfigPassword()
	}

	data, err := os.ReadFile(a.keyPath())
	if err == nil {
		password, err := a.host.Unprotect(data)
		return string(password), err
	} else if !os.IsNotExist(err) {
		return "", err
	}

	if _, err := os.Stat(a.configPath()); err == nil {
		return "", errNotFound
	}
	password := randomText(passwordAlphabet, 64)
	if data, err = a.host.Protect([]byte(password)); err != nil {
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
	a.state.change(func(s *stateData) { s.Shared, s.Links = sharedState{}, nil })
	a.contents.reset()
	a.offline.reset()
	a.thumbs.clear()
	a.startReading()
	go a.opened.loop()
	go a.common.loop()
	return nil
}

func (a *App) importConfig(password string) error {
	a.mutex.Lock()
	id := a.importID
	a.mutex.Unlock()
	if id == "" {
		return errCancelled
	}
	// The file may not have a path.
	data, err := readLocal(id, maxConfigSize)
	if err != nil {
		return err
	}
	path := filepath.Join(a.dir, "import-"+randomID()+".conf")
	defer os.Remove(path)
	if err := writeFile(path, data); err != nil {
		return err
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
			return clearError("Ce fichier n'a pas pu être importé. Choisissez celui que MesDrives a exporté.")
		}
		configChanged()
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
	path := filepath.Join(a.dir, "export-"+randomID()+".conf")
	defer os.Remove(path)

	var rbErr rcbridge.RbError
	if !rcbridge.RbConfigExport(path, password, a.configPath(), own, &rbErr) {
		return false, rbErr.AsError()
	}
	return a.host.Save(path, "Enregistrer la configuration", "mesdrives.conf")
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
	// Whether the start page shows what is in it.
	Open bool `json:"open,omitempty"`
}

type home struct {
	Broken string          `json:"broken,omitempty"`
	Device json.RawMessage `json:"device"`
	Prefs  map[string]any  `json:"prefs"`
	// All common folders.
	Commons []commonStatus `json:"commons"`
	Places  []place        `json:"places"`
	// Folders whose contents are shown decrypted elsewhere.
	Hidden []string `json:"hidden"`
	// The details are loaded later.
	Favorites []Item `json:"favorites"`
	// The folders whose documents can be searched.
	Contents []string `json:"contents"`
	// What is kept on the device.
	Offline []favorite    `json:"offline"`
	Backup  *backupStatus `json:"backup"`
	Google  *googleStatus `json:"google"`
	// Whether small pictures are kept on the device.
	Thumbs bool `json:"thumbs"`
}

func (a *App) home() (*home, error) {
	d, data, err := a.device()
	if err != nil {
		return nil, err
	}
	h := &home{
		Broken:  a.broken,
		Device:  data,
		Prefs:   a.state.get().Prefs,
		Commons: []commonStatus{},
		Places:  append([]place{}, d.Places...),
		Hidden:  []string{},

		Favorites: []Item{},
		Contents:  append([]string{}, a.contents.folders()...),
		Offline:   append([]favorite{}, a.state.get().Offline...),
		Backup:    a.backup.getStatus(),
		Google:    a.google.getStatus(),
		Thumbs:    a.thumbs.isOn() && a.broken == "",
	}
	if a.broken != "" {
		return h, nil
	}

	configs, err := remoteConfigs()
	if err != nil {
		return nil, err
	}
	if h.Commons, err = a.common.status(); err != nil {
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
		clouds = append(clouds, place{
			ID: remote + ":", Name: remote, Kind: kind, Type: config["type"], Wrapped: config["remote"]})
	}
	sort.Slice(clouds, func(i, j int) bool {
		return strings.ToLower(clouds[i].Name) < strings.ToLower(clouds[j].Name)
	})
	h.Places = append(h.Places, clouds...)
	h.Favorites = visibleFavorites(a.state.get().Favorites, h)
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
	a.search = newSearch(places, h.Hidden, false, func() { a.emit("search", nil) })
	return nil
}

func (a *App) stopSearch() {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if a.search != nil {
		a.search.cancel()
		a.search = nil
	}
	a.contents.clearCache()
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
	rename := func() error {
		configs, err := remoteConfigs()
		if err != nil {
			return err
		}
		if _, ok := configs[from]; !ok {
			return errNotFound
		} else if a.host.IsUploading(from) {
			return errUploading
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
		if err := a.common.cloudRenamed(from, to); err != nil {
			return err
		}
		a.opened.renamed(from+":", to+":")
		a.moved(from+":", to+":")
		a.shared.cloudRenamed(configs, from, to)
		return nil
	}
	_, err := sharedPaused(a.shared, func() (any, error) { return nil, a.common.paused(rename) })
	return err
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
		} else if a.host.IsUploading(remote) {
			return errUploading
		}
		// Copies of the common folders are useless without their cloud. The
		// original is kept because it is the only one with the passwords.
		for _, group := range commonGroups(configs) {
			if member := group.member(remote); member != nil && !member.main {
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
		a.disconnected(remote)
		a.shared.cloudRemoved(remote)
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
	if request.Move {
		if err := a.checkNotPlace(request.Sources...); err != nil {
			return err
		}
	}
	transfer := newTransfer(request)
	transfer.onRenamed = a.opened.renamed
	transfer.onMoved = a.moved
	transfer.isUploading = a.host.IsUploading

	a.host.Working("transfer", true)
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
			a.changed(changed...)
			a.host.Working("transfer", false)
		}
	}
}

// CancelTransfers cancels the current transfer and the ones that are waiting.
func (a *App) CancelTransfers() {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	for _, transfer := range a.transfers {
		transfer.cancel()
	}
}

// Deleting or moving a whole place would be a disaster, also as a part of
// something else.
func (a *App) checkNotPlace(ids ...string) error {
	d, _, err := a.device()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if isRoot(id) {
			return errName
		}
		for _, p := range d.Places {
			if sameID(p.ID, id) || isInside(p.ID, id) {
				return errPlace
			}
		}
	}
	return nil
}

// Opening files.

func (a *App) open(id string, confirmed bool, chooseApp bool) (any, error) {
	if isRoot(id) {
		return nil, errName
	}
	if !a.downloads {
		path := ""
		if isLocal(id) && !isDocument(id) {
			path = id
		}
		return params{"offline": a.NeedsCopy(id)}, a.host.Open(id, path, chooseApp)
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
	return params{"readOnly": !editable, "offline": !editable && a.NeedsCopy(id)}, a.host.Open(id, path, chooseApp)
}

// Download saves a file of a cloud to a new local file.
func (a *App) Download(id string, path string) error {
	transfer := rcbridge.RbNewTransfer()
	defer transfer.Cancel()

	var err error
	if a.offline.isUsable(id) {
		err = a.offline.save(id, path)
	} else {
		err = transfer.DownloadFile(id, path)
	}
	if err != nil {
		os.Remove(path)
		return errors.New(friendly(err))
	}
	return nil
}

func (a *App) text(id string) (any, error) {
	var data []byte
	var err error
	if isLocal(id) {
		data, err = readLocal(id, maxTextSize)
	} else {
		data, err = a.readCloud(context.Background(), id, maxTextSize)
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

// The files of the interface and pictures. Everything else could run in the
// window.

var uiTypes = map[string]string{
	"css": "text/css; charset=utf-8", "html": "text/html; charset=utf-8",
	"js": "text/javascript; charset=utf-8",
}

// Resource is something that the window has requested.
type Resource struct {
	Type string
	Data []byte
}

// Load returns what the window needs for showing the interface. The ID is only
// used for pictures.
func (a *App) Load(path string, id string) (*Resource, error) {
	return a.LoadPicture(path, id, 0, 0)
}

// LoadPicture does the same for something in a list. The size and the date of the
// file are needed for finding the picture on the device.
func (a *App) LoadPicture(path string, id string, size int64, modified int64) (*Resource, error) {
	return a.load(context.Background(), path, id, Item{Size: size, Modified: modified})
}

func (a *App) load(ctx context.Context, path string, id string, item Item) (*Resource, error) {
	switch path {
	case "/image":
		return a.image(ctx, id)
	case "/thumbnail":
		if !a.pictures {
			return nil, errNotFound
		}
		return a.listPicture(ctx, id, thumbnailSize, item)
	case "/photo":
		return a.listPicture(ctx, id, photoSize, item)
	case "/cover":
		return a.listPicture(ctx, id, coverSize, item)
	case "/scan":
		return a.scanner.picture(id)
	case "/pdf":
		return a.pdf.picture(id)
	case "/":
		path = "/index.html"
	}

	name := strings.TrimPrefix(path, "/")
	kind := uiTypes[extension(name)]
	if kind == "" {
		return nil, errNotFound
	}
	data, err := fs.ReadFile(openUI(), name)
	return &Resource{kind, data}, err
}

func (a *App) image(ctx context.Context, id string) (*Resource, error) {
	kind := imageTypes[extension(nameOf(id))]
	if a.broken != "" {
		return nil, errNotFound
	}
	// Large photos need less memory that way and it works with more types, but
	// animations would be lost.
	if kind != imageTypes["gif"] {
		if picture, err := a.picture(id, pictureSize); err == nil || kind == "" {
			return picture, err
		}
	}

	data, err := a.readImage(ctx, id)
	return &Resource{kind, data}, err
}

func (a *App) readImage(ctx context.Context, id string) ([]byte, error) {
	if isLocal(id) {
		return readLocal(id, maxImageSize)
	}
	return a.readCloud(ctx, id, maxImageSize)
}

func (a *App) readCloud(ctx context.Context, id string, limit int64) ([]byte, error) {
	if a.offline.isUsable(id) {
		return a.offline.read(id, limit)
	}
	return rcbridge.RbDocRead(ctx, id, limit)
}

func (a *App) picture(id string, size int) (*Resource, error) {
	if !a.pictures || a.broken != "" {
		return nil, errNotFound
	}
	if !isLocal(id) && a.offline.isUsable(id) {
		path, err := a.offline.temporary(id)
		if err != nil {
			return nil, err
		}
		defer os.Remove(path)
		id = filepath.ToSlash(path)
	}
	data, err := a.host.Picture(id, size)
	if err == nil && len(data) == 0 {
		err = errNotFound
	}
	return pictureResource(data), err
}

func pictureResource(data []byte) *Resource { return &Resource{http.DetectContentType(data), data} }

// ServeHTTP does the same as Load for windows that use HTTP internally.
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == mediaPath {
		a.serveMedia(w, r)
		return
	}
	query := r.URL.Query()
	size, _ := strconv.ParseInt(query.Get("size"), 10, 64)
	modified, _ := strconv.ParseInt(query.Get("v"), 10, 64)
	resource, err := a.load(r.Context(), r.URL.Path, query.Get("id"), Item{Size: size, Modified: modified})
	if err != nil {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", resource.Type)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", fmt.Sprint(len(resource.Data)))
	w.Write(resource.Data)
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
	if name, isHost := strings.CutPrefix(method, "device."); isHost {
		handler, ok = func(input json.RawMessage) (any, error) {
			output, err := a.host.Call(name, string(input))
			if err != nil || output == "" {
				return nil, err
			}
			return json.RawMessage(output), nil
		}, true
	}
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
		"favorites": with(func(p struct{ Forget bool }) (any, error) { return a.listFavorites(p.Forget) }),
		"favorites.set": with(func(p struct {
			Items []favorite
			Add   bool
		}) (any, error) {
			return a.setFavorites(p.Items, p.Add)
		}),
		"scan":        with(func(none) (any, error) { return a.scanner.load() }),
		"scan.start":  with(func(p idArgs) (any, error) { return a.scanner.start(p.ID) }),
		"scan.photo":  with(func(p idArgs) (any, error) { return a.scanner.photo(p.ID) }),
		"scan.change": with(func(p scanChange) (any, error) { return a.scanner.change(p) }),
		"scan.remove": with(func(p idArgs) (any, error) { return a.scanner.remove(p.ID) }),
		"scan.save":   with(func(p struct{ Name string }) (any, error) { return a.scanner.save(p.Name) }),
		"scan.export": with(func(p struct{ Name string }) (any, error) { return a.scanner.export(p.Name) }),
		"scan.cancel": with(func(none) (any, error) { return nil, a.scanner.clear() }),
		"pdf.open":    with(func(p idsArgs) (any, error) { return a.pdf.load(p.IDs) }),
		"pdf.add":     with(func(p idArgs) (any, error) { return a.pdf.add(p.ID) }),
		"pdf.addScan": with(func(p idArgs) (any, error) { return a.pdf.addScan(p.ID) }),
		"pdf.save":    with(func(p pdfSave) (any, error) { return a.pdf.save(p) }),
		"pdf.unlock":  with(func(p struct{ ID, Password string }) (any, error) { return a.pdf.unlock(p.ID, p.Password) }),
		"pdf.image":   with(func(p idArgs) (any, error) { return a.pdf.addImage(p.ID) }),
		"pdf.text": with(func(p struct{ Text string }) (any, error) {
			outline, err := newOutline(p.Text)
			if err != nil {
				return nil, err
			}
			return params{"path": outline.svg(), "width": outline.width, "height": outline.height}, nil
		}),
		"pdf.search": with(func(p struct{ ID, Query string }) (any, error) { return a.pdf.search(p.ID, p.Query) }),
		"pdf.close":  with(func(p idArgs) (any, error) { return nil, a.pdf.close(p.ID) }),
		"created":    with(func(p idArgs) (any, error) { return listCreated(p.ID) }),
		"mkdir": with(func(p nameArgs) (any, error) {
			if err := checkNewName(p.ID, p.Name, ""); err != nil {
				return nil, err
			}
			item, err := createDir(p.ID, p.Name)
			if err == nil {
				a.changed(p.ID)
			}
			return item, err
		}),
		"rename": with(func(p nameArgs) (any, error) {
			if err := a.checkNotPlace(p.ID); err != nil {
				return nil, err
			}
			if err := checkNewName(parentID(p.ID), p.Name, p.ID); err != nil {
				return nil, err
			}
			id, err := rename(p.ID, p.Name)
			if err == nil {
				a.opened.renamed(p.ID, id)
				a.moved(p.ID, id)
				a.changed(id)
			}
			return id, err
		}),
		"delete": with(func(p struct {
			IDs     []string
			Forever bool
		}) (any, error) {
			return a.delete(p.IDs, p.Forever), nil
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
			input, _ := json.Marshal(params{"path": filepath.FromSlash(p.ID)})
			_, err := a.host.Call("show", string(input))
			return nil, err
		}),
		"text":       with(func(p idArgs) (any, error) { return a.text(p.ID) }),
		"photo.edit": with(a.editPhoto),

		"conflicts": with(func(p transferRequest) (any, error) { return countConflicts(p) }),
		"transfer":  with(func(p transferRequest) (any, error) { return nil, a.startTransfer(p) }),
		"cancel": with(func(none) (any, error) {
			a.CancelTransfers()
			return nil, nil
		}),
		"pick": with(func(none) (any, error) {
			return a.pick("Ajouter des fichiers", true)
		}),
		// Files that were dragged from the Windows Explorer.
		"dropped": with(func(p struct{ Paths []string }) (any, error) { return ToIDs(p.Paths), nil }),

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
		"search.photos": with(func(p struct {
			Types  []string
			Hidden bool
		}) (any, error) {
			if s := a.currentSearch(); s != nil {
				result := s.findTypes(p.Types, p.Hidden)
				a.dates.fill(result.Items)
				return result, nil
			}
			return nil, errCancelled
		}),
		"photos.dates": with(func(p struct{ Items []Item }) (any, error) { return a.dates.read(p.Items), nil }),
		"photos.dated": with(func(none) (any, error) {
			a.dates.store()
			return nil, nil
		}),
		"photos.free": with(func(p struct{ Photos []freeRequest }) (any, error) { return a.freePhotos(p.Photos), nil }),
		"albums": with(func(none) (any, error) {
			a.shared.refresh()
			return a.albums(), nil
		}),
		"albums.create": with(func(p struct {
			Name  string
			Items []albumPhoto
		}) (any, error) {
			return a.createAlbum(p.Name, p.Items)
		}),
		"albums.rename": with(func(p nameArgs) (any, error) { return a.renameAlbum(p.ID, p.Name) }),
		"albums.delete": with(func(p idArgs) (any, error) { return a.deleteAlbum(p.ID) }),
		"albums.change": with(func(p struct {
			ID     string
			Add    []albumPhoto
			Remove []string
		}) (any, error) {
			return a.updateAlbum(p.ID, p.Add, p.Remove)
		}),
		"clean.start": with(func(p struct{ Places []string }) (any, error) { return nil, a.startCleaning(p.Places) }),
		"clean":       with(func(none) (any, error) { return a.cleaningStatus() }),
		"clean.stop": with(func(none) (any, error) {
			a.stopCleaning()
			return nil, nil
		}),
		"trash":         with(func(none) (any, error) { return a.trash.list(), nil }),
		"trash.restore": with(func(p struct{ Keys []string }) (any, error) { return a.trash.restore(p.Keys), nil }),
		"trash.delete":  with(func(p struct{ Keys []string }) (any, error) { return a.trash.remove(p.Keys), nil }),

		"search.stop": with(func(none) (any, error) {
			a.stopSearch()
			return nil, nil
		}),

		"contents": with(func(none) (any, error) { return a.contents.getStatus() }),
		"contents.set": with(func(p struct {
			ID  string
			Add bool
		}) (any, error) {
			return a.contents.set(p.ID, p.Add)
		}),
		"contents.find": with(func(p struct {
			Query  string
			Places []string
			Hidden bool
		}) (any, error) {
			return a.contents.search(p.Query, p.Places, p.Hidden)
		}),

		"backup":     with(func(none) (any, error) { return a.backup.getStatus(), nil }),
		"backup.set": with(func(p backupRequest) (any, error) { return a.backup.set(p) }),
		"backup.run": with(func(none) (any, error) {
			a.backup.request()
			return nil, nil
		}),
		"backup.stop": with(func(none) (any, error) {
			a.backup.cancel()
			return nil, nil
		}),
		"offline": with(func(none) (any, error) { return a.offline.getStatus() }),
		"offline.set": with(func(p struct {
			Items []favorite
			Add   bool
		}) (any, error) {
			return a.offline.set(p.Items, p.Add)
		}),
		"offline.mobile": with(func(p struct{ Enabled bool }) (any, error) { return a.offline.setMobile(p.Enabled) }),
		"offline.list":   with(func(p idArgs) (any, error) { return a.offline.list(p.ID) }),
		"offline.run": with(func(none) (any, error) {
			a.offline.request()
			return nil, nil
		}),
		"offline.stop": with(func(none) (any, error) {
			a.offline.cancel()
			return nil, nil
		}),
		"google.open": with(func(none) (any, error) { return nil, a.host.OpenURL(takeoutURL) }),
		"google.look": with(func(p struct{ Source string }) (any, error) { return a.google.look(p.Source) }),
		"google.start": with(func(p struct {
			Source, Target string
			Albums         bool
		}) (any, error) {
			return a.google.start(p.Source, p.Target, p.Albums)
		}),
		"google.run": with(func(none) (any, error) {
			a.google.request()
			return nil, nil
		}),
		"google.stop": with(func(none) (any, error) {
			a.google.cancel()
			return nil, nil
		}),
		"google.end": with(func(none) (any, error) { return a.google.end(), nil }),
		"thumbs":     with(func(none) (any, error) { return a.thumbs.getStatus(), nil }),
		"thumbs.set": with(func(p thumbsState) (any, error) { return a.thumbs.set(p) }),
		"thumbs.run": with(func(none) (any, error) {
			a.thumbs.request()
			return nil, nil
		}),
		"thumbs.stop": with(func(none) (any, error) {
			a.thumbs.cancel()
			return nil, nil
		}),
		"thumbs.clear": with(func(none) (any, error) { return a.thumbs.empty(), nil }),
		// The user has opened the app again.
		"resumed": with(func(none) (any, error) {
			a.contents.check()
			go a.trash.expire()
			a.backup.worker.request()
			a.shared.refresh()
			if a.offline.worker.isOld(offlineFreshTime) {
				a.offline.worker.request()
			}
			if a.thumbs.worker.isOld(thumbInterval) {
				a.thumbs.worker.request()
			}
			return nil, nil
		}),
		"shared":     with(func(none) (any, error) { return a.shared.status() }),
		"shared.run": with(func(none) (any, error) { return a.shared.now() }),

		"links":       with(func(none) (any, error) { return a.links() }),
		"link":        with(func(p idArgs) (any, error) { return a.link(p.ID) }),
		"link.create": with(func(p favorite) (any, error) { return a.createLink(p.ID, p.Dir) }),
		"link.remove": with(func(p idArgs) (any, error) { return nil, a.removeLink(p.ID) }),

		"received.text": with(func(p struct{ Name, Text string }) (any, error) { return a.receiveText(p.Name, p.Text) }),

		"usage":       with(func(p struct{ Name string }) (any, error) { return getUsage(p.Name) }),
		"vault.check": with(a.checkKeys),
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
		"setup.commonClouds": with(func(none) (any, error) { return a.setup.commonChoices() }),
		"setup.common": with(func(p struct {
			groupSettings
			Fresh bool
		}) (any, error) {
			return a.setup.startCommon(p.groupSettings, p.Fresh)
		}),
		"setup.create": with(func(p passwordArgs) (any, error) {
			return a.setup.create(p.Password, p.Password2)
		}),
		"setup.open": with(func(p passwordArgs) (any, error) {
			return a.setup.open(p.Password, p.Password2)
		}),
		"secret.copy": with(func(p struct{ Text string }) (any, error) { return nil, a.host.CopySecret(p.Text) }),
		"secret.shown": with(func(p struct{ Shown bool }) (any, error) {
			a.host.HideFromScreenshots(p.Shown)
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
		"common.remove": with(func(p struct{ ID string }) (any, error) {
			return sharedPaused(a.shared, func() (any, error) { return nil, a.common.remove(p.ID) })
		}),
		"common.delete": with(func(p struct{ ID string }) (any, error) {
			return sharedPaused(a.shared, func() (any, error) { return a.common.deleteEverywhere(p.ID) })
		}),
		"common.clouds": with(func(p struct {
			ID           string
			Clouds       []string
			Later, Purge bool
		}) (any, error) {
			return sharedPaused(a.shared, func() (any, error) { return nil, a.common.setClouds(p.ID, p.Clouds, p.Later, p.Purge) })
		}),

		"import.pick": with(func(none) (any, error) {
			ids, err := a.pick("Choisir la configuration exportée", false)
			if err != nil || len(ids) == 0 {
				return nil, err
			}
			a.mutex.Lock()
			defer a.mutex.Unlock()
			a.importID = ids[0]
			return nameOf(ids[0]), nil
		}),
		"import": with(func(p passwordArgs) (any, error) { return nil, a.importConfig(p.Password) }),
		"export": with(func(p passwordArgs) (any, error) { return a.exportConfig(p.Password) }),
		"guide":  with(func(none) (any, error) { return nil, a.host.OpenURL(a.guideURL()) }),
	}
}

func (a *App) guideURL() string {
	const docs = "https://github.com/oregonox/SharedCloud/blob/main/docs/"
	if a.downloads {
		return docs + "WINDOWS.md"
	}
	return docs + "GUIDE.md"
}

// ToIDs turns paths into the IDs that everything here uses.
func ToIDs(paths []string) []string {
	ids := []string{}
	for _, path := range paths {
		if filepath.IsAbs(path) {
			ids = append(ids, filepath.ToSlash(filepath.Clean(path)))
		}
	}
	return ids
}
