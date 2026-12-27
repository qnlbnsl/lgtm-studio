// Package harness finds the coding agent programs that are installed on this machine.
package harness

import "regexp"

// Name is the name of a harness, as the contract spells it in InstalledHarness.harness.
type Name string

// The supported harnesses.
const (
	Claude      Name = "claude"
	Codex       Name = "codex"
	Antigravity Name = "antigravity"
	Cursor      Name = "cursor"
	OpenCode    Name = "opencode"
)

// Definition says which programs a harness may be installed as, and what its version line looks like.
type Definition struct {
	Name     Name
	Programs []string
	Version  *regexp.Regexp
}

// Definitions returns the harnesses in scan order.
func Definitions() []Definition {
	return []Definition{
		{Claude, []string{"claude"}, regexp.MustCompile(`^(\d+\.\d+\.\d+) \(Claude Code\)$`)},
		{Codex, []string{"codex"}, regexp.MustCompile(`^codex-cli (\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?)$`)},
		{Antigravity, []string{"agy"}, regexp.MustCompile(`^(?:agy |Antigravity CLI )?(\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?)$`)},
		{Cursor, []string{"cursor-agent", "agent"}, regexp.MustCompile(`^(\d{4}\.\d{1,2}\.\d{1,2}-[0-9a-f]{6,12})$`)},
		{OpenCode, []string{"opencode"}, regexp.MustCompile(`^(\d+\.\d+\.\d+)$`)},
	}
}
