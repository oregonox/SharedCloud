// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"rcbridge"
)

// These are the same options as in the Android app, so that a configuration
// can be moved between both of them.
const (
	optHardBlocked     = "rsaf:hidden"
	optSoftBlocked     = "rsaf:soft_blocked"
	optCommon          = "rsaf:common"
	optCommonPassword  = "rsaf:common_password"
	optCommonPassword2 = "rsaf:common_password2"
	// The same for all common folders except for the first one, see common.go.
	optGroup     = "rsaf:group"
	optGroupRole = "rsaf:group_role"
	optGroupName = "rsaf:group_name"
	// These are only stored for the original.
	optCommonClouds   = "rsaf:common_clouds"
	optCommonDeleting = "rsaf:common_deleting"
	commonMain        = "main"
	commonCopy        = "copy"
)

// Called after every change.
var configChanged = func() {}

type params map[string]any

type remoteConfig map[string]string

// Call rclone. Errors never include the input, which may contain passwords.
func rpc(method string, input params, output any) error {
	data, err := json.Marshal(input)
	if err != nil {
		return err
	}

	result := rcbridge.RbRpcCall(method, string(data))
	if result.Status != 200 {
		var failure struct {
			Error string `json:"error"`
		}
		if json.Unmarshal([]byte(result.Output), &failure) != nil || failure.Error == "" {
			return fmt.Errorf("%s call failed with status %d", method, result.Status)
		}
		message, _, _ := strings.Cut(failure.Error, "\n")
		return errors.New(message)
	}
	if output == nil {
		return nil
	}
	return json.Unmarshal([]byte(result.Output), output)
}

func remoteConfigs() (map[string]remoteConfig, error) {
	configs := map[string]remoteConfig{}
	err := rpc("config/dump", params{}, &configs)
	return configs, err
}

// Passwords must be plain text and are obscured by rclone.
func createRemote(remote string, kind string, options remoteConfig) error {
	configs, err := remoteConfigs()
	if err != nil {
		return err
	} else if _, ok := configs[remote]; ok {
		return errExists
	}

	parameters := remoteConfig{optSoftBlocked: "true"}
	for key, value := range options {
		parameters[key] = value
	}
	err = rpc("config/create", params{
		"name":       remote,
		"type":       kind,
		"parameters": parameters,
		"opt":        params{"nonInteractive": true, "obscure": true},
	}, nil)
	configChanged()
	return err
}

func updateRemote(remote string, options remoteConfig) error {
	err := rpc("config/update", params{
		"name":       remote,
		"parameters": options,
		// Otherwise, this would start the authorization in the browser.
		"opt": params{"nonInteractive": true, "obscure": true},
	}, nil)

	// Encrypted folders may keep a reference to the old instance.
	rcbridge.RbCacheClearAll(false)
	configChanged()
	return err
}

func deleteRemote(remote string) error {
	err := rpc("config/delete", params{"name": remote}, nil)
	rcbridge.RbCacheClearRemote(remote+":", true)
	configChanged()
	return err
}

func copyRemote(from string, to string) error {
	rcbridge.RbConfigCopySection(from, to)

	var rbErr rcbridge.RbError
	if !rcbridge.RbConfigSave(&rbErr) {
		return rbErr.AsError()
	}
	configChanged()
	return nil
}

// Create a remote and delete it again if verify fails.
func createVerified(remote string, kind string, options remoteConfig, verify func() error) error {
	if err := createRemote(remote, kind, options); err != nil {
		if err != errExists {
			deleteRemote(remote)
		}
		return err
	}
	if err := verify(); err != nil {
		deleteRemote(remote)
		return err
	}
	return nil
}

// List the names in a folder. This fails if the folder does not exist.
func listNames(remote string) ([]string, error) {
	var output struct {
		List []struct{ Name string } `json:"list"`
	}
	err := rpc("operations/list", params{
		"fs":     remote,
		"remote": "",
		"opt":    params{"noModTime": true, "noMimeType": true},
	}, &output)
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, len(output.List))
	for _, item := range output.List {
		names = append(names, item.Name)
	}
	return names, nil
}

func makeRoot(remote string) error {
	return rpc("operations/mkdir", params{"fs": remote, "remote": ""}, nil)
}

func obscure(password string) (string, error) {
	if password == "" {
		return "", nil
	}
	var output struct {
		Obscured string `json:"obscured"`
	}
	err := rpc("core/obscure", params{"clear": password}, &output)
	return output.Obscured, err
}

func reveal(obscured string) (string, error) {
	if obscured == "" {
		return "", nil
	}
	var rbErr rcbridge.RbError
	result := rcbridge.RbPasswordReveal(obscured, &rbErr)
	if result == nil {
		return "", rbErr.AsError()
	}
	return result.PlainText, nil
}

type usage struct {
	Total *int64 `json:"total"`
	Used  *int64 `json:"used"`
	Free  *int64 `json:"free"`
}

func getUsage(remote string) (usage, error) {
	var result usage
	err := rpc("operations/about", params{"fs": remote + ":"}, &result)
	return result, err
}

// Give a remote another name and keep everything working that refers to it.
func renameRemote(from string, to string) error {
	if err := copyRemote(from, to); err != nil {
		return err
	}

	configs, err := remoteConfigs()
	if err != nil {
		return err
	}
	for remote, config := range configs {
		if target, path, ok := strings.Cut(config["remote"], ":"); ok && target == from {
			if err := updateRemote(remote, remoteConfig{"remote": to + ":" + path}); err != nil {
				return err
			}
		}
	}

	return deleteRemote(from)
}
