//go:build !linux && !darwin

package sandbox

import "context"

// platformKind is the sandbox of this platform. Linux has bubblewrap and macOS has Seatbelt; another
// platform has no sandbox, and its probe reports Missing.
const platformKind = KindNone

func wrapCommand(string, *Plan, []string) (Command, error) { return Command{}, ErrMissing }

func chooseProgram(ProbeOptions) (string, bool) { return "", false }

func programVersion(context.Context, string) (string, error) { return "", ErrMissing }

func checkProcesses() error { return nil }
