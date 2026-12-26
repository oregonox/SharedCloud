// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// Additions specific to MesDrives. They are kept out of rcbridge.go to make it
// easier to merge new versions of RSAF.
//
// Nothing in this file may log passwords, 2FA codes, tokens, or API keys.
package rcbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	filenSdk "github.com/FilenCloudDienste/filen-sdk-go/filen"
	filenClient "github.com/FilenCloudDienste/filen-sdk-go/filen/client"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config"
	"github.com/rclone/rclone/fs/config/configmap"
	"github.com/rclone/rclone/fs/fshttp"
	"golang.org/x/oauth2"
)

const (
	// The Filen API expects this placeholder when 2FA is disabled.
	filenNo2FA = "XXXXXX"

	// Same request as Infomaniak's own desktop client (GetDrivesListJob).
	kdriveListURL = "https://api.kdrive.infomaniak.com/2/drive/users/current/drives"

	requestTimeout = 60 * time.Second
)

type RbStringResult struct {
	Value string
}

// authorize does what `rclone authorize` does, except that the token is returned
// instead of being printed. Android sends everything that is printed to logcat.
//
// This is config.Authorize() without the parts that are only useful for the CLI.
// None of these parts are allowed to write to stdout.
func authorize(ctx context.Context, args []string) (string, error) {
	if len(args) < 1 || len(args) > 3 {
		return "", fmt.Errorf("invalid number of arguments: %d", len(args))
	}

	ctx, ci := fs.AddConfig(ctx)
	ci.AutoConfirm = true
	ctx = fs.ConfigOAuthOnly(ctx)

	ri, err := fs.Find(args[0])
	if err != nil {
		return "", err
	}
	if ri.Config == nil {
		return "", fmt.Errorf("can't authorize fs %q", args[0])
	}

	inM := configmap.Simple{
		config.ConfigAuthorize:     "true",
		config.ConfigAuthNoBrowser: "true",
	}
	switch len(args) {
	case 2:
		if err := inM.Decode(args[1]); err != nil {
			// The original error may contain parts of the blob.
			return "", errors.New("invalid authorize argument")
		}
	case 3:
		inM[config.ConfigClientID] = args[1]
		inM[config.ConfigClientSecret] = args[2]
	}

	// Name used for the temporary remote. Nothing is written to the config.
	const name = "**temp-fs**"

	m := fs.ConfigMap(ri.Prefix, ri.Options, name, inM)
	outM := configmap.Simple{}
	m.ClearSetters()
	m.AddSetter(outM)
	m.AddGetter(outM, configmap.PriorityNormal)

	in := fs.ConfigIn{}
	for {
		out, err := fs.BackendConfig(ctx, name, m, ri, configmap.Simple{}, in)
		if err != nil {
			return "", err
		}
		if out == nil {
			break
		}
		if out.Error != "" {
			return "", errors.New(out.Error)
		}

		in.State = out.State
		in.Result = out.Result
		if out.Option != nil {
			// Same as what AutoConfirm does. There is nobody to ask.
			value, isBool := out.Option.Default.(bool)
			if !isBool {
				return "", fmt.Errorf("unexpected question: %s", out.Option.Name)
			}
			in.Result = strconv.FormatBool(value)
		}
		if out.State == "" {
			break
		}
	}

	token := outM[config.ConfigToken]
	if token == "" {
		return "", errors.New("authorization did not return a token")
	}
	if len(args) == 2 {
		// If received a config blob, then return one.
		return outM.Encode()
	}
	return token, nil
}

// RbAuthorizeCapture obtains an OAuth token. This blocks until the user
// completes the authorization or until config/oauthstop is called.
func RbAuthorizeCapture(argsNullSep string, errOut *RbError) *RbStringResult {
	token, err := authorize(context.Background(), strings.Split(argsNullSep, "\x00"))
	if err != nil {
		assignError(errOut, err, syscall.EIO)
		return nil
	}

	return &RbStringResult{Value: token}
}

// The last word of the SDK's "response error: <message> <code>".
var filenErrorCode = regexp.MustCompile(`(?s)response error: .*?([a-z0-9_]{1,64})$`)

// sanitizeFilenError only keeps what is known to be harmless. The SDK's error
// messages may include request or response bodies.
func sanitizeFilenError(err error) error {
	var reqErr *filenClient.RequestError
	if errors.As(err, &reqErr) {
		// Only network errors, which do not include any body.
		var netErr *url.Error
		if errors.As(reqErr.UnderlyingError, &netErr) {
			return fmt.Errorf("filen: cannot send request: %w", netErr)
		}
	} else if match := filenErrorCode.FindStringSubmatch(err.Error()); match != nil {
		return fmt.Errorf("filen: response error: %s", match[1])
	}
	return errors.New("filen: unexpected response from server")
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
