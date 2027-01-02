// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"crypto/rand"
	"math/big"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"rcbridge"
)

const (
	typeGoogle = "drive"
	typeKdrive = "kdrive"
	typeFilen  = "filen"
	typeVault  = "crypt"
)

var defaultNames = map[string]string{
	typeGoogle: "GoogleDrive",
	typeKdrive: "kDrive",
	typeFilen:  "Filen",
}

// Connects clouds and creates encrypted folders, like the assistant of the
// Android app. Secrets are only held in memory and are never logged.
type setup struct {
	app *App

	// Only one operation can run at a time.
	mutex sync.Mutex

	authMutex     sync.Mutex
	authorizing   bool
	authCancelled bool

	// What is remembered between the steps.
	kind      string
	name      string
	reconnect string
	options   remoteConfig
	cloud     string
	folder    string
	empty     bool
	existing  string
	// The clouds whose common folders get another name because their passwords
	// are lost.
	setAside  []string
	settings  groupSettings
	passwords [2]string

	// Waiting for a cloud that doesn't respond takes a while, so only do it once.
	choices     []commonChoice
	choicesTime time.Time
}

type kdriveInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type setupResult struct {
	// Set once everything is done.
	Remote   string `json:"remote,omitempty"`
	CanVault bool   `json:"canVault,omitempty"`

	// The user has to choose one or paste the address if there are none.
	ChooseDrive bool         `json:"chooseDrive,omitempty"`
	Drives      []kdriveInfo `json:"drives,omitempty"`

	// The next step of an encrypted folder.
	Existing  bool   `json:"existing,omitempty"`
	Empty     bool   `json:"empty,omitempty"`
	Password  string `json:"password,omitempty"`
	Password2 string `json:"password2,omitempty"`
}

func randomText(alphabet string, length int) string {
	text := make([]byte, length)
	for i := range text {
		// This never fails and has no bias.
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			panic(err)
		}
		text[i] = alphabet[n.Int64()]
	}
	return string(text)
}

func randomID() string {
	return randomText("abcdefghijklmnopqrstuvwxyz0123456789", 16)
}

func (s *setup) begin() (func(), error) {
	if !s.mutex.TryLock() {
		return nil, errBusy
	}
	return s.mutex.Unlock, nil
}

func (s *setup) forget() {
	s.options = nil
	s.passwords = [2]string{}
	s.cloud, s.folder, s.existing, s.reconnect, s.name, s.kind = "", "", "", "", "", ""
	s.empty, s.setAside, s.settings = false, nil, groupSettings{}
}

func (s *setup) start(kind string, name string, reconnect string) error {
	s.forget()
	if !isValidAccountName(name) {
		return errName
	}
	if reconnect != "" {
		configs, err := remoteConfigs()
		if err != nil {
			return err
		} else if configs[reconnect]["type"] != kind {
			return errNotFound
		}
	}
	s.kind, s.name, s.reconnect = kind, name, reconnect
	return nil
}

func (s *setup) finish(remote string) *setupResult {
	canVault := s.reconnect == "" && (s.kind == typeGoogle || s.kind == typeKdrive)
	s.forget()
	// A new cloud may have to get copies of the common folders.
	s.app.common.request()
	return &setupResult{Remote: remote, CanVault: canVault}
}

// Create or update the remote and make sure that it really works.
func (s *setup) connect(options remoteConfig) (*setupResult, error) {
	if s.reconnect != "" {
		if err := reconnect(s.reconnect, options); err != nil {
			return nil, err
		}
		s.app.common.clearErrors(s.reconnect)
		return s.finish(s.reconnect), nil
	}

	configs, err := remoteConfigs()
	if err != nil {
		return nil, err
	}
	name := s.name
	if name == "" {
		name = defaultNames[s.kind]
	}
	remote := uniqueRemoteName(name, configs)

	err = createVerified(remote, s.kind, options, func() error {
		_, err := listNames(remote + ":")
		return err
	})
	if err != nil {
		return nil, err
	}
	s.app.common.resetCloud(remote)
	return s.finish(remote), nil
}

// Try the new credentials with a copy, so that the old ones are kept if they
// don't work.
func reconnect(remote string, options remoteConfig) error {
	configs, err := remoteConfigs()
	if err != nil {
		return err
	}
	test := uniqueRemoteName(remote+testSuffix, configs)
	defer deleteRemote(test)

	if err := copyRemote(remote, test); err != nil {
		return err
	}
	if err := updateRemote(test, options); err != nil {
		return err
	}
	if _, err := listNames(test + ":"); err != nil {
		return err
	}

	// The token may have been refreshed since, so don't just use the options.
	if err := copyRemote(test, remote); err != nil {
		return err
	}
	rcbridge.RbCacheClearAll(false)
	return nil
}

// OAuth.

// Let the user sign in with the browser. This returns the token.
func (s *setup) authorize(args ...string) (string, error) {
	s.authMutex.Lock()
	s.authorizing, s.authCancelled = true, false
	s.authMutex.Unlock()
	// The browser covers the app, but the answer has to arrive.
	s.app.host.Working("connect", true)
	defer func() {
		s.app.host.Working("connect", false)
		s.authMutex.Lock()
		s.authorizing = false
		s.authMutex.Unlock()
	}()

	type result struct {
		token string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		var rbErr rcbridge.RbError
		value := rcbridge.RbAuthorizeCapture(strings.Join(args, "\x00"), &rbErr)
		if value == nil {
			done <- result{err: rbErr.AsError()}
		} else {
			done <- result{token: value.Value}
		}
	}()

	opened := false
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case r := <-done:
			if s.isCancelled() {
				return "", errCancelled
			}
			return r.token, r.err
		case <-ticker.C:
			// Checking this again and again means that a cancellation can't be
			// missed while the server is still starting.
			if s.isCancelled() {
				rpc("config/oauthstop", params{}, nil)
				continue
			}
			var status struct {
				Status  string `json:"status"`
				AuthURL string `json:"authUrl"`
			}
			if opened || rpc("config/oauthstatus", params{}, &status) != nil || status.Status != "running" {
				continue
			}
			opened = true
			s.app.emit("auth", params{"url": status.AuthURL})
			if err := s.app.host.OpenURL(status.AuthURL); err != nil {
				s.app.emit("auth", params{"url": status.AuthURL, "failed": true})
			}
		}
	}
}

func (s *setup) isCancelled() bool {
	s.authMutex.Lock()
	defer s.authMutex.Unlock()
	return s.authCancelled
}

// This can be called while something else is running.
func (s *setup) cancel() {
	s.authMutex.Lock()
	defer s.authMutex.Unlock()
	s.authCancelled = s.authorizing
}

type connectRequest struct {
	Name         string `json:"name"`
	Reconnect    string `json:"reconnect"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	Email        string `json:"email"`
	Password     string `json:"password"`
	Code         string `json:"code"`
	APIKey       string `json:"apiKey"`
}

func (s *setup) connectGoogle(r connectRequest) (*setupResult, error) {
	end, err := s.begin()
	if err != nil {
		return nil, err
	}
	defer end()

	id, secret := strings.TrimSpace(r.ClientID), strings.TrimSpace(r.ClientSecret)
	if !isValidGoogleClient(id, secret) {
		return nil, clearError("L'identifiant client doit se terminer par .apps.googleusercontent.com, et son code secret est aussi nécessaire.")
	}
	if err := s.start(typeGoogle, r.Name, r.Reconnect); err != nil {
		return nil, err
	}
	if r.Reconnect != "" {
		// Tokens only work with the client that was used for obtaining them.
		configs, err := remoteConfigs()
		if err != nil {
			return nil, err
		}
		id, secret = configs[r.Reconnect]["client_id"], configs[r.Reconnect]["client_secret"]
	}

	args := []string{typeGoogle}
	options := remoteConfig{"scope": "drive"}
	if id != "" {
		args = append(args, id, secret)
		options["client_id"], options["client_secret"] = id, secret
	}
	if options["token"], err = s.authorize(args...); err != nil {
		return nil, err
	}
	return s.connect(options)
}

func (s *setup) connectKdrive(r connectRequest) (*setupResult, error) {
	end, err := s.begin()
	if err != nil {
		return nil, err
	}
	defer end()

	if err := s.start(typeKdrive, r.Name, r.Reconnect); err != nil {
		return nil, err
	}
	token, err := s.authorize(typeKdrive)
	if err != nil {
		return nil, err
	}
	s.options = remoteConfig{"token": token}
	if s.reconnect != "" {
		return s.connect(s.options)
	}

	// The user can still paste the address if this fails.
	drives := []kdriveInfo{}
	var rbErr rcbridge.RbError
	if list := rcbridge.RbKdriveListDrives(token, &rbErr); list != nil {
		for i := range list.Size() {
			drive := list.Get(i)
			drives = append(drives, kdriveInfo{drive.Id, drive.Name})
		}
	}
	if len(drives) == 1 {
		return s.connect(remoteConfig{"token": token, "drive_id": drives[0].ID})
	}
	return &setupResult{ChooseDrive: true, Drives: drives}, nil
}

func (s *setup) chooseKdrive(address string) (*setupResult, error) {
	end, err := s.begin()
	if err != nil {
		return nil, err
	}
	defer end()

	id := extractKdriveID(address)
	if id == "" {
		return nil, clearError("L'adresse doit contenir /drive/ suivi d'un nombre.")
	}
	if s.kind != typeKdrive || s.options == nil {
		return nil, errCancelled
	}
	return s.connect(remoteConfig{"token": s.options["token"], "drive_id": id})
}

func (s *setup) connectFilen(r connectRequest) (*setupResult, error) {
	end, err := s.begin()
	if err != nil {
		return nil, err
	}
	defer end()

	if r.Email == "" || r.Password == "" {
		return nil, clearError("Saisissez votre e-mail et votre mot de passe.")
	}
	if err := s.start(typeFilen, r.Name, r.Reconnect); err != nil {
		return nil, err
	}
	key := strings.TrimSpace(r.APIKey)
	if key == "" {
		// The code is only used for this request.
		var rbErr rcbridge.RbError
		result := rcbridge.RbFilenLogin(r.Email, r.Password, strings.TrimSpace(r.Code), &rbErr)
		if result == nil {
			return nil, rbErr.AsError()
		}
		key = result.Value
	}
	return s.connect(remoteConfig{"email": r.Email, "password": r.Password, "api_key": key})
}

// Encrypted folders.

// Clouds that can contain encrypted folders.
var vaultTypes = map[string]bool{typeGoogle: true, typeKdrive: true}

func vaultClouds(configs map[string]remoteConfig) []string {
	clouds := []string{}
	for remote, config := range configs {
		if vaultTypes[config["type"]] {
			clouds = append(clouds, remote)
		}
	}
	sort.Strings(clouds)
	return clouds
}

func (s *setup) newPasswords() *setupResult {
	s.passwords = [2]string{
		randomText(passwordAlphabet, passwordLength),
		randomText(passwordAlphabet, passwordLength),
	}
	return &setupResult{Password: s.passwords[0], Password2: s.passwords[1]}
}

func (s *setup) startVault(cloud string, folder string, existing bool) (*setupResult, error) {
	end, err := s.begin()
	if err != nil {
		return nil, err
	}
	defer end()

	s.forget()
	if !isValidFolder(folder) {
		return nil, errName
	}
	configs, err := remoteConfigs()
	if err != nil {
		return nil, err
	} else if _, ok := configs[cloud]; !ok {
		return nil, errNotFound
	}

	names, err := listNames(cloud + ":" + folder)
	exists := !isNotFound(err)
	if err != nil && exists {
		return nil, err
	}

	s.kind, s.cloud, s.folder = typeVault, cloud, folder
	if existing {
		if !exists {
			return nil, clearError("Aucun dossier chiffré ne porte ce nom.")
		}
		s.empty = len(names) == 0
		return &setupResult{Existing: true, Empty: s.empty}, nil
	}
	if len(names) > 0 {
		// Never mix files that were encrypted with different passwords.
		return nil, clearError("Ce dossier contient déjà des fichiers. Choisissez un autre nom, ou « J'ai déjà un dossier chiffré ».")
	}
	return s.newPasswords(), nil
}

const errWrongPasswords = clearError("Mots de passe incorrects, ou ce dossier n'est pas un dossier chiffré.")

// All other options are intentionally left at their default.
func cryptOptions(target string, password string, password2 string) remoteConfig {
	options := remoteConfig{"remote": target, "password": password}
	// Folders created elsewhere might not have one.
	if password2 != "" {
		options["password2"] = password2
	}
	return options
}

// Create the folder after the user has proven that the passwords are saved.
func (s *setup) create(last string, last2 string) (*setupResult, error) {
	end, err := s.begin()
	if err != nil {
		return nil, err
	}
	defer end()

	if s.cloud == "" || s.passwords[0] == "" {
		return nil, errCancelled
	}
	if !isSavedPassword(s.passwords[0], last) || !isSavedPassword(s.passwords[1], last2) {
		return nil, clearError("Les caractères ne correspondent pas. Vérifiez les mots de passe sauvegardés.")
	}
	return s.useFolder(s.passwords[0], s.passwords[1], false)
}

// Use a folder that already exists.
func (s *setup) open(password string, password2 string) (*setupResult, error) {
	end, err := s.begin()
	if err != nil {
		return nil, err
	}
	defer end()

	if s.cloud == "" || password == "" {
		return nil, errCancelled
	}
	return s.useFolder(password, password2, true)
}

func (s *setup) useFolder(password string, password2 string, existing bool) (*setupResult, error) {
	if s.kind == kindCommon {
		if len(s.setAside) > 0 {
			if err := s.app.common.setAside(s.settings.Name, s.setAside); err != nil {
				return nil, err
			}
			// This must not happen again if the next step fails.
			s.setAside = nil
		}
		remote, err := s.app.common.create(s.settings, s.existing, password, password2)
		if err != nil {
			return nil, err
		}
		return s.finish(remote), nil
	}

	configs, err := remoteConfigs()
	if err != nil {
		return nil, err
	}
	remote := uniqueRemoteName("Coffre-"+s.cloud, configs)
	options := cryptOptions(s.cloud+":"+s.folder, password, password2)

	err = createVerified(remote, typeVault, options, func() error {
		if !existing {
			return makeRoot(remote + ":")
		}
		// rclone skips names that it can't decrypt.
		names, err := listNames(remote + ":")
		if err == nil && len(names) == 0 && !s.empty {
			return errWrongPasswords
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.finish(remote), nil
}

// Common folders.

const kindCommon = "common"

type commonChoice struct {
	Cloud string `json:"cloud"`
	// Whether the cloud encrypts everything itself.
	Encrypted bool `json:"encrypted"`
	// The common folders that are already there, for example from the phone.
	Found []string `json:"found"`
	// It can't be reached right now. It gets its copy later, and it is checked
	// then whether the passwords fit to what it already contains.
	Error string `json:"error,omitempty"`
}

func commonChoices() ([]commonChoice, error) {
	configs, err := remoteConfigs()
	if err != nil {
		return nil, err
	}

	clouds := commonClouds(configs)
	choices := make([]commonChoice, len(clouds))
	var group sync.WaitGroup
	for i, cloud := range clouds {
		group.Go(func() {
			choices[i] = newCommonChoice(cloud, configs[cloud])
		})
	}
	group.Wait()
	sort.SliceStable(choices, func(i, j int) bool { return choices[i].Error == "" && choices[j].Error != "" })
	return choices, nil
}

// A cloud that doesn't respond is tried for about a minute, which is too long.
const choiceTimeout = 20 * time.Second

func newCommonChoice(cloud string, config remoteConfig) commonChoice {
	choice := commonChoice{Cloud: cloud, Encrypted: encryptsItself(config), Found: []string{}}
	type result struct {
		found []string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		found, err := foundFolders(cloud, choice.Encrypted)
		done <- result{found, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			choice.Error = friendly(r.err)
		} else {
			choice.Found = r.found
		}
	case <-time.After(choiceTimeout):
		choice.Error = "Ce cloud met trop de temps à répondre."
	}
	return choice
}

func (s *setup) commonChoices() ([]commonChoice, error) {
	end, err := s.begin()
	if err != nil {
		return nil, err
	}
	defer end()

	choices, err := commonChoices()
	s.choices, s.choicesTime = choices, time.Now()
	return choices, err
}

// What was found a moment ago, but the chosen cloud is always asked again.
// The other ones are also checked before they get their copy.
func (s *setup) currentChoices(cloud string, config remoteConfig) ([]commonChoice, error) {
	i := slices.IndexFunc(s.choices, func(choice commonChoice) bool { return choice.Cloud == cloud })
	if i < 0 || time.Since(s.choicesTime) > 10*time.Minute {
		return commonChoices()
	}
	s.choices[i] = newCommonChoice(cloud, config)
	return s.choices, nil
}

func (s *setup) startCommon(settings groupSettings, fresh bool) (*setupResult, error) {
	end, err := s.begin()
	if err != nil {
		return nil, err
	}
	defer end()

	s.forget()
	configs, err := remoteConfigs()
	if err != nil {
		return nil, err
	}
	if settings.Name == "" {
		settings.Name = commonName
	}
	if err := checkGroupName(configs, settings.Name); err != nil {
		return nil, err
	}
	cloud, rule := settings.Cloud, settings.rule(configs)
	choices, err := s.currentChoices(cloud, configs[cloud])
	if err != nil {
		return nil, err
	}

	found := false
	var occupied []string
	for _, choice := range choices {
		if choice.Cloud == cloud {
			if choice.Error != "" {
				s.forget()
				return nil, clearError(cloud + " ne répond pas : " + choice.Error)
			}
			found = true
		} else if !rule.allows(choice.Cloud) {
			continue
		}
		if !slices.Contains(choice.Found, settings.Name) || choice.Encrypted {
			continue
		}
		if s.existing == "" || choice.Cloud == cloud {
			s.existing = choice.Cloud
		}
		occupied = append(occupied, choice.Cloud)
	}
	if !found {
		s.forget()
		return nil, errNotFound
	}

	s.kind, s.cloud, s.settings = kindCommon, cloud, settings
	if fresh && s.existing != "" {
		s.existing, s.setAside = "", occupied
	}
	if s.existing != "" {
		return &setupResult{Existing: true}, nil
	}
	return s.newPasswords(), nil
}
