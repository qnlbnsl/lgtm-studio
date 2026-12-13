//go:build darwin || linux

package userkey

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"time"
)

type keyTool struct {
	path     string
	keychain bool
}

func systemTool() keyTool {
	if runtime.GOOS == "darwin" {
		return keyTool{path: "/usr/bin/security", keychain: true}
	}
	return keyTool{path: "/usr/bin/secret-tool"}
}

func load(ctx context.Context, _, id string) ([]byte, error) {
	return systemTool().lookup(ctx, id)
}

func save(ctx context.Context, _, id string, key []byte) error {
	return systemTool().store(ctx, id, key)
}

func (tool keyTool) unavailable() error {
	if tool.keychain {
		return errors.New("cannot access the local server key in Keychain. Unlock the original login keychain and retry")
	}
	return errors.New("cannot access the local server key in Secret Service. Install secret-tool and unlock the original desktop keyring, then retry")
}

func (tool keyTool) lookup(ctx context.Context, id string) ([]byte, error) {
	args := []string{"lookup", "service", service, "installation", id}
	if tool.keychain {
		args = []string{"find-generic-password", "-s", service, "-a", id, "-w"}
	}
	output := make(keyOutput, 0, 2*keySize+1)
	err := tool.run(ctx, args, nil, &output)
	defer clear(output)
	if err != nil {
		return nil, err
	}
	encoded := bytes.TrimSuffix(output, []byte("\n"))
	if len(encoded) != 2*keySize {
		return nil, errInvalid
	}
	key := make([]byte, keySize)
	if _, err := hex.Decode(key, encoded); err != nil {
		clear(key)
		return nil, errInvalid
	}
	return key, nil
}

// A lookup can return at most one hex key and a trailing newline.
type keyOutput []byte

func (out *keyOutput) Write(p []byte) (int, error) {
	if len(p) > cap(*out)-len(*out) {
		return 0, errInvalid
	}
	*out = append(*out, p...)
	return len(p), nil
}

func (tool keyTool) store(ctx context.Context, id string, key []byte) error {
	args := []string{"store", "--label=LGTM Studio local server", "service", service, "installation", id}
	var input []byte
	if tool.keychain {
		// Send exactly one command over a private pipe. Both substitutions are
		// hexadecimal, so neither can introduce another argument or command.
		args = []string{"-i"}
		input = []byte("add-generic-password -s " + service + " -a " + id + " -w ")
	}
	input = hex.AppendEncode(input, key)
	if tool.keychain {
		input = append(input, '\n')
	}
	defer clear(input)
	return tool.run(ctx, args, input, nil)
}

func (tool keyTool) run(ctx context.Context, args []string, input []byte, output io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool.path, args...)
	// Keep application passwords and diagnostic settings out of the helper.
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	for _, name := range []string{"HOME", "USER", "TMPDIR", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "DISPLAY", "WAYLAND_DISPLAY"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	cmd.Stdout = output
	// Never relay either helper's diagnostics to logs or the caller.
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return tool.unavailable()
	}
	return nil
}
