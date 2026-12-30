// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rcbridge"
)

// A folder whose contents are kept in all connected clouds. The
// apps for Android and Windows can use the same folder.
//
// Every cloud has a remote for it: crypt remotes with the same passwords or, for
// clouds that already encrypt everything themselves, an alias.

const (
	commonFolder = "MesDrives"
	commonFiles  = "Fichiers"
	commonTrash  = "Corbeille"

	trashDays          = 30
	commonCheckMinutes = 60
	commonRetryMinutes = 5
)

// These only give access to other remotes or don't store anything permanently.
var ignoredTypes = map[string]bool{
	"alias": true, "archive": true, "cache": true, "chunker": true, "combine": true,
	"compress": true, "crypt": true, "hasher": true, "http": true, "local": true, "memory": true,
	"tardigrade": true, "union": true,
}

type commonMember struct {
	remote string
	cloud  string
	// The user works in this one. All others are copies of it.
	main bool
}

func (m commonMember) files() string { return m.remote + ":" + commonFiles }
func (m commonMember) trash() string { return m.remote + ":" + commonTrash }

// Clouds that already encrypt everything before sending it.
var selfEncryptedTypes = map[string]bool{typeFilen: true}

func encryptsItself(config remoteConfig) bool {
	return selfEncryptedTypes[config["type"]]
}

func isCommonMember(config remoteConfig) bool {
	_, ok := config[optCommon]
	return ok
}

func commonMembers(configs map[string]remoteConfig) []commonMember {
	var members []commonMember
	for remote, config := range configs {
		if isCommonMember(config) {
			members = append(members, commonMember{
				remote: remote,
				cloud:  remoteOf(config["remote"]),
				main:   config[optCommon] == commonMain,
			})
		}
	}
	sort.Slice(members, func(i, j int) bool {
		return strings.ToLower(members[i].cloud) < strings.ToLower(members[j].cloud)
	})
	return members
}

func mainMember(members []commonMember) *commonMember {
	for i := range members {
		if members[i].main {
			return &members[i]
		}
	}
	return nil
}

// All accounts that can contain the folder.
func commonClouds(configs map[string]remoteConfig) []string {
	clouds := []string{}
	for remote, config := range configs {
		if config["type"] != "" && !ignoredTypes[config["type"]] && !isCommonMember(config) &&
			!strings.Contains(remote, testSuffix) {
			clouds = append(clouds, remote)
		}
	}
	// The first one is suggested for the original.
	sort.Slice(clouds, func(i, j int) bool {
		a, b := configs[clouds[i]]["type"] == typeKdrive, configs[clouds[j]]["type"] == typeKdrive
		if a != b {
			return a
		}
		return strings.ToLower(clouds[i]) < strings.ToLower(clouds[j])
	})
	return clouds
}

// Whether a cloud contains files of a common folder, for example from another device.
func hasCommonFiles(cloud string, encrypted bool) (bool, error) {
	names, err := listNames(cloud + ":" + commonFolder)
	if isNotFound(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if !encrypted {
		return len(names) > 0, nil
	}
	for _, name := range names {
		if name == commonFiles {
			return true, nil
		}
	}
	return false, nil
}

// The passwords are plain text and are obscured by rclone.
func createMember(configs map[string]remoteConfig, cloud string, main bool, password string, password2 string) (commonMember, error) {
	member := commonMember{uniqueRemoteName("Commun-"+cloud, configs), cloud, main}
	target := cloud + ":" + commonFolder
	kind := typeVault
	options := cryptOptions(target, password, password2)

	if encryptsItself(configs[cloud]) {
		// The passwords are needed for clouds that are connected later.
		kind = "alias"
		obscured, err := obscure(password)
		if err != nil {
			return member, err
		}
		obscured2, err := obscure(password2)
		if err != nil {
			return member, err
		}
		options = remoteConfig{
			"remote":           target,
			optCommonPassword:  obscured,
			optCommonPassword2: obscured2,
		}
	}

	options[optCommon] = commonMain
	if !main {
		options[optCommon] = commonCopy
		// Changes in the copies would be lost, so other apps don't see them.
		options[optHardBlocked] = "true"
	}
	return member, createRemote(member.remote, kind, options)
}

// Add a cloud that was connected after the folder was created.
func addCopy(cloud string) (commonMember, error) {
	configs, err := remoteConfigs()
	if err != nil {
		return commonMember{}, err
	}
	members := commonMembers(configs)
	if len(members) == 0 {
		return commonMember{}, errCancelled
	}

	existing := configs[members[0].remote]
	obscured, obscured2 := existing["password"], existing["password2"]
	if value, ok := existing[optCommonPassword]; ok {
		obscured, obscured2 = value, existing[optCommonPassword2]
	}
	password, err := reveal(obscured)
	if err != nil {
		return commonMember{}, err
	}
	password2, err := reveal(obscured2)
	if err != nil {
		return commonMember{}, err
	}

	names, err := listNames(cloud + ":" + commonFolder)
	if err != nil && !isNotFound(err) {
		return commonMember{}, err
	}
	member, err := createMember(configs, cloud, false, password, password2)
	if err != nil {
		return member, err
	}

	// Never mix files that were encrypted with different passwords. rclone skips
	// the names that it can't decrypt.
	if len(names) > 0 {
		readable, err := listNames(member.remote + ":")
		if err == nil && len(readable) == 0 {
			err = errOtherPasswords
		}
		if err != nil {
			deleteRemote(member.remote)
			return member, err
		}
	}
	return member, nil
}

const errOtherPasswords = clearError("Le dossier « MesDrives » de ce cloud contient déjà des fichiers qui ne s'ouvrent pas avec vos mots de passe. Renommez-le sur le site du cloud, puis réessayez.")

type commonCloud struct {
	Name string `json:"name"`
	Main bool   `json:"main"`
	// When the copy was last known to be complete or 0.
	LastSuccess int64  `json:"lastSuccess"`
	Error       string `json:"error,omitempty"`
}

type commonStatus struct {
	Active bool   `json:"active"`
	Files  string `json:"files,omitempty"`
	// The original is in a cloud that isn't connected anymore.
	Lost string `json:"lost,omitempty"`
	// "network" or "wifi" if that's missing.
	Waiting string `json:"waiting,omitempty"`
	// The cloud that is currently being updated.
	Running string        `json:"running,omitempty"`
	Bytes   int64         `json:"bytes"`
	Dirty   bool          `json:"dirty"`
	Clouds  []commonCloud `json:"clouds"`
}

// Keeps the copies up to date. The copies are only ever written to, so this can
// be interrupted at any time and simply continues when running it again.
type common struct {
	app   *App
	wake  chan struct{}
	ended chan struct{}

	// Held while updating and while changing accounts.
	work sync.Mutex

	mutex     sync.Mutex
	running   string
	waiting   string
	transfer  *rcbridge.RbTransfer
	closed    bool
	cancelled atomic.Bool
}

func newCommon(app *App) *common {
	return &common{app: app, wake: make(chan struct{}, 1), ended: make(chan struct{})}
}

func (c *common) loop() {
	defer close(c.ended)
	timer := time.NewTimer(0)
	defer timer.Stop()

	for {
		select {
		case <-c.wake:
		case <-timer.C:
			// Other devices can change files too, so check from time to time.
			c.app.state.change(func(s *stateData) { s.Common.Dirty = true })
		}
		if c.isClosed() {
			return
		}

		done := c.run()
		if c.isClosed() {
			return
		}
		wait := commonCheckMinutes * time.Minute
		if !done {
			wait = commonRetryMinutes * time.Minute
		}
		timer.Reset(wait)
	}
}

func (c *common) isClosed() bool {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.closed
}

// Update the copies as soon as possible or the next time the app is opened.
func (c *common) request() {
	c.app.state.change(func(s *stateData) { s.Common.Dirty = true })
	if c.app.attached {
		if configs, err := remoteConfigs(); err == nil && mainMember(commonMembers(configs)) != nil {
			c.app.host.SyncWanted()
		}
	} else {
		select {
		case c.wake <- struct{}{}:
		default:
		}
	}
	c.publish()
}

// SyncCommon updates the copies of the common folder and returns whether
// everything is up to date now. This blocks for as long as it takes. If the
// host knows that it can't work, it passes the reason: "network" or "wifi".
func (a *App) SyncCommon(missing string) bool {
	c := a.common
	if !c.work.TryLock() {
		// The host tries again later.
		return false
	}
	defer c.work.Unlock()

	c.mutex.Lock()
	c.waiting = missing
	c.mutex.Unlock()
	if missing != "" {
		c.publish()
		return false
	}
	return c.runLocked() && !a.state.get().Common.Dirty
}

// StopCommon interrupts SyncCommon.
func (a *App) StopCommon() {
	a.common.stop()
}

// CheckCommon has to be called from time to time if the host has loaded the
// configuration by itself, like when the user opens the app.
func (a *App) CheckCommon() {
	configs, err := remoteConfigs()
	if err != nil {
		return
	}
	members := commonMembers(configs)
	if mainMember(members) == nil {
		return
	}

	state := a.state.get().Common
	known := map[string]bool{}
	for _, member := range members {
		known[member.cloud] = true
	}
	for _, cloud := range commonClouds(configs) {
		if !known[cloud] && state.Errors[cloud] == "" {
			a.common.request()
			return
		}
	}

	// Other devices can change files too.
	interval := commonCheckMinutes * time.Minute
	if state.Dirty {
		interval = commonRetryMinutes * time.Minute
	}
	if age := time.Since(time.UnixMilli(state.LastRun)); age < 0 || age > interval {
		a.common.request()
	}
}

// CommonProgress returns the cloud that is currently being updated, if any.
func (a *App) CommonProgress() string {
	a.common.mutex.Lock()
	defer a.common.mutex.Unlock()
	return a.common.running
}

// CommonTimes returns when the copies were complete as JSON.
func (a *App) CommonTimes() string {
	data, _ := json.Marshal(a.state.get().Common.Success)
	return string(data)
}

// SetCommonTimes is for hosts that also have another way for updating the
// copies. Otherwise, files that were deleted would be restored from a copy that
// seems to be new. A copy that is missing here is merged again.
func (a *App) SetCommonTimes(data string) error {
	times := map[string]int64{}
	if err := json.Unmarshal([]byte(data), &times); err != nil {
		return err
	}
	a.state.change(func(s *stateData) {
		s.Common.Success = times
		s.Common.LastRun = 0
	})
	return nil
}

// Update the copies if something in the folder was changed.
func (c *common) changed(ids ...string) {
	configs, err := remoteConfigs()
	if err != nil {
		return
	}
	main := mainMember(commonMembers(configs))
	if main == nil {
		return
	}
	for _, id := range ids {
		if !isLocal(id) && remoteOf(id) == main.remote {
			c.request()
			return
		}
	}
}

func (c *common) stop() {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.cancelled.Store(true)
	if c.transfer != nil {
		c.transfer.Cancel()
	}
}

// Do something with the accounts while nothing is being copied.
func (c *common) paused(block func() error) error {
	c.stop()
	c.work.Lock()
	defer c.work.Unlock()
	return block()
}

func (c *common) close() {
	c.mutex.Lock()
	c.closed = true
	c.mutex.Unlock()
	c.stop()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *common) isRunning() bool {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.running != ""
}

func (c *common) setRunning(cloud string) {
	c.mutex.Lock()
	c.running = cloud
	c.mutex.Unlock()
	c.publish()
}

func (c *common) publish() {
	if status, err := c.status(); err == nil {
		c.app.emit("common", status)
	}
}

func (c *common) status() (*commonStatus, error) {
	configs, err := remoteConfigs()
	if err != nil {
		return nil, err
	}
	status := &commonStatus{Clouds: []commonCloud{}}
	members := commonMembers(configs)
	if len(members) == 0 {
		return status, nil
	}
	status.Active = true
	main := mainMember(members)
	if main == nil {
		status.Lost = "?"
	} else if _, ok := configs[main.cloud]; !ok {
		status.Lost = main.cloud
	} else {
		status.Files = main.files()
	}

	state := c.app.state.get().Common
	status.Dirty = state.Dirty
	for _, cloud := range commonClouds(configs) {
		status.Clouds = append(status.Clouds, commonCloud{
			Name:        cloud,
			Main:        main != nil && main.cloud == cloud,
			LastSuccess: state.Success[cloud],
			Error:       state.Errors[cloud],
		})
	}
	sort.SliceStable(status.Clouds, func(i, j int) bool {
		return status.Clouds[i].Main && !status.Clouds[j].Main
	})

	c.mutex.Lock()
	defer c.mutex.Unlock()
	status.Running = c.running
	status.Waiting = c.waiting
	if c.transfer != nil {
		status.Bytes = c.transfer.Bytes()
	}
	return status, nil
}

func (c *common) setError(cloud string, err error) {
	c.app.state.change(func(s *stateData) {
		if err == nil {
			delete(s.Common.Errors, cloud)
		} else {
			s.Common.Errors[cloud] = friendly(err)
		}
	})
}

func (c *common) clearError(cloud string) {
	c.setError(cloud, nil)
}

// Forget what is known about an account that had the same name.
func (c *common) resetCloud(cloud string) {
	c.app.state.change(func(s *stateData) {
		delete(s.Common.Errors, cloud)
		delete(s.Common.Success, cloud)
	})
}

// Returns whether everything is up to date.
func (c *common) run() bool {
	c.work.Lock()
	defer c.work.Unlock()
	return c.runLocked()
}

func (c *common) runLocked() bool {
	c.cancelled.Store(false)
	// Changes that are made from now on set this again.
	c.app.state.change(func(s *stateData) {
		s.Common.Dirty = false
		s.Common.LastRun = time.Now().UnixMilli()
	})

	done := c.updateAll()
	if !done {
		c.app.state.change(func(s *stateData) { s.Common.Dirty = true })
	}
	c.setRunning("")
	return done
}

func (c *common) updateAll() bool {
	configs, err := remoteConfigs()
	if err != nil {
		return false
	}
	members := commonMembers(configs)
	if len(members) == 0 {
		return true
	}
	main := mainMember(members)
	if main == nil {
		return true
	}
	if _, ok := configs[main.cloud]; !ok {
		// A copy never becomes the original by itself. Other devices would still
		// use the old one, and all of them would overwrite the changes of the
		// others.
		return true
	}
	if c.app.host.IsUploading(main.remote) {
		// The copies would get an old version.
		return false
	}

	c.setRunning(main.cloud)
	if _, err := listNames(main.files()); err != nil {
		c.setError(main.cloud, err)
		return false
	}
	c.clearError(main.cloud)

	// A cloud that does not work must not prevent the other ones from being
	// updated.
	success := true
	forCloud := func(cloud string, block func() error) {
		if c.cancelled.Load() {
			success = false
			return
		}
		c.setRunning(cloud)
		if err := block(); err != nil {
			success = false
			if !c.cancelled.Load() {
				c.setError(cloud, err)
			}
		}
	}

	// Clouds may already have files from before or from another device. All of them
	// have to be in the original before updating the copies.
	type copyInfo struct {
		member commonMember
		first  bool
	}
	var copies []copyInfo
	for _, cloud := range commonClouds(configs) {
		if cloud == main.cloud {
			continue
		}
		forCloud(cloud, func() error {
			var member *commonMember
			for i := range members {
				if members[i].cloud == cloud {
					member = &members[i]
				}
			}
			if member == nil {
				c.resetCloud(cloud)
				added, err := addCopy(cloud)
				if err != nil {
					return err
				}
				member = &added
			}
			first := c.app.state.get().Common.Success[cloud] == 0
			if first {
				err := c.useTransfer(func(t *rcbridge.RbTransfer, e *rcbridge.RbError) bool {
					return t.Merge(member.files(), main.files(), e)
				})
				if err != nil {
					return err
				}
				forget(main.files())
			}
			copies = append(copies, copyInfo{*member, first})
			return nil
		})
	}

	now := time.Now()
	for _, target := range copies {
		cloud := target.member.cloud
		forCloud(cloud, func() error {
			space := target.first || c.app.state.get().Common.Errors[cloud] != ""
			trash := target.member.trash() + "/" + now.Format(time.DateOnly)
			err := c.useTransfer(func(t *rcbridge.RbTransfer, e *rcbridge.RbError) bool {
				return t.Mirror(main.files(), target.member.files(), trash, space, e)
			})
			if err != nil {
				return err
			}
			// The files themselves are fine, so problems are not important here.
			c.useTransfer(func(t *rcbridge.RbTransfer, e *rcbridge.RbError) bool {
				before := now.AddDate(0, 0, -trashDays).Format(time.DateOnly)
				return t.PurgeTrash(target.member.trash(), before, e)
			})

			c.app.state.change(func(s *stateData) {
				s.Common.Success[cloud] = time.Now().UnixMilli()
				delete(s.Common.Errors, cloud)
			})
			return nil
		})
	}

	if success {
		c.app.state.change(func(s *stateData) {
			s.Common.Success[main.cloud] = time.Now().UnixMilli()
		})
	}
	return success
}

func (c *common) useTransfer(block func(*rcbridge.RbTransfer, *rcbridge.RbError) bool) error {
	transfer := rcbridge.RbNewTransfer()
	defer transfer.Cancel()

	c.mutex.Lock()
	c.transfer = transfer
	c.mutex.Unlock()
	defer func() {
		c.mutex.Lock()
		c.transfer = nil
		c.mutex.Unlock()
	}()
	// This may have been called before the transfer was assigned.
	if c.cancelled.Load() {
		return errCancelled
	}

	var rbErr rcbridge.RbError
	if !block(transfer, &rbErr) {
		return rbErr.AsError()
	}
	return nil
}

// Create the folder. If one of the clouds already contains files, it is used for
// checking the passwords.
func (c *common) create(cloud string, existing string, password string, password2 string) (string, error) {
	var remote string
	err := c.paused(func() error {
		configs, err := remoteConfigs()
		if err != nil {
			return err
		} else if len(commonMembers(configs)) > 0 {
			return errExists
		}
		c.app.state.change(func(s *stateData) { s.Common = newCommonState() })

		member, err := createMember(configs, cloud, true, password, password2)
		if err != nil {
			return err
		}
		remote = member.remote

		err = func() error {
			if existing == cloud {
				names, err := listNames(remote + ":")
				if err == nil && len(names) == 0 {
					err = errWrongPasswords
				}
				if err != nil {
					return err
				}
			} else if existing != "" {
				if _, err := addCopy(existing); err == errOtherPasswords {
					return errWrongPasswords
				} else if err != nil {
					return err
				}
			}
			return makeRoot(member.files())
		}()
		if err != nil {
			// There must not be a copy without the original.
			c.removeMembers()
		}
		return err
	})
	return remote, err
}

// Rename the folders that can't be opened anymore because the user has lost the
// passwords. Nothing is deleted.
func (c *common) setAside(clouds []string) error {
	return c.paused(func() error {
		configs, err := remoteConfigs()
		if err != nil {
			return err
		} else if len(commonMembers(configs)) > 0 {
			return errExists
		}
		for _, cloud := range clouds {
			forget(cloud + ":")
			items, err := list(cloud + ":")
			if err != nil {
				return err
			}
			name := newTargetNames(cloud+":", items).unique(commonFolder+" (ancien)", true)
			if _, err := rename(cloud+":"+commonFolder, name); err != nil {
				return err
			}
		}
		// Some clouds remember which folder has which name.
		rcbridge.RbCacheClearAll(false)
		return nil
	})
}

func (c *common) removeMembers() error {
	configs, err := remoteConfigs()
	if err != nil {
		return err
	}
	for _, member := range commonMembers(configs) {
		if err := deleteRemote(member.remote); err != nil {
			return err
		}
	}
	return nil
}

// Stop using the folder. The files in the clouds are not touched.
func (c *common) remove() error {
	err := c.paused(c.removeMembers)
	c.app.state.change(func(s *stateData) { s.Common = newCommonState() })
	c.publish()
	return err
}
