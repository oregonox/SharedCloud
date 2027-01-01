// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCheckKeys(t *testing.T) {
	a := newTestApp(t, map[string]string{"Un": fakeCloud, "Safe": fakeSafe})
	create := func(method string, input any) (string, string, string) {
		step := a.mustCall(method, input).(map[string]any)
		first, second := step["password"].(string), step["password2"].(string)
		remote, _ := a.mustCall("setup.create", params{"password": last4(first), "password2": last4(second)}).(map[string]any)["remote"].(string)
		return remote, first, second
	}
	check := func(name, first, second string, want keysResult) {
		t.Helper()
		result := a.mustCall("vault.check", params{"name": name, "password": first, "password2": second})
		data, err := json.Marshal(result)
		a.noError(err)
		var got keysResult
		a.noError(json.Unmarshal(data, &got))
		expect(t, got, want)
		if len(data) > 60 {
			t.Error("a password was returned")
		}
	}

	name, first, second := create("setup.vault", params{"cloud": "Un", "folder": "Coffre"})
	check(name, first, second, keysResult{First: true, Second: true})
	check(name, " "+first+"\n", second+" ", keysResult{First: true, Second: true})
	check(name, second, first, keysResult{Swapped: true})
	check(name, first, second+"x", keysResult{First: true})
	check(name, "", second, keysResult{Second: true})
	check(name, strings.ToLower(first)+"A", "abcd", keysResult{})

	if _, message := a.call("vault.check", params{"name": "", "password": first}); message == "" {
		t.Error("there is no common folder")
	}
	// A cloud isn't an encrypted folder.
	if _, message := a.call("vault.check", params{"name": "Un", "password": ""}); message == "" {
		t.Error("there are no keys")
	}
}
