// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"errors"
	"strings"
	"testing"
)

func check[T comparable](t *testing.T, f func(string) T, cases map[string]T) {
	t.Helper()
	for input, expected := range cases {
		if actual := f(input); actual != expected {
			t.Errorf("%q: got %v instead of %v", input, actual, expected)
		}
	}
}

func TestIDs(t *testing.T) {
	check(t, isLocal, map[string]bool{
		"C:/a": true, "c:/": true, "/a": true, "//server/share/a": true,
		"C:": false, "C:a": false, "Google Drive:": false, "Google Drive:C:/a": false, "é:/a": false,
	})
	check(t, isRoot, map[string]bool{
		"C:/": true, "/": true, "Cloud:": true, "//server/share": true, "//server/share/": true,
		"C:/a": false, "//server/share/a": false, "Cloud:a": false,
	})
	check(t, parentID, map[string]string{
		"C:/a": "C:/", "C:/a/b": "C:/a", "C:/": "C:/", "/a": "/", "/a/b": "/a",
		"//server/share/a": "//server/share", "//server/share": "//server/share",
		"Cloud:a": "Cloud:", "Cloud:a/b": "Cloud:a", "Cloud:": "Cloud:", "Cloud:a:b": "Cloud:",
	})
	check(t, nameOf, map[string]string{"C:/a/b.txt": "b.txt", "Cloud:a": "a", "Cloud:a/b:c": "b:c"})
	if !isInside("C:/A/b", "c:/a") || isInside("C:/ab", "C:/a") || isInside("C:/a", "C:/a") ||
		!isInside("Cloud:a", "Cloud:") || isInside("Cloud:A/b", "Cloud:a") || isInside("Cloud:a", "C:/") {
		t.Error("isInside")
	}
}

func TestNames(t *testing.T) {
	check(t, toLocalName, map[string]string{
		"a.txt": "a.txt", "a:b?.txt": "a_b_.txt", "fin. ": "fin", "...": "_", "CON": "_CON", "nul.txt": "_nul.txt",
		`..\..\evil.exe`: ".._.._evil.exe", "é": "é", "a\nb": "a_b", "": "_",
	})
	check(t, isValidLocalName, map[string]bool{
		"a.txt": true, "été 2026": true, ".git": true, "a:b": false, "a\\b": false, "a/b": false, "..": false,
		"com1": false, "a.": false, " a": false, "": false, "a|b": false,
	})
	check(t, isProgram, map[string]bool{
		"a.exe": true, "a.EXE": true, "a.pdf.exe": true, "a.exe. ": true, "a.lnk": true, "a.bat": true, "a.js": true,
		"a.pdf": false, "exe": false, "a.docx": false,
	})
	taken := map[string]bool{"a.txt": true, "a (1).txt": true, "b.c": true}
	unique := func(isDir bool) func(string) string {
		return func(name string) string {
			return uniqueFileName(name, isDir, func(name string) bool { return taken[name] })
		}
	}
	check(t, unique(false), map[string]string{"a.txt": "a (2).txt", "c": "c"})
	check(t, unique(true), map[string]string{"b.c": "b.c (1)"})
}

func TestSetupRules(t *testing.T) {
	check(t, extractKdriveID, map[string]string{
		"123456": "123456", "https://kdrive.infomaniak.com/app/drive/123456/files/7": "123456",
		"https://ksuite.infomaniak.com/99999/kdrive/app/drive/123456/files": "123456",
		"https://kdrive.infomaniak.com/":                                    "", "": "",
	})
	check(t, isValidAccountName, map[string]bool{
		"": true, "Google Drive 2": true, "moi@exemple.fr": true, "C": false, "a:b": false, " a": false, "-ab": false, "a/b": false,
	})
	if !isValidGoogleClient("", "") || isValidGoogleClient("", "a") || isValidGoogleClient("a", "b") ||
		!isValidGoogleClient("a.apps.googleusercontent.com", "b") || isValidGoogleClient("a.apps.googleusercontent.com", "") {
		t.Error("isValidGoogleClient")
	}
}

func TestText(t *testing.T) {
	check(t, func(s string) string { return decodeText([]byte(s)) }, map[string]string{
		"é": "é", "\ufeffa": "a", "\xe9t\xe9 \x80": "été €", "\xff\xfea\x00\xe9\x00": "aé", "\xfe\xff\x00a": "a",
	})
}

func TestFriendly(t *testing.T) {
	if friendly(nil) != "" {
		t.Error("message without error")
	}
	if text := friendly(errors.New("invalid_grant")); !strings.Contains(text, "reconnect") {
		t.Error(text)
	}
}
