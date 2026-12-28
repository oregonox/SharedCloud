// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// The rules for names are the same as in the Android app, except that Windows
// is even stricter.

const (
	tempPrefix = ".mesdrives-"
	tempSuffix = ".part"

	invalidLocalChars = "\"*/:<>?\\|"

	googleClientSuffix = ".apps.googleusercontent.com"
	passwordAlphabet   = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	passwordLength     = 32
	confirmLength      = 4
	testSuffix         = "-mesdrives-test"
	defaultVaultFolder = "Coffre"
)

var (
	// Windows still reserves the names of devices, whatever the extension is.
	reservedName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³]|conin\$|conout\$)\s*(\.|$)`)

	// Only what comes after /drive/. The other number in the URL is the account.
	kdriveURL = regexp.MustCompile(`/drive/([0-9]+)(?:[/?#]|$)`)
	digits    = regexp.MustCompile(`^[0-9]+$`)

	// These are started by Windows instead of being shown.
	programExtensions = map[string]bool{}
	textExtensions    = map[string]bool{}
	// SVG images are left out because they can contain scripts.
	imageTypes = map[string]string{
		"avif": "image/avif", "bmp": "image/bmp", "gif": "image/gif", "ico": "image/x-icon",
		"jfif": "image/jpeg", "jpeg": "image/jpeg", "jpg": "image/jpeg", "png": "image/png",
		"webp": "image/webp",
	}
)

func init() {
	for _, ext := range strings.Fields(`appinstaller application appref-ms appx appxbundle bat chm cmd
		com cpl diagcab dll exe gadget hta img inf ins iso jar jnlp js jse lnk msc msi msix msixbundle
		msp mst pif ps1 psm1 py pyw reg scf scr sct settingcontent-ms sys url vb vbe vbs vhd vhdx ws
		wsc wsf wsh xbap xll`) {
		programExtensions[ext] = true
	}
	for _, ext := range strings.Fields(`bat c cfg cmd conf cpp cs css csv go h htm html ini java js
		json kt log md properties ps1 py sh sql srt svg toml ts tsv txt vcf xml yaml yml`) {
		textExtensions[ext] = true
	}
}

func extension(name string) string {
	index := strings.LastIndexByte(name, '.')
	// Hidden files do not have an extension.
	if index <= 0 {
		return ""
	}
	return strings.ToLower(name[index+1:])
}

// Windows ignores dots and spaces at the end of a name.
func isProgram(name string) bool {
	return programExtensions[extension(strings.TrimRight(name, ". "))]
}

func isValidName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && name != "." && name != ".." &&
		!strings.ContainsFunc(name, func(r rune) bool { return r == '/' || unicode.IsControl(r) })
}

func isValidLocalName(name string) bool {
	return isValidName(name) && !strings.ContainsAny(name, invalidLocalChars) &&
		!strings.HasSuffix(name, ".") && !reservedName.MatchString(name)
}

// Replace what is allowed in clouds, but not on the device.
func toLocalName(name string) string {
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(invalidLocalChars, r) || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimRight(strings.TrimSpace(name), ". ")
	if name == "" {
		return "_"
	}
	if reservedName.MatchString(name) {
		return "_" + name
	}
	return name
}

func isTempName(name string) bool {
	return strings.HasPrefix(name, tempPrefix) && strings.HasSuffix(name, tempSuffix)
}

// Add a counter before the extension until the name is not taken.
func uniqueFileName(name string, isDir bool, taken func(string) bool) string {
	if !taken(name) {
		return name
	}

	base, suffix := name, ""
	if index := strings.LastIndexByte(name, '.'); index > 0 && !isDir {
		base, suffix = name[:index], name[index:]
	}
	for i := 1; ; i++ {
		if candidate := fmt.Sprintf("%s (%d)%s", base, i, suffix); !taken(candidate) {
			return candidate
		}
	}
}

func uniqueRemoteName(base string, existing map[string]remoteConfig) string {
	name := base
	for i := 2; ; i++ {
		if _, ok := existing[name]; !ok {
			return name
		}
		name = base + "-" + strconv.Itoa(i)
	}
}

// The address of a kDrive or just its number.
func extractKdriveID(text string) string {
	text = strings.TrimSpace(text)
	if digits.MatchString(text) {
		return text
	}
	if match := kdriveURL.FindStringSubmatch(text); match != nil {
		return match[1]
	}
	return ""
}

func isUnsafe(r rune) bool {
	return unicode.IsSpace(r) || r == '"' || r == 0
}

// Both are empty for the shared client or both are set for a personal client.
func isValidGoogleClient(id string, secret string) bool {
	if id == "" {
		return secret == ""
	}
	return strings.HasSuffix(id, googleClientSuffix) && !strings.ContainsFunc(id, isUnsafe) &&
		secret != "" && !strings.ContainsFunc(secret, isUnsafe)
}

func isValidFolder(folder string) bool {
	return isValidName(folder) && !strings.ContainsAny(folder, "/\\:\"")
}

func isValidAccountName(name string) bool {
	if name == "" {
		return true
	}
	runes := []rune(name)
	if len(runes) > 40 || len(runes) < 2 || name != strings.TrimSpace(name) ||
		!(unicode.IsLetter(runes[0]) || unicode.IsDigit(runes[0])) {
		return false
	}
	for _, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" _-.+@", r) {
			return false
		}
	}
	return true
}

func isSavedPassword(password string, last string) bool {
	return len(last) == confirmLength && strings.HasSuffix(password, last)
}

// Items are identified by a local path or a rclone path. Local paths always use
// normal slashes, so that both of them can be handled in the same way.

func isLocal(id string) bool {
	if strings.HasPrefix(id, "/") {
		return true
	}
	return len(id) >= 3 && id[1] == ':' && id[2] == '/' &&
		(id[0] >= 'a' && id[0] <= 'z' || id[0] >= 'A' && id[0] <= 'Z')
}

// Whether this is a whole cloud, a whole drive, or a network share.
func isRoot(id string) bool {
	if !isLocal(id) {
		return strings.HasSuffix(id, ":")
	}
	if share, ok := strings.CutPrefix(id, "//"); ok {
		return strings.Count(strings.Trim(share, "/"), "/") <= 1
	}
	return id == "/" || len(id) == 3 && id[1] == ':'
}

func remoteOf(id string) string {
	remote, _, _ := strings.Cut(id, ":")
	return remote
}

func childID(parent string, name string) string {
	if strings.HasSuffix(parent, ":") || strings.HasSuffix(parent, "/") {
		return parent + name
	}
	return parent + "/" + name
}

func parentID(id string) string {
	if isRoot(id) {
		return id
	}
	index := strings.LastIndexByte(id, '/')
	if isLocal(id) {
		if index == 0 || index == 2 && id[1] == ':' {
			return id[:index+1]
		}
		return id[:index]
	}
	if index < strings.IndexByte(id, ':') {
		return remoteOf(id) + ":"
	}
	return id[:index]
}

func nameOf(id string) string {
	if isRoot(id) {
		return id
	}
	if !isLocal(id) {
		_, id, _ = strings.Cut(id, ":")
	}
	return path.Base(id)
}

// Windows does not distinguish between uppercase and lowercase.
func sameID(a string, b string) bool {
	if isLocal(a) && isLocal(b) {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// Whether something is somewhere in a folder.
func isInside(id string, dir string) bool {
	if isLocal(id) != isLocal(dir) {
		return false
	}
	if isLocal(id) {
		id, dir = strings.ToLower(id), strings.ToLower(dir)
	}
	if id == dir {
		return false
	}
	return strings.HasPrefix(id, childID(dir, ""))
}
