//go:build !linux

package testrun

import (
	"context"
	"errors"
)

var errNoMemoryCap = errors.New("testrun: this runner has no memory cap")

// memoryCap does nothing outside Linux: a runner on macOS runs without a cap (rule 66).
type memoryCap struct{}

func memoryCapSupported(context.Context, []string) bool { return false }

func memoryCapBytes(memoryBytes uint64) uint64 { return memoryBytes }

func startMemoryCap(context.Context, []string, uint64, string) (*memoryCap, error) {
	return nil, errNoMemoryCap
}

func (m *memoryCap) wrap(argv []string) ([]string, string) { return argv, "" }

func (m *memoryCap) capEvents() uint64 { return 0 }

func (m *memoryCap) scopeEndedAtCap(context.Context, string) bool { return false }

func (m *memoryCap) dockerParent() string { return "" }

func (m *memoryCap) databaseCapped(string, uint64) bool { return false }

func (m *memoryCap) stop() {}

func (m *memoryCap) peakBytes() uint64 { return 0 }
