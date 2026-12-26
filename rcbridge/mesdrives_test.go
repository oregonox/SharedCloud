// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package rcbridge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config"
	"github.com/rclone/rclone/librclone/librclone"
)

const testToken = `{"access_token":"secret-token","token_type":"Bearer"}`

func TestCaptureStdout(t *testing.T) {
	orig := os.Stdout

	out, err := captureStdout(func() error {
		// Larger than the pipe buffer.
		fmt.Print(strings.Repeat("a", 1<<20))
		return nil
	})
	if err != nil || len(out) != 1<<20 {
		t.Fatalf("got %d bytes, err %v", len(out), err)
	}

	expected := errors.New("failed")
	if _, err = captureStdout(func() error { return expected }); err != expected {
		t.Fatalf("unexpected error: %v", err)
	}
	if os.Stdout != orig {
		t.Fatal("stdout was not restored")
	}
}

func TestExtractPaste(t *testing.T) {
	code, err := extractPaste("noise\n" + pasteStart + "\n" + testToken + "\n" + pasteEnd + "\n")
	if err != nil || code != testToken {
		t.Fatalf("got %q, %v", code, err)
	}
	for _, bad := range []string{"", pasteStart + "\nabc"} {
		if _, err := extractPaste(bad); err == nil {
			t.Fatalf("no error for %q", bad)
		}
	}
}

func TestSanitizeFilenError(t *testing.T) {
	err := sanitizeFilenError(errors.New(`url: Cannot unmarshal response {"apiKey":"secret"}`))
	if strings.Contains(err.Error(), "secret") {
		t.Fatalf("leaked: %v", err)
	}
	err = sanitizeFilenError(errors.New("response error: msg email_or_password_wrong"))
	if !strings.Contains(err.Error(), "email_or_password_wrong") {
		t.Fatalf("code was lost: %v", err)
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

		deadline := time.Now().Add(10 * time.Second)
		for {
			out, _ := librclone.RPC("config/oauthstatus", "{}")
			if strings.Contains(out, "http://127.0.0.1:53682/auth") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%q: authorization server did not start", args)
			}
			time.Sleep(20 * time.Millisecond)
		}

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
