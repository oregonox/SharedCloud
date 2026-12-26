// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// Additions specific to MesDrives. They are kept out of rcbridge.go to make it
// easier to merge new versions of RSAF.
//
// Nothing in this file may log passwords, 2FA codes, tokens, or API keys.
package rcbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"

	filenSdk "github.com/FilenCloudDienste/filen-sdk-go/filen"
	"github.com/rclone/rclone/fs/config"
	"github.com/rclone/rclone/fs/fshttp"
	"golang.org/x/oauth2"
)

const (
	pasteStart = "Paste the following into your remote machine --->"
	pasteEnd   = "<---End paste"

	// The Filen API expects this placeholder when 2FA is disabled.
	filenNo2FA = "XXXXXX"

	// Same request as Infomaniak's own desktop client (GetDrivesListJob).
	kdriveListURL = "https://api.kdrive.infomaniak.com/2/drive/users/current/drives"

	requestTimeout = 60 * time.Second
)

type RbStringResult struct {
	Value string
}

func extractPaste(output string) (string, error) {
	_, rest, ok := strings.Cut(output, pasteStart)
	if !ok {
		return "", errors.New("authorization did not return a token")
	}
	code, _, ok := strings.Cut(rest, pasteEnd)
	if !ok {
		return "", errors.New("authorization returned a truncated token")
	}
	return strings.TrimSpace(code), nil
}

// captureStdout runs block and returns what it printed to stdout. The output
// never reaches the original stdout, which is logcat on Android.
func captureStdout(block func() error) (string, error) {
	stdoutHijackLock.Lock()
	defer stdoutHijackLock.Unlock()

	reader, writer, err := os.Pipe()
	if err != nil {
		return "", err
	}
	defer reader.Close()

	var buf bytes.Buffer
	done := make(chan error, 1)
	go func() {
		_, err := io.Copy(&buf, reader)
		done <- err
	}()

	blockErr := func() error {
		origStdout := os.Stdout
		os.Stdout = writer
		defer func() {
			os.Stdout = origStdout
			writer.Close()
		}()
		return block()
	}()

	if err := <-done; blockErr == nil && err != nil {
		return "", err
	}
	return buf.String(), blockErr
}

// RbAuthorizeCapture does what `rclone authorize` does and directly returns the
// token. Unlike with the CLI command, the token is never printed, so it can't
// end up in logcat. This blocks until the user completes the authorization or
// until config/oauthstop is called.
func RbAuthorizeCapture(argsNullSep string, errOut *RbError) *RbStringResult {
	args := strings.Split(argsNullSep, "\x00")

	output, err := captureStdout(func() error {
		return config.Authorize(context.Background(), args, true, "")
	})
	if err == nil {
		output, err = extractPaste(output)
	}
	if err != nil {
		assignError(errOut, err, syscall.EIO)
		return nil
	}

	return &RbStringResult{Value: output}
}

// sanitizeFilenError drops the parts of the SDK's error messages that may
// include request or response bodies.
func sanitizeFilenError(err error) error {
	msg := err.Error()
	for _, marker := range []string{"Cannot unmarshal", "No data in response"} {
		if idx := strings.Index(msg, marker); idx >= 0 {
			return errors.New(msg[:idx] + "unexpected response from server")
		}
	}
	return errors.New(msg)
}

// RbFilenLogin logs into Filen and returns the account's API key. The 2FA code
// is only used for this request and is not stored anywhere.
func RbFilenLogin(email string, password string, twoFactorCode string, errOut *RbError) (result *RbStringResult) {
	defer func() {
		// The SDK panics for unknown authentication versions.
		if r := recover(); r != nil {
			assignError(errOut, errors.New("filen: unsupported account type"), syscall.ENOSYS)
			result = nil
		}
	}()

	if twoFactorCode == "" {
		twoFactorCode = filenNo2FA
	}

	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	client, err := filenSdk.New(ctx, email, password, twoFactorCode)
	if err != nil {
		assignError(errOut, sanitizeFilenError(err), syscall.EIO)
		return nil
	}

	return &RbStringResult{Value: client.Client.APIKey}
}

type RbKdriveDrive struct {
	Id   string
	Name string
}

type RbKdriveDriveList struct {
	drives []*RbKdriveDrive
}

func (list *RbKdriveDriveList) Get(index int) *RbKdriveDrive {
	return list.drives[index]
}

func (list *RbKdriveDriveList) Size() int {
	return len(list.drives)
}

func parseKdriveDrives(body []byte) ([]*RbKdriveDrive, error) {
	var response struct {
		Data []struct {
			DriveID   json.Number `json:"drive_id"`
			DriveName string      `json:"drive_name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, errors.New("kdrive: unexpected response from server")
	}

	var drives []*RbKdriveDrive
	for _, item := range response.Data {
		if item.DriveID != "" {
			drives = append(drives, &RbKdriveDrive{Id: item.DriveID.String(), Name: item.DriveName})
		}
	}
	return drives, nil
}

func listKdriveDrives(ctx context.Context, listURL string, tokenJSON string) ([]*RbKdriveDrive, error) {
	var token oauth2.Token
	if err := json.Unmarshal([]byte(tokenJSON), &token); err != nil || token.AccessToken == "" {
		return nil, errors.New("kdrive: invalid token")
	}

	query := url.Values{"roles[]": {"admin", "user"}, "with": {"drive"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL+"?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	token.SetAuthHeader(req)

	resp, err := fshttp.NewClient(ctx).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("kdrive: HTTP error %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	return parseKdriveDrives(body)
}

// RbKdriveListDrives lists the kDrives that the account can access. The token is
// the JSON blob returned by RbAuthorizeCapture.
func RbKdriveListDrives(tokenJSON string, errOut *RbError) *RbKdriveDriveList {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	drives, err := listKdriveDrives(ctx, kdriveListURL, tokenJSON)
	if err != nil {
		assignError(errOut, err, syscall.EIO)
		return nil
	}

	return &RbKdriveDriveList{drives: drives}
}
