// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rcbridge"
)

// Folders whose contents are kept in several clouds. The apps for Android and
// Windows can use the same folders.
//
// Every cloud has a remote for it: crypt remotes with the same passwords or, for
// clouds that already encrypt everything themselves, an alias. All information is
// stored in the rclone configuration, so it is included in exported ones.

const (
	commonFolder = "MesDrives"
	// The name of the first folder. It has no ID because there was only one in the
	// beginning. The other ones use different options, so that older versions don't
	// mix their files.
	commonName  = "Commun"
	commonFiles = "Fichiers"
	commonTrash = "Corbeille"
	// Things that all devices need, see shared.go.
	commonSettings = "Réglages"

	trashDays          = 30
	commonCheckMinutes = 60
	commonRetryMinutes = 5
)

// Everything that the app creates in a common folder.
var commonFolders = []string{commonFiles, commonTrash, commonSettings}

// These only give access to other remotes or don't store anything permanently.
var ignoredTypes = map[string]bool{
	"alias": true, "archive": true, "cache": true, "chunker": true, "combine": true,
	"compress": true, "crypt": true, "hasher": true, "http": true, "local": true, "memory": true,
	"tardigrade": true, "union": true,
}

type commonMember struct {
	remote string
	cloud  string
	// The (encrypted) folder in the cloud.
	folder string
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
	return config[optCommon] != "" || config[optGroup] != ""
}

// Which clouds get a copy. Nothing means all of them, including the ones that are
// connected later.
type cloudRule struct {
	// Whether the names are the only ones or the only ones without a copy.
	only  bool
	names []string
}

const (
	ruleOnly   = "only:"
	ruleExcept = "except:"
)

// The names of accounts can't contain commas.
func parseRule(value string) cloudRule {
	only := strings.HasPrefix(value, ruleOnly)
	_, list, _ := strings.Cut(value, ":")
	rule := cloudRule{only: only}
	if list != "" {
		rule.names = strings.Split(list, ",")
	}
	return rule
}

func (r cloudRule) String() string {
	if r.only {
		return ruleOnly + strings.Join(r.names, ",")
	} else if len(r.names) > 0 {
		return ruleExcept + strings.Join(r.names, ",")
	}
	return ""
}

func (r cloudRule) allows(cloud string) bool {
	return slices.Contains(r.names, cloud) == r.only
}

func (r cloudRule) renamed(from string, to string) cloudRule {
	names := slices.Clone(r.names)
	for i := range names {
		if names[i] == from {
			names[i] = to
		}
	}
	return cloudRule{r.only, names}
}

type commonGroup struct {
	// Empty for the first one.
	id      string
	name    string
	rule    cloudRule
	members []commonMember
	// It is being deleted everywhere, but some clouds still have it.
	deleting bool
}

func (g *commonGroup) folder() string {
	return groupFolder(g.name)
}

func groupFolder(name string) string {
	if name == commonName {
		return commonFolder
	}
	return commonFolder + " - " + name
}

// The opposite, or nothing if it is another folder.
func groupName(folder string) string {
	if folder == commonFolder {
		return commonName
	}
	name, ok := strings.CutPrefix(folder, commonFolder+" - ")
	if !ok || name == "" || !isValidAccountName(name) {
		return ""
	}
	return name
}

func (g *commonGroup) main() *commonMember {
	for i := range g.members {
		if g.members[i].main {
			return &g.members[i]
		}
	}
	return nil
}

func (g *commonGroup) member(cloud string) *commonMember {
	for i := range g.members {
		if g.members[i].cloud == cloud {
			return &g.members[i]
		}
	}
	return nil
}

// What the state of a copy is stored under. Names can't contain slashes.
func (g *commonGroup) key(cloud string) string {
	return stateKey(g.id, cloud)
}

func stateKey(id string, cloud string) string {
	if id == "" {
		return cloud
	}
	return id + "/" + cloud
}

// Returns the ID of the folder and the cloud.
func splitStateKey(key string) (string, string) {
	if id, cloud, ok := strings.Cut(key, "/"); ok {
		return id, cloud
	}
	return "", key
}

// The clouds that have or should get the folder.
func (g *commonGroup) clouds(configs map[string]remoteConfig) []string {
	main := g.main()
	return slices.DeleteFunc(commonClouds(configs), func(cloud string) bool {
		return !g.rule.allows(cloud) && (main == nil || main.cloud != cloud)
	})
}

// The first one comes first, and the others are sorted by their names.
func commonGroups(configs map[string]remoteConfig) []*commonGroup {
	found := map[string]*commonGroup{}
	for remote, config := range configs {
		if !isCommonMember(config) {
			continue
		}
		id, role, name := config[optGroup], config[optGroupRole], config[optGroupName]
		if id == "" {
			role, name = config[optCommon], commonName
		}
		group := found[id]
		if group == nil {
			group = &commonGroup{id: id, name: name}
			found[id] = group
		}
		cloud, folder, _ := strings.Cut(config["remote"], ":")
		group.members = append(group.members, commonMember{
			remote: remote, cloud: cloud, folder: folder, main: role == commonMain})
		if role == commonMain {
			group.rule = parseRule(config[optCommonClouds])
			group.deleting = config[optCommonDeleting] == "true"
		}
	}

	groups := make([]*commonGroup, 0, len(found))
	for _, group := range found {
		sort.Slice(group.members, func(i, j int) bool {
			return strings.ToLower(group.members[i].cloud) < strings.ToLower(group.members[j].cloud)
		})
		groups = append(groups, group)
	}
	sort.Slice(groups, func(i, j int) bool {
		if first := groups[i].id == ""; first != (groups[j].id == "") {
			return first
		}
		return strings.ToLower(groups[i].name) < strings.ToLower(groups[j].name)
	})
	return groups
}

func findGroup(configs map[string]remoteConfig, id string) *commonGroup {
	for _, group := range commonGroups(configs) {
		if group.id == id {
			return group
		}
	}
	return nil
}

// Whether the copies of this folder can be updated at all.
func (g *commonGroup) isUsable(configs map[string]remoteConfig) bool {
	main := g.main()
	return main != nil && !g.deleting && configs[main.cloud] != nil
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
func hasCommonFiles(cloud string, folder string, encrypted bool) (bool, error) {
	names, err := listNames(cloud + ":" + folder)
	if isNotFound(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if !encrypted {
		return len(names) > 0, nil
	}
	return slices.Contains(names, commonFiles), nil
}

// The names of the common folders that a cloud already contains.
func foundFolders(cloud string, encrypted bool) ([]string, error) {
	names, err := listNames(cloud + ":")
	if err != nil {
		return nil, err
	}
	found := []string{}
	for _, folder := range names {
		if name := groupName(folder); name != "" {
			if ok, err := hasCommonFiles(cloud, folder, encrypted); err != nil {
				return nil, err
			} else if ok {
				found = append(found, name)
			}
		}
	}
	return found, nil
}

// The passwords are plain text and are obscured by rclone.
func createMember(configs map[string]remoteConfig, group *commonGroup, cloud string, main bool, password string, password2 string) (commonMember, error) {
	member := commonMember{uniqueRemoteName(group.name+"-"+cloud, configs), cloud, group.folder(), main}
	target := cloud + ":" + member.folder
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

	role := commonMain
	if !main {
		role = commonCopy
		// Changes in the copies would be lost, so other apps don't see them.
		options[optHardBlocked] = "true"
	} else if rule := group.rule.String(); rule != "" {
		options[optCommonClouds] = rule
	}
	if group.id == "" {
		options[optCommon] = role
	} else {
		options[optGroup], options[optGroupRole], options[optGroupName] = group.id, role, group.name
	}
	return member, createRemote(member.remote, kind, options)
}

// Add a cloud that was connected after the folder was created.
func addCopy(id string, cloud string) (commonMember, error) {
	configs, err := remoteConfigs()
	if err != nil {
		return commonMember{}, err
	}
	group := findGroup(configs, id)
	if group == nil {
		return commonMember{}, errCancelled
	}

	existing := configs[group.members[0].remote]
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

	names, err := listNames(cloud + ":" + group.folder())
	if err != nil && !isNotFound(err) {
		return commonMember{}, err
	}
	member, err := createMember(configs, group, cloud, false, password, password2)
	if err != nil {
		return member, err
	}

	// Never mix files that were encrypted with different passwords. rclone skips
	// the names that it can't decrypt.
	if len(names) > 0 {
		readable, err := listNames(member.remote + ":")
		if err == nil && len(readable) == 0 {
			err = otherPasswords(group.folder())
		}
		if err != nil {
			deleteRemote(member.remote)
			return member, err
		}
	}
	return member, nil
}

// The user has to do something in the cloud.
type errOtherPasswords struct{ clearError }

func otherPasswords(folder string) error {
	return errOtherPasswords{clearError("Le dossier « " + folder + " » de ce cloud contient déjà des fichiers qui ne s'ouvrent pas avec vos mots de passe. Renommez-le sur le site du cloud, puis réessayez.")}
}

type commonCloud struct {
	Name string `json:"name"`
	Main bool   `json:"main"`
	// When the copy was last known to be complete or 0.
	LastSuccess int64  `json:"lastSuccess"`
	Error       string `json:"error,omitempty"`
	// It isn't used anymore, but its copy could not be deleted.
	Leaving bool `json:"leaving,omitempty"`
}

type commonStatus struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// The folder in the clouds.
	Folder string `json:"folder"`
	Files  string `json:"files,omitempty"`
	// Whether clouds that are connected later get a copy, too.
	Later bool `json:"later"`
	// It was deleted, but the clouds below still have it.
	Deleting bool `json:"deleting,omitempty"`
	// The original is in a cloud that isn't connected anymore.
	Lost string `json:"lost,omitempty"`
	// "network" or "wifi" if that's missing.
	Waiting string `json:"waiting,omitempty"`
	// The cloud that is currently being updated.
	Running string        `json:"running,omitempty"`
	Bytes   int64         `json:"bytes"`
	Dirty   bool          `json:"dirty"`
	Clouds  []commonCloud `json:"clouds"`
	// The connected clouds that aren't used.
	Others []string `json:"others"`
}

// Keeps the copies up to date. The copies are only ever written to, so this can
// be interrupted at any time and simply continues when running it again.
type common struct {
	app   *App
	wake  chan struct{}
	ended chan struct{}

	// Held while updating and while changing accounts.
	work sync.Mutex

	mutex sync.Mutex
	// The folder and the cloud.
	group     string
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
	c.app.state.change(func(s *stateData) {
		s.Common.Dirty = true
		s.Common.Changed = time.Now().UnixMilli()
	})
	if c.app.attached {
		configs, err := remoteConfigs()
		if err == nil && slices.ContainsFunc(commonGroups(configs), func(g *commonGroup) bool { return g.main() != nil && !g.deleting }) {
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

// SyncCommon updates the copies of the common folders and returns whether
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
	groups := slices.DeleteFunc(commonGroups(configs), func(g *commonGroup) bool { return g.main() == nil || g.deleting })
	if len(groups) == 0 {
		return
	}

	state := a.state.get().Common
	for _, group := range groups {
		for _, cloud := range group.clouds(configs) {
			if group.member(cloud) == nil && state.Errors[group.key(cloud)] == "" {
				a.common.request()
				return
			}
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

// Update the copies if something in one of the folders was changed.
func (c *common) changed(ids ...string) {
	configs, err := remoteConfigs()
	if err != nil {
		return
	}
	for _, group := range commonGroups(configs) {
		main := group.main()
		if main != nil && slices.ContainsFunc(ids, func(id string) bool { return !isLocal(id) && remoteOf(id) == main.remote }) {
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

func (c *common) setRunning(id string, cloud string) {
	c.mutex.Lock()
	c.group, c.running = id, cloud
	c.mutex.Unlock()
	c.publish()
}

func (c *common) publish() {
	if status, err := c.status(); err == nil {
		c.app.emit("common", status)
	}
}

// All common folders.
func (c *common) status() ([]commonStatus, error) {
	configs, err := remoteConfigs()
	if err != nil {
		return nil, err
	}
	all := []commonStatus{}
	for _, group := range commonGroups(configs) {
		all = append(all, c.groupStatus(configs, group))
	}
	return all, nil
}

func (c *common) groupStatus(configs map[string]remoteConfig, group *commonGroup) commonStatus {
	status := commonStatus{
		ID:       group.id,
		Name:     group.name,
		Folder:   group.folder(),
		Later:    !group.rule.only,
		Deleting: group.deleting,
		Clouds:   []commonCloud{},
	}
	main := group.main()
	if main == nil {
		status.Lost = "?"
	} else if _, ok := configs[main.cloud]; !ok {
		status.Lost = main.cloud
	} else if !group.deleting {
		status.Files = main.files()
	}

	clouds := group.clouds(configs)
	if group.deleting {
		clouds = slices.DeleteFunc(clouds, func(cloud string) bool { return group.member(cloud) == nil })
	}
	state := c.app.state.get().Common
	// The other folders may still be waiting.
	status.Dirty = state.Dirty && (main == nil || state.Success[group.key(main.cloud)] <= state.Changed)
	for _, cloud := range clouds {
		status.Clouds = append(status.Clouds, commonCloud{
			Name:        cloud,
			Main:        main != nil && main.cloud == cloud,
			LastSuccess: state.Success[group.key(cloud)],
			Error:       state.Errors[group.key(cloud)],
		})
	}
	status.Others = []string{}
	if !group.deleting {
		for _, cloud := range commonClouds(configs) {
			if !slices.Contains(clouds, cloud) && group.member(cloud) == nil {
				status.Others = append(status.Others, cloud)
			}
		}
		for _, member := range group.members {
			if !slices.Contains(clouds, member.cloud) && configs[member.cloud] != nil {
				status.Clouds = append(status.Clouds, commonCloud{
					Name: member.cloud, Leaving: true, Error: state.Errors[group.key(member.cloud)]})
			}
		}
	}
	sort.SliceStable(status.Clouds, func(i, j int) bool {
		return status.Clouds[i].Main && !status.Clouds[j].Main
	})

	c.mutex.Lock()
	defer c.mutex.Unlock()
	status.Waiting = c.waiting
	if c.running != "" && c.group == group.id {
		status.Running = c.running
		if c.transfer != nil {
			status.Bytes = c.transfer.Bytes()
		}
	}
	return status
}

func (c *common) setError(key string, err error) {
	c.app.state.change(func(s *stateData) {
		if err == nil {
			delete(s.Common.Errors, key)
		} else {
			s.Common.Errors[key] = friendly(err)
		}
	})
}

// Remove what is stored about some of the copies.
func (c *common) forgetState(times bool, matches func(id string, cloud string) bool) {
	c.app.state.change(func(s *stateData) {
		isOld := func(key string) bool { return matches(splitStateKey(key)) }
		maps.DeleteFunc(s.Common.Errors, func(key string, _ string) bool { return isOld(key) })
		if times {
			maps.DeleteFunc(s.Common.Success, func(key string, _ int64) bool { return isOld(key) })
		}
	})
}

// The account works again.
func (c *common) clearErrors(cloud string) {
	c.forgetState(false, func(_ string, other string) bool { return other == cloud })
}

// Forget what is known about an account that had the same name.
func (c *common) resetCloud(cloud string) {
	c.forgetState(true, func(_ string, other string) bool { return other == cloud })
}

func (c *common) resetGroup(group string) {
	c.forgetState(true, func(id string, _ string) bool { return id == group })
}

// Keep everything working when an account gets another name.
func (c *common) cloudRenamed(from string, to string) error {
	configs, err := remoteConfigs()
	if err != nil {
		return err
	}
	for _, group := range commonGroups(configs) {
		if main := group.main(); main != nil && slices.Contains(group.rule.names, from) {
			rule := group.rule.renamed(from, to).String()
			if err := updateRemote(main.remote, remoteConfig{optCommonClouds: rule}); err != nil {
				return err
			}
		}
	}
	c.app.state.change(func(s *stateData) {
		for key, value := range maps.Clone(s.Common.Success) {
			if id, cloud := splitStateKey(key); cloud == from {
				s.Common.Success[stateKey(id, to)] = value
				delete(s.Common.Success, key)
			}
		}
	})
	c.clearErrors(from)
	return nil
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
	c.setRunning("", "")
	if done && c.app.state.get().Shared.Success == 0 {
		// The folder may have just been created.
		c.app.shared.changed()
	}
	return done
}

func (c *common) updateAll() bool {
	configs, err := remoteConfigs()
	if err != nil {
		return false
	}
	success := true
	for _, group := range commonGroups(configs) {
		// A copy never becomes the original by itself. Other devices would still
		// use the old one, and all of them would overwrite the changes of the
		// others.
		if group.isUsable(configs) && !c.updateGroup(configs, group) {
			success = false
		}
	}
	return success
}

func (c *common) updateGroup(configs map[string]remoteConfig, group *commonGroup) bool {
	if c.cancelled.Load() {
		return false
	}
	main := group.main()
	started := time.Now().UnixMilli()
	if c.app.host.IsUploading(main.remote) {
		// The copies would get an old version.
		return false
	}

	c.setRunning(group.id, main.cloud)
	if _, err := listNames(main.files()); err != nil {
		if isNotFound(err) {
			err = clearError("Ce dossier n'existe plus dans " + main.cloud + ". S'il a été supprimé depuis un autre appareil, retirez-le aussi d'ici. Les copies ne sont pas modifiées.")
		}
		c.setError(group.key(main.cloud), err)
		return false
	}
	c.setError(group.key(main.cloud), nil)

	// A cloud that does not work must not prevent the other ones from being
	// updated.
	success := true
	forCloud := func(cloud string, block func() error) {
		if c.cancelled.Load() {
			success = false
			return
		}
		c.setRunning(group.id, cloud)
		if err := block(); err != nil {
			success = false
			if !c.cancelled.Load() {
				c.setError(group.key(cloud), err)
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
	for _, cloud := range group.clouds(configs) {
		if cloud == main.cloud {
			continue
		}
		forCloud(cloud, func() error {
			member := group.member(cloud)
			if member == nil {
				c.forgetState(true, func(id string, other string) bool { return id == group.id && other == cloud })
				added, err := addCopy(group.id, cloud)
				if err != nil {
					return err
				}
				member = &added
			}
			first := c.app.state.get().Common.Success[group.key(cloud)] == 0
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
			space := target.first || c.app.state.get().Common.Errors[group.key(cloud)] != ""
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
				s.Common.Success[group.key(cloud)] = time.Now().UnixMilli()
				delete(s.Common.Errors, group.key(cloud))
			})
			return nil
		})
	}

	if success {
		c.app.state.change(func(s *stateData) {
			s.Common.Success[group.key(main.cloud)] = started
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

// What the user has chosen for a new folder.
type groupSettings struct {
	Name string
	// Where the original is.
	Cloud string
	// The clouds with a copy. Without them, all clouds are used.
	Clouds []string
	// Whether clouds that are connected later get a copy, too.
	Later bool
}

func (p groupSettings) rule(configs map[string]remoteConfig) cloudRule {
	if p.Clouds == nil {
		return cloudRule{}
	}
	rule := cloudRule{only: !p.Later}
	for _, cloud := range commonClouds(configs) {
		if (cloud == p.Cloud || slices.Contains(p.Clouds, cloud)) == rule.only {
			rule.names = append(rule.names, cloud)
		}
	}
	return rule
}

// Names that only differ in their case would be the same folder in some clouds.
func checkGroupName(configs map[string]remoteConfig, name string) error {
	if name == "" || !isValidAccountName(name) || strings.HasSuffix(name, ".") {
		return errName
	}
	for _, group := range commonGroups(configs) {
		if strings.EqualFold(group.name, name) {
			return clearError("Il y a déjà un dossier commun avec ce nom.")
		}
	}
	return nil
}

// Create the folder. If one of the clouds already contains files, it is used for
// checking the passwords.
func (c *common) create(settings groupSettings, existing string, password string, password2 string) (string, error) {
	var remote string
	err := c.paused(func() error {
		configs, err := remoteConfigs()
		if err != nil {
			return err
		} else if err := checkGroupName(configs, settings.Name); err != nil {
			return err
		}
		group := &commonGroup{name: settings.Name, rule: settings.rule(configs)}
		if group.name != commonName {
			group.id = randomID()
		}
		c.resetGroup(group.id)

		member, err := createMember(configs, group, settings.Cloud, true, password, password2)
		if err != nil {
			return err
		}
		remote = member.remote

		err = func() error {
			if existing == settings.Cloud {
				names, err := listNames(remote + ":")
				if err == nil && len(names) == 0 {
					err = errWrongPasswords
				}
				if err != nil {
					return err
				}
			} else if existing != "" {
				var other errOtherPasswords
				if _, err := addCopy(group.id, existing); errors.As(err, &other) {
					return errWrongPasswords
				} else if err != nil {
					return err
				}
			}
			return makeRoot(member.files())
		}()
		if err != nil {
			// There must not be a copy without the original.
			removeMembers(group.id)
		}
		return err
	})
	return remote, err
}

// Rename the folders that can't be opened anymore because the user has lost the
// passwords. Nothing is deleted.
func (c *common) setAside(name string, clouds []string) error {
	return c.paused(func() error {
		configs, err := remoteConfigs()
		if err != nil {
			return err
		} else if err := checkGroupName(configs, name); err != nil {
			return err
		}
		folder := groupFolder(name)
		for _, cloud := range clouds {
			forget(cloud + ":")
			items, err := list(cloud + ":")
			if err != nil {
				return err
			}
			name := newTargetNames(cloud+":", items).unique(folder+" (ancien)", true)
			if _, err := rename(cloud+":"+folder, name); err != nil {
				return err
			}
		}
		// Some clouds remember which folder has which name.
		rcbridge.RbCacheClearAll(false)
		return nil
	})
}

func removeMembers(id string) error {
	configs, err := remoteConfigs()
	if err != nil {
		return err
	}
	group := findGroup(configs, id)
	if group == nil {
		return nil
	}
	for _, member := range group.members {
		if err := deleteRemote(member.remote); err != nil {
			return err
		}
	}
	return nil
}

// Stop using the folder. The files in the clouds are not touched.
func (c *common) remove(id string) error {
	var remote string
	err := c.paused(func() error {
		configs, err := remoteConfigs()
		if err != nil {
			return err
		}
		group := findGroup(configs, id)
		if group == nil {
			return errNotFound
		}
		if main := group.main(); main != nil {
			if c.app.host.IsUploading(main.remote) {
				return errUploading
			}
			remote = main.remote
		}
		return removeMembers(id)
	})
	if err != nil {
		return err
	}
	c.resetGroup(id)
	if remote != "" {
		c.app.disconnected(remote)
	}
	// Continue with the other folders.
	c.request()
	return nil
}

// Delete the folder in one of the clouds. Most of them keep it in their trash for a
// while. Returns whether there was something else in it, which is kept.
func purgeMember(member commonMember) (bool, error) {
	// The configuration can be edited by hand.
	if groupName(member.folder) == "" || member.cloud == "" {
		return false, errPlace
	}
	names, err := listNames(member.remote + ":")
	if err != nil && !isNotFound(err) {
		return false, err
	}
	for _, name := range names {
		if !slices.Contains(commonFolders, name) {
			continue
		}
		err := rpc("operations/purge", params{"fs": member.remote + ":", "remote": name}, nil)
		if err != nil && !isNotFound(err) {
			return false, err
		}
	}
	// This fails if it isn't empty.
	rpc("operations/rmdir", params{"fs": member.cloud + ":", "remote": member.folder}, nil)
	forget(member.cloud + ":")

	// Be sure that it's really gone.
	names, err = listNames(member.remote + ":")
	if err == nil && slices.ContainsFunc(names, func(name string) bool { return slices.Contains(commonFolders, name) }) {
		return false, errStillThere
	} else if err != nil && !isNotFound(err) {
		return false, err
	}
	names, err = listNames(member.cloud + ":" + member.folder)
	if isNotFound(err) {
		return false, nil
	}
	return len(names) > 0, err
}

const errStillThere = clearError("Ce cloud n'a pas encore tout supprimé. Réessayez dans un instant.")

type deletedFolder struct {
	Failures []transferFailure `json:"failures"`
	// The clouds where the folder also contained something else.
	Kept []string `json:"kept"`
}

// Delete the folder with all files in all clouds. Whatever fails can be repeated
// later. The original is the last one, so that the folder can still be opened with
// its passwords if something goes wrong.
func (c *common) deleteEverywhere(id string) (*deletedFolder, error) {
	result := &deletedFolder{[]transferFailure{}, []string{}}
	var files string
	err := c.paused(func() error {
		configs, err := remoteConfigs()
		if err != nil {
			return err
		}
		group := findGroup(configs, id)
		if group == nil {
			return errNotFound
		}
		main := group.main()
		if main == nil || configs[main.cloud] == nil {
			return errNoOriginal
		} else if c.app.host.IsUploading(main.remote) {
			return errUploading
		}
		files = main.files()
		// Otherwise, the copies could be created again.
		if err := updateRemote(main.remote, remoteConfig{optCommonDeleting: "true"}); err != nil {
			return err
		}

		remove := func(members []commonMember) {
			kept := make([]bool, len(members))
			errs := make([]error, len(members))
			var waiting sync.WaitGroup
			for i, member := range members {
				waiting.Go(func() {
					if configs[member.cloud] != nil {
						kept[i], errs[i] = purgeMember(member)
					}
				})
			}
			waiting.Wait()
			for i, member := range members {
				err := errs[i]
				if err == nil {
					err = deleteRemote(member.remote)
				}
				c.setError(group.key(member.cloud), err)
				if err != nil {
					result.Failures = append(result.Failures, transferFailure{member.cloud, friendly(err)})
				} else if kept[i] {
					result.Kept = append(result.Kept, member.cloud)
				}
			}
		}
		remove(slices.DeleteFunc(slices.Clone(group.members), func(m commonMember) bool { return m.main }))
		if len(result.Failures) == 0 {
			remove([]commonMember{*main})
		}
		// Some clouds remember which folder has which name.
		rcbridge.RbCacheClearAll(false)
		return nil
	})
	if err != nil {
		c.request()
		return nil, err
	}
	// Nobody can open what was kept of it.
	c.app.deleted(files)
	c.app.disconnected(remoteOf(files))
	if len(result.Failures) == 0 {
		c.resetGroup(id)
	}
	c.request()
	return result, nil
}

const errNoOriginal = clearError("Reconnectez d'abord le cloud qui garde l'original.")

// Change which clouds have a copy. The ones that are not chosen anymore either lose
// it or keep it as it is now.
func (c *common) setClouds(id string, clouds []string, later bool, purge bool) error {
	err := c.paused(func() error {
		configs, err := remoteConfigs()
		if err != nil {
			return err
		}
		group := findGroup(configs, id)
		if group == nil {
			return errNotFound
		} else if !group.isUsable(configs) {
			return errNoOriginal
		}
		main := group.main()
		rule := groupSettings{Cloud: main.cloud, Clouds: append([]string{}, clouds...), Later: later}.rule(configs)

		var removed []commonMember
		for _, member := range group.members {
			if member.main || rule.allows(member.cloud) || configs[member.cloud] == nil {
				continue
			}
			if purge && c.app.state.get().Common.Success[group.key(member.cloud)] == 0 {
				// It could have files from another device that are only there.
				names, err := listNames(member.files())
				if err != nil && !isNotFound(err) {
					return err
				} else if len(names) > 0 {
					return clearError("La copie dans " + member.cloud + " n'a pas encore été comparée avec l'original. Attendez la fin de la copie, ou choisissez de la garder.")
				}
			}
			removed = append(removed, member)
		}
		// From now on, nothing is copied there anymore.
		if err := updateRemote(main.remote, remoteConfig{optCommonClouds: rule.String()}); err != nil {
			return err
		}
		var failed error
		for _, member := range removed {
			var err error
			if purge {
				_, err = purgeMember(member)
			}
			if err == nil {
				err = deleteRemote(member.remote)
			}
			if err != nil {
				c.setError(group.key(member.cloud), err)
				failed = clearError("La copie dans " + member.cloud + " n'a pas pu être supprimée : " + friendly(err))
				continue
			}
			c.forgetState(true, func(group string, cloud string) bool { return group == id && cloud == member.cloud })
		}
		if purge {
			rcbridge.RbCacheClearAll(false)
		}
		return failed
	})
	c.request()
	return err
}
