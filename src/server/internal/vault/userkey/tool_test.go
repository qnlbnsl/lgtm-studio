//go:build darwin || linux

package userkey

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixtureTool(t *testing.T, keychain bool, script string) keyTool {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return keyTool{path: path, keychain: keychain}
}

func TestPlatformCommandsUsePrivatePipes(t *testing.T) {
	// Serial. The test changes the process environment.
	t.Setenv("LGTM_WEB_PASSWORD", "synthetic password")
	key := bytes.Repeat([]byte{0, '\n', '\'', 255}, 8)
	encoded := hex.EncodeToString(key)
	for _, test := range []struct {
		name, store, lookup, stdin, stdout string
		keychain                           bool
	}{
		{
			"Keychain", "-i", "find-generic-password -s " + service + " -a " + testID + " -w",
			"add-generic-password -s " + service + " -a " + testID + " -w " + encoded + "\n", encoded + "\n", true,
		},
		{
			"SecretService", "store --label=LGTM Studio local server service " + service + " installation " + testID,
			"lookup service " + service + " installation " + testID, encoded, encoded, false,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Serial. The test changes the process environment.
			// Preserve any final newline while checking the helper's entire input.
			tool := fixtureTool(t, test.keychain, `
test -z "${LGTM_WEB_PASSWORD-}"
case "$*" in
	'`+test.store+`') test "$(cat; printf .)" = '`+test.stdin+`.' ;;
	'`+test.lookup+`') test "$(cat; printf .)" = .; printf '%s' '`+test.stdout+`' ;;
	*) exit 1 ;;
esac`)
			if err := tool.store(t.Context(), testID, key); err != nil {
				t.Fatal(err)
			}
			got, err := tool.lookup(t.Context(), testID)
			if err != nil || !bytes.Equal(got, key) {
				t.Fatalf("failed to decode the synthetic key: %v", err)
			}
		})
	}
}

func TestToolFailureIsPrivate(t *testing.T) {
	const script = "cat >&2; echo private >&2; echo private; exit 1"
	tools := []keyTool{fixtureTool(t, true, script), fixtureTool(t, false, script)}
	t.Parallel()
	for _, tool := range tools {
		key := bytes.Repeat([]byte{0xfd}, keySize)
		err := tool.store(t.Context(), testID, key)
		if err == nil || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), hex.EncodeToString(key)) {
			t.Fatal("helper failure was ignored or its diagnostics escaped")
		}
		if got, err := tool.lookup(t.Context(), testID); got != nil || err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("failed lookup returned data or diagnostics")
		}
	}
}

func TestToolRejectsMalformedKeys(t *testing.T) {
	var tools []keyTool
	for _, output := range []string{"", strings.Repeat("0", 63), strings.Repeat("g", 64), strings.Repeat("0", 65), strings.Repeat("0", 8192)} {
		tools = append(tools, fixtureTool(t, false, "printf '%s' '"+output+"'"))
	}
	t.Parallel()
	for _, tool := range tools {
		if got, err := tool.lookup(t.Context(), testID); got != nil || err == nil {
			t.Fatal("accepted a malformed key")
		}
	}
}

func TestLookupDistinguishesMissingKeyFromUnavailableProvider(t *testing.T) {
	// Finish writing the executables before parallel lookups can fork and inherit a writable descriptor.
	tests := []struct {
		name    string
		tool    keyTool
		missing bool
	}{
		{"ambiguous Secret Service result", fixtureTool(t, false, "exit 1"), false},
		{"no Keychain match", fixtureTool(t, true, "echo missing >&2; exit 44"), true},
		{"locked Secret Service", fixtureTool(t, false, "echo locked >&2; exit 1"), false},
		{"locked Keychain", fixtureTool(t, true, "exit 1"), false},
		{"failed lookup with output", fixtureTool(t, false, "echo malformed; exit 1"), false},
		{"failed lookup with oversized output", fixtureTool(t, false, "echo "+strings.Repeat("0", 128)+"; exit 1"), false},
		{"unrecognized failure", fixtureTool(t, false, "exit 2"), false},
	}
	t.Parallel()
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			key, err := test.tool.lookup(t.Context(), testID)
			if err == nil || key != nil || errors.Is(err, os.ErrNotExist) != test.missing {
				t.Fatalf("Incorrect lookup result: %v", err)
			}
		})
	}
	missingTool := keyTool{path: filepath.Join(t.TempDir(), "absent")}
	if _, err := missingTool.lookup(t.Context(), testID); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatal("A missing executable must not count as a missing key.")
	}
}

func TestLookupRequiresConfirmedAbsenceAfterSilentFailure(t *testing.T) {
	// Serial. The test changes the process environment.
	t.Setenv("LGTM_WEB_PASSWORD", "synthetic password")
	for _, test := range []struct {
		name, reply string
		missing     bool
	}{
		{"absent", "echo 'aoao 0 0'", true},
		{"dismissed unlock", "echo 'aoao 0 1 \"/locked\"'", false},
		{"unlocked item", "echo 'aoao 1 \"/item\" 0'", false},
		{"truncated", "echo 'aoao 0'", false},
		{"extra output", "echo 'aoao 0 0'; echo private", false},
		{"diagnostic", "echo private >&2; echo 'aoao 0 0'", false},
		{"failed query", "echo 'aoao 0 0'; exit 1", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Serial. The test changes the process environment.
			tool := fixtureTool(t, false, "exit 1")
			tool.busctl = fixtureTool(t, false, `
test -z "${LGTM_WEB_PASSWORD-}"
test "$(cat; printf .)" = .
test "$*" = '--user --no-pager call org.freedesktop.secrets /org/freedesktop/secrets org.freedesktop.Secret.Service SearchItems a{ss} 2 service `+service+` installation `+testID+`'
`+test.reply).path
			key, err := tool.lookup(t.Context(), testID)
			if err == nil || key != nil || (err == os.ErrNotExist) != test.missing || strings.Contains(err.Error(), "private") {
				t.Fatalf("Unexpected lookup result: %v", err)
			}
		})
	}
}
