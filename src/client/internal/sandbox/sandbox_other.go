//go:build !linux

package sandbox

import "context"

// platformKind is the sandbox of this platform. Seatbelt on macOS is the item s2-iso-client-seatbelt;
// until it lands, a platform other than Linux has no sandbox, and its probe reports Missing.
const platformKind = KindNone

func wrapCommand(string, *Plan, []string) (Command, error) { return Command{}, ErrMissing }

func chooseProgram(ProbeOptions) (string, bool) { return "", false }

func programVersion(context.Context, string) (string, error) { return "", ErrMissing }

func checkProcesses() error { return nil }
