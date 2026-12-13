//go:build darwin || linux

package userkey

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"time"
)

type keyTool struct {
	path     string
	busctl   string
	keychain bool
}

func systemTool() keyTool {
	if runtime.GOOS == "darwin" {
		return keyTool{path: "/usr/bin/security", keychain: true}
	}
	return keyTool{path: "/usr/bin/secret-tool", busctl: "/usr/bin/busctl"}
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
	err := tool.run(ctx, args, nil, &output, id)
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
	if remaining := cap(*out) - len(*out); len(p) > remaining {
		// A nonzero exit can hide the write error. Keep the bounded
		// prefix so oversized output can never count as a silent miss.
		*out = append(*out, p[:remaining]...)
		return remaining, errInvalid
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
	return tool.run(ctx, args, input, nil, "")
}

// Record whether the helper complained without retaining its diagnostics.
type diagnosticSeen bool

func (seen *diagnosticSeen) Write(p []byte) (int, error) {
	*seen = true
	return len(p), nil
}

func helperCommand(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	// Keep application passwords and diagnostic settings out of the helper.
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	for _, name := range []string{"HOME", "USER", "TMPDIR", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "DISPLAY", "WAYLAND_DISPLAY"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	return cmd
}

// A dismissed unlock and an absent item can both produce a silent exit 1.
// SearchItems returns separate unlocked and locked object paths without
// reading secrets or asking for another unlock. Require both lists empty.
func (tool keyTool) confirmedMissing(ctx context.Context, id string) bool {
	if tool.busctl == "" {
		return false
	}
	cmd := helperCommand(ctx, tool.busctl, "--user", "--no-pager", "call",
		"org.freedesktop.secrets", "/org/freedesktop/secrets",
		"org.freedesktop.Secret.Service", "SearchItems", "a{ss}", "2",
		"service", service, "installation", id)
	const empty = "aoao 0 0\n"
	output := make(keyOutput, 0, len(empty)+1)
	var diagnostic diagnosticSeen
	cmd.Stdout, cmd.Stderr = &output, &diagnostic
	return cmd.Run() == nil && ctx.Err() == nil && !bool(diagnostic) && string(output) == empty
}

func (tool keyTool) run(ctx context.Context, args []string, input []byte, output *keyOutput, lookupID string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := helperCommand(ctx, tool.path, args...)
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	var diagnostic diagnosticSeen
	if output != nil {
		cmd.Stdout = output
		cmd.Stderr = &diagnostic
	}
	// Never relay either helper's diagnostics to logs or the caller.
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Only a completed lookup can report absence. Keychain returns
		// errSecItemNotFound (-25300) as exit status 44. Never expose
		// an OS error such as a missing executable as an absent key.
		var exit *exec.ExitError
		if output != nil && len(*output) == 0 && errors.As(err, &exit) {
			if tool.keychain && exit.ExitCode() == 44 {
				return os.ErrNotExist
			}
			if !tool.keychain && exit.ExitCode() == 1 && !bool(diagnostic) && tool.confirmedMissing(ctx, lookupID) {
				return os.ErrNotExist
			}
		}
		return tool.unavailable()
	}
	return nil
}
