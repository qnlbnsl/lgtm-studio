// Package testgit supplies the environment for Git processes started by test fixtures.
package testgit

import (
	"os"
	"strings"
)

// Env ignores the caller's Git variables and the user and system Git configuration.
func Env() []string {
	inherited := os.Environ()
	env := make([]string, 0, len(inherited)+2)
	for _, entry := range inherited {
		if !strings.HasPrefix(entry, "GIT_") {
			env = append(env, entry)
		}
	}
	return append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
}

// WithEmptyHome gives a test process an empty Git configuration. Tests that need
// to write a global configuration still point Git at their own temporary home.
func WithEmptyHome(run func() int) int {
	home, err := os.MkdirTemp("", "testgit-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(home)
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME"} {
		if err := os.Setenv(name, home); err != nil {
			panic(err)
		}
	}
	return run()
}
