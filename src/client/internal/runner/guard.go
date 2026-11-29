package runner

import (
	"context"
	"io"
	"os"
)

// adapterLaunch is a temporary stub of the test writer until item 3 supplies it.
type adapterLaunch struct {
	Program        string
	Args           []string
	Version        string
	Members        map[string][32]byte
	ClaudeOverride string
}

// guardSpec is a stub of the test writer.
type guardSpec struct {
	Helper      string
	Launch      adapterLaunch
	Directory   *os.File
	Env         []string
	JournalPath string
}

// guardProcess is a stub of the test writer.
type guardProcess struct {
	Input  io.WriteCloser
	Output io.ReadCloser
}

// startGuard is a stub of the test writer.
func startGuard(context.Context, guardSpec) (*guardProcess, error) { return nil, nil }

// Stop is a stub of the test writer.
func (*guardProcess) Stop() error { return nil }

// GroupGone is a stub of the test writer.
func (*guardProcess) GroupGone(context.Context) error { return nil }

// GuardMain is a stub of the test writer.
func GuardMain() int { return 0 }
