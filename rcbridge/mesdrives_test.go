// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package rcbridge

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	goSync "sync"
	"testing"
	"time"

	filenClient "github.com/FilenCloudDienste/filen-sdk-go/filen/client"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config"
	"github.com/rclone/rclone/fs/config/configmap"
	"github.com/rclone/rclone/lib/oauthutil"
	"github.com/rclone/rclone/librclone/librclone"
)

const testToken = `{"access_token":"secret-token","token_type":"Bearer"}`

func TestSanitizeFilenError(t *testing.T) {
	for _, leaky := range []error{
		errors.New(`url: Cannot unmarshal response {"apiKey":"secret"}`),
		errors.New(`No data in response ApiResponse{data: secret}`),
		errors.New("something new: secret"),
		fmt.Errorf("failed to log in: %w", &filenClient.RequestError{Message: "body: secret"}),
	} {
		if err := sanitizeFilenError(leaky); strings.Contains(err.Error(), "secret") {
			t.Errorf("leaked: %v", err)
		}
	}

	err := sanitizeFilenError(errors.New("loginV2: response error: Wrong email. email_or_password_wrong"))
	if !strings.HasSuffix(err.Error(), "response error: email_or_password_wrong") {
		t.Errorf("code was lost: %v", err)
	}

	_, netErr := http.Get("http://127.0.0.1:1/")
	err = sanitizeFilenError(fmt.Errorf("a: %w", &filenClient.RequestError{
		Message: "Cannot send request", UnderlyingError: netErr,
	}))
	if !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("network error was lost: %v", err)
	}
}

func TestListKdriveDrives(t *testing.T) {
	status, body := http.StatusOK, ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			t.Errorf("bad authorization header")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	body = `{"result":"success","data":[{"id":7,"drive_id":123456,"drive_name":"Perso"}]}`
	drives, err := listKdriveDrives(context.Background(), server.URL, testToken)
	if err != nil || len(drives) != 1 || drives[0].Id != "123456" || drives[0].Name != "Perso" {
		t.Fatalf("got %v, %v", drives, err)
	}

	status = http.StatusForbidden
	if _, err = listKdriveDrives(context.Background(), server.URL, testToken); err == nil ||
		strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err = listKdriveDrives(context.Background(), server.URL, "secret-garbage"); err == nil ||
		strings.Contains(err.Error(), "secret-garbage") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func waitForAuthURL(t *testing.T) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		out, _ := librclone.RPC("config/oauthstatus", "{}")
		if _, rest, ok := strings.Cut(out, `"authUrl": "`); ok {
			url, _, _ := strings.Cut(rest, `"`)
			return url
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("authorization server did not start")
	return ""
}

// Go through a complete authorization with a fake cloud.
func TestAuthorizeReturnsToken(t *testing.T) {
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			query := r.URL.Query()
			http.Redirect(w, r, query.Get("redirect_uri")+"?code=good-code&state="+
				query.Get("state"), http.StatusFound)
		case "/token":
			if r.FormValue("code") != "good-code" {
				t.Errorf("bad code")
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"access-ok","refresh_token":"refresh-ok",
				"token_type":"Bearer","expires_in":3600}`))
		}
	}))
	defer cloud.Close()

	fs.Register(&fs.RegInfo{
		Name: "fakecloud",
		Config: func(context.Context, string, configmap.Mapper, fs.ConfigIn) (*fs.ConfigOut, error) {
			return oauthutil.ConfigOut("", &oauthutil.Options{OAuth2Config: &oauthutil.Config{
				ClientID:    "id",
				AuthURL:     cloud.URL + "/login",
				TokenURL:    cloud.URL + "/token",
				RedirectURL: oauthutil.RedirectURL,
			}})
		},
		Options: oauthutil.SharedOptions,
	})

	// Everything that is printed ends up in logcat.
	origStdout := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	defer func() { os.Stdout = origStdout }()

	var rbErr RbError
	done := make(chan *RbStringResult, 1)
	go func() { done <- RbAuthorizeCapture("fakecloud", &rbErr) }()

	resp, err := http.Get(waitForAuthURL(t))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	result := <-done
	if result == nil {
		t.Fatal(rbErr.Msg)
	}
	for _, expected := range []string{"access-ok", "refresh-ok"} {
		if !strings.Contains(result.Value, expected) {
			t.Errorf("%s is missing", expected)
		}
	}

	writer.Close()
	var printed bytes.Buffer
	_, _ = printed.ReadFrom(reader)
	if printed.Len() != 0 {
		t.Errorf("something was printed: %d bytes", printed.Len())
	}
}

// Every guided provider must reach the browser step without asking any question
// and must be cancellable.
func TestAuthorizeReachesBrowserStep(t *testing.T) {
	for _, args := range []string{"drive", "drive\x00id\x00secret", "kdrive"} {
		done := make(chan string, 1)
		go func() {
			var rbErr RbError
			if RbAuthorizeCapture(args, &rbErr) != nil {
				done <- "unexpected token"
			} else {
				done <- rbErr.Msg
			}
		}()

		waitForAuthURL(t)

		librclone.RPC("config/oauthstop", "{}")
		if msg := <-done; !strings.Contains(msg, "cancelled") {
			t.Fatalf("%q: %s", args, msg)
		}
	}
}

func rpc(t *testing.T, method string, input string) string {
	t.Helper()
	out, status := librclone.RPC(method, input)
	if status != 200 {
		t.Fatalf("%s: %s", method, out)
	}
	return out
}

// The wizard creates remotes with a single config/create call. Make sure that
// this saves everything and that the vault is a stock crypt remote.
func TestCreateRemotes(t *testing.T) {
	dir := t.TempDir()
	if err := config.SetConfigPath(dir + "/rclone.conf"); err != nil {
		t.Fatal(err)
	}

	const opt = `"opt":{"nonInteractive":true,"obscure":true}`
	rpc(t, "config/create", `{"name":"GoogleDrive","type":"drive","parameters":{"scope":"drive",
		"token":"{\"access_token\":\"x\"}","rsaf:soft_blocked":"true"},`+opt+`}`)
	rpc(t, "config/create", `{"name":"kDrive","type":"kdrive","parameters":{"drive_id":"123",
		"token":"{\"access_token\":\"x\"}"},`+opt+`}`)
	rpc(t, "config/create", `{"name":"Filen","type":"filen","parameters":{"email":"a@b.c",
		"password":"p","api_key":"k"},`+opt+`}`)
	for remote, keys := range map[string][]string{
		"GoogleDrive": {"token", "scope", "rsaf:soft_blocked"},
		"kDrive":      {"token", "drive_id"},
		"Filen":       {"email", "password", "api_key"},
	} {
		for _, key := range keys {
			if v, ok := config.Data().GetValue(remote, key); !ok || v == "" {
				t.Errorf("%s: %s was not saved", remote, key)
			}
		}
	}

	base := dir + "/Coffre"
	create := func(name string, password string) {
		rpc(t, "config/create", fmt.Sprintf(`{"name":%q,"type":"crypt","parameters":{"remote":%q,
			"password":%q,"password2":"salt"},%s}`, name, base, password, opt))
	}
	create("Coffre-Test", "good")
	rpc(t, "operations/mkdir", `{"fs":"Coffre-Test:","remote":""}`)
	rpc(t, "operations/mkdir", `{"fs":"Coffre-Test:","remote":"visible"}`)

	entries, err := os.ReadDir(base)
	if err != nil || len(entries) != 1 || entries[0].Name() == "visible" {
		t.Fatalf("names are not encrypted: %v, %v", entries, err)
	}
	for _, key := range config.Data().GetKeyList("Coffre-Test") {
		switch key {
		case "type", "remote", "password", "password2":
		default:
			t.Errorf("non-default crypt option: %s", key)
		}
	}

	// This is how the wizard detects that existing passwords are wrong.
	create("Coffre-Faux", "bad")
	if out := rpc(t, "operations/list", `{"fs":"Coffre-Faux:","remote":""}`); strings.Contains(out, "Name") {
		t.Fatalf("wrong password was not detected: %s", out)
	}
	if out := rpc(t, "operations/list", `{"fs":"Coffre-Test:","remote":""}`); !strings.Contains(out, "visible") {
		t.Fatalf("right password does not work: %s", out)
	}
}

// Debug logs include the parameters of RPC calls, and thus passwords.
func TestLogVerbosityNeverReachesDebug(t *testing.T) {
	for verbosity := range 5 {
		RbSetLogVerbosity(verbosity)
		if level := fs.GetConfig(context.Background()).LogLevel; level >= fs.LogLevelDebug {
			t.Fatalf("verbosity %d enables debug logs", verbosity)
		}
	}
}

// Backends save refreshed tokens at any time, including during an import or
// export. That must never end up in the wrong file or be lost.
func TestImportExportWhileSaving(t *testing.T) {
	fs.GetConfig(context.Background()).AskPassword = false

	dir := t.TempDir()
	own := configLocation{dir + "/rclone.conf", "own"}
	if err := own.use(); err != nil {
		t.Fatal(err)
	}
	defer config.ClearConfigPassword()
	installConfigStorage()
	if err := config.Data().Load(); err != config.ErrorConfigFileNotFound {
		t.Fatal(err)
	}
	config.Data().SetValue("cloud", "type", "drive")
	if err := config.Data().Save(); err != nil {
		t.Fatal(err)
	}

	readBack := func(location configLocation, key string) string {
		t.Helper()
		storage := &lockedStorage{inner: configStorage.inner}
		value := ""
		if err := withLocation(location, own, func() error {
			if err := storage.Load(); err != nil {
				return err
			}
			value, _ = storage.GetValue("cloud", key)
			return nil
		}); err != nil {
			t.Fatalf("%s: %v", location.path, err)
		}
		return value
	}

	var rbErr RbError
	var wg goSync.WaitGroup
	const writes = 60
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range writes {
			config.Data().SetValue("cloud", "token", strconv.Itoa(i))
			if err := config.Data().Save(); err != nil {
				t.Error(err)
			}
		}
	}()
	for i := range 20 {
		path := fmt.Sprintf("%s/export%d.conf", dir, i)
		if !RbConfigExport(path, "other", own.path, own.password, &rbErr) {
			t.Fatal(rbErr.Msg)
		}
		if RbConfigImport(path, "wrong", own.path, own.password, &rbErr) {
			t.Fatal("wrong password was accepted")
		}
		// The app relies on this message.
		if !strings.Contains(rbErr.Msg, "not allowed to ask for password") {
			t.Fatal(rbErr.Msg)
		}
	}
	wg.Wait()

	if token := readBack(own, "token"); token != strconv.Itoa(writes-1) {
		t.Fatalf("last token was lost: %q", token)
	}
	for i := range 20 {
		if value := readBack(configLocation{fmt.Sprintf("%s/export%d.conf", dir, i), "other"}, "type"); value != "drive" {
			t.Fatalf("bad export: %q", value)
		}
	}

	// Import something that needs to be migrated.
	path := dir + "/import.conf"
	if err := os.WriteFile(path, []byte("[cloud]\ntype = kdrive\n`rsaf:vfs_caching` = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !RbConfigImport(path, "", own.path, own.password, &rbErr) {
		t.Fatal(rbErr.Msg)
	}
	if value, _ := config.Data().GetValue("cloud", "type"); value != "kdrive" {
		t.Fatalf("not imported: %q", value)
	}
	if value := readBack(own, "rsaf:vfs:vfs_cache_mode"); value != "off" {
		t.Fatalf("not migrated: %q", value)
	}
	if data, err := os.ReadFile(own.path); err != nil || bytes.Contains(data, []byte("kdrive")) {
		t.Fatalf("config is not encrypted: %v", err)
	}
}

// Locking the app deletes local copies, but must never lose pending changes.
func TestCacheClearIdle(t *testing.T) {
	dir := t.TempDir()
	if err := config.SetConfigPath(dir + "/rclone.conf"); err != nil {
		t.Fatal(err)
	}
	if err := config.SetCacheDir(dir + "/cache"); err != nil {
		t.Fatal(err)
	}
	rpc(t, "config/create", fmt.Sprintf(`{"name":"idle","type":"alias","parameters":{"remote":%q,
		"rsaf:vfs:vfs_cache_mode":"writes"},"opt":{"nonInteractive":true}}`, dir+"/files"))

	var rbErr RbError
	file := RbDocOpen("idle:a.txt", os.O_CREATE|os.O_WRONLY, 0o600, &rbErr)
	if file == nil {
		t.Fatal(rbErr.Msg)
	}
	if file.WriteAt([]byte("hello"), 5, 0, &rbErr) != 5 {
		t.Fatal(rbErr.Msg)
	}

	// Closing another file twice must not hide that this one is still open.
	other := RbDocOpen("idle:b.txt", os.O_CREATE|os.O_WRONLY, 0o600, &rbErr)
	if other == nil {
		t.Fatal(rbErr.Msg)
	}
	other.Close(nil)
	other.Close(nil)
	if !hasOpenFiles(file.vfs) {
		t.Fatal("open file was forgotten")
	}

	if !RbCacheClearIdle() {
		t.Fatal("open file was ignored")
	}
	if !file.Close(&rbErr) {
		t.Fatal(rbErr.Msg)
	}

	deadline := time.Now().Add(10 * time.Second)
	for RbCacheClearIdle() {
		if time.Now().After(deadline) {
			t.Fatal("cache is never idle")
		}
		time.Sleep(20 * time.Millisecond)
	}

	if data, err := os.ReadFile(dir + "/files/a.txt"); err != nil || string(data) != "hello" {
		t.Fatalf("file was lost: %q, %v", data, err)
	}
	if entries, _ := os.ReadDir(dir + "/cache/vfs/idle"); len(entries) != 0 {
		t.Fatalf("local copies are still there: %v", entries)
	}
	if len(openFiles) != 0 {
		t.Fatal("open files are not tracked properly")
	}

	// It must still be usable afterwards.
	if entry := RbDocStat("idle:a.txt", &rbErr); entry == nil || entry.Size != 5 {
		t.Fatalf("remote is broken: %v", rbErr.Msg)
	}
	RbCacheClearIdle()
}

func TestParsePemCertsKeepsValidOnes(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	defer server.Close()

	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("garbage")})
	data = append(data, pem.EncodeToMemory(&pem.Block{
		Type: "CERTIFICATE", Bytes: server.Certificate().Raw,
	})...)

	certs, err := parsePemCerts(data)
	if len(certs) != 1 || err == nil {
		t.Fatalf("got %d certificates, %v", len(certs), err)
	}
}

// Only the certificates that come with Android are trusted, minus the ones that
// the user has disabled.
func TestAddedCertificatesAreNotTrusted(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANDROID_ROOT", dir+"/system")
	t.Setenv("ANDROID_DATA", dir+"/data")
	systemDir := dir + "/system/etc/security/cacerts"
	userDir := fmt.Sprintf("%s/data/misc/user/%d", dir, os.Getuid()/100_000)

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()

	write := func(dir string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir+"/12345678.0", server.Certificate().Raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	connect := func() error {
		client := http.Client{Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: generateTrustStorePool()},
		}}
		defer client.CloseIdleConnections()
		resp, err := client.Get(server.URL)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}

	write(userDir + "/cacerts-added")
	// The app relies on this message.
	if err := connect(); err == nil || !strings.Contains(err.Error(), "certificate signed by unknown authority") {
		t.Fatalf("added certificate is trusted: %v", err)
	}

	write(systemDir)
	if err := connect(); err != nil {
		t.Fatalf("system certificate is not trusted: %v", err)
	}

	write(userDir + "/cacerts-removed")
	if err := connect(); err == nil {
		t.Fatal("disabled certificate is trusted")
	}
}
