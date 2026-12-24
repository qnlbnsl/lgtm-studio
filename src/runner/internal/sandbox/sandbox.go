// Package sandbox confines the harness of one agent: bubblewrap on Linux and Seatbelt on macOS.
//
// The design is docs/specs/2026-12-02-isolation-of-agents-design.md, stage 2, part 12.
// This package plans what a start may see (the paths table of the design), builds the command
// line of the sandbox program, probes whether the sandbox works on the machine, and keeps the
// limits of memory and processor of the agents' slice. The runner wires it into each launch.
package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Kind is the sandbox program of a machine.
type Kind int

const (
	// KindNone means that the platform has no sandbox program.
	KindNone Kind = iota
	// KindBubblewrap is bubblewrap on Linux.
	KindBubblewrap
	// KindSeatbelt is Seatbelt on macOS.
	KindSeatbelt
)

// State is the outcome of a probe, by rule 35.
type State int

const (
	// StateUnknown means that no probe ran yet.
	StateUnknown State = iota
	// StateWorks means that every check of the probe passed.
	StateWorks
	// StateMissing means that no sandbox program exists.
	StateMissing
	// StateRefused means that the program ran and a check failed.
	StateRefused
)

// Limits are the limits of the agents' slice as last set, in bytes and in percent of one processor.
type Limits struct {
	MemoryMax, MemoryHigh uint64
	CPUQuotaPercent       uint32
}

// Result is the outcome of a probe of the machine.
type Result struct {
	Kind  Kind
	State State
	// Version is the version of bubblewrap, at most 64 bytes. It is empty for Seatbelt.
	Version string
	// Nested names each harness whose own sandbox started inside this one.
	Nested []string
	// CodexExternalSandbox means Seatbelt can enforce Codex's restricted permission levels.
	CodexExternalSandbox bool
	// Limits is nil on a machine without limits (rule 51j).
	Limits *Limits
	// Program is the sandbox program that the probe used. It is empty when the state is Missing.
	Program string
	// PrivateNetwork is the state of the private network (sprint B, rule 56). It is unknown when
	// the sandbox itself does not work.
	PrivateNetwork State
	// Pasta is the pasta that joins each private network on Linux, when PrivateNetwork works.
	Pasta string
	// PastaSHA256 is nonzero for the pinned cache copy and follows it to the launch guard.
	PastaSHA256 [32]byte
}

// The bounds of the contract's Isolation message.
const (
	maxVersionBytes = 64
	maxNested       = 16
	maxNestedBytes  = 32
)

// Proto returns the result as the link's Isolation of Facts. A result of an unknown state or of no
// kind has no isolation to report, and Proto returns nil.
func (r Result) Proto() *linkv1.Isolation {
	kind := map[Kind]linkv1.IsolationKind{
		KindBubblewrap: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP,
		KindSeatbelt:   linkv1.IsolationKind_ISOLATION_KIND_SEATBELT,
	}[r.Kind]
	state := map[State]linkv1.IsolationState{
		StateWorks:   linkv1.IsolationState_ISOLATION_STATE_WORKS,
		StateMissing: linkv1.IsolationState_ISOLATION_STATE_MISSING,
		StateRefused: linkv1.IsolationState_ISOLATION_STATE_REFUSED,
	}[r.State]
	if kind == linkv1.IsolationKind_ISOLATION_KIND_UNSPECIFIED || state == linkv1.IsolationState_ISOLATION_STATE_UNSPECIFIED {
		return nil
	}
	out := &linkv1.Isolation{Kind: kind, State: state, PrivateNetwork: map[State]linkv1.IsolationState{
		StateWorks:   linkv1.IsolationState_ISOLATION_STATE_WORKS,
		StateMissing: linkv1.IsolationState_ISOLATION_STATE_MISSING,
		StateRefused: linkv1.IsolationState_ISOLATION_STATE_REFUSED,
	}[r.PrivateNetwork]}
	out.CodexExternalSandbox = r.CodexExternalSandbox && r.Kind == KindSeatbelt && r.State == StateWorks
	if r.Version != "" && r.Kind == KindBubblewrap {
		version := r.Version
		if len(version) > maxVersionBytes {
			version = version[:maxVersionBytes]
		}
		out.Version = &version
	}
	for _, name := range r.Nested {
		if len(out.NestedHarnesses) < maxNested && name != "" && len(name) <= maxNestedBytes {
			out.NestedHarnesses = append(out.NestedHarnesses, name)
		}
	}
	if r.Limits != nil {
		out.Limits = &linkv1.IsolationLimits{
			MemoryMax: r.Limits.MemoryMax, MemoryHigh: r.Limits.MemoryHigh, CpuQuotaPercent: r.Limits.CPUQuotaPercent,
		}
	}
	return out
}

// Command is a sandbox program with its whole command line. Args[0] is the program. ExtraFiles are
// the descriptors that the child receives as 3 and up, in order.
type Command struct {
	Path       string
	Args       []string
	ExtraFiles []*os.File
}

// LimitsChanged reports whether the limits moved enough to send Facts again: a new hard limit or
// quota, or a MemoryHigh that changed by more than a tenth.
func LimitsChanged(before, after Limits) bool {
	if before.MemoryMax != after.MemoryMax || before.CPUQuotaPercent != after.CPUQuotaPercent {
		return true
	}
	diff := max(before.MemoryHigh, after.MemoryHigh) - min(before.MemoryHigh, after.MemoryHigh)
	return diff > before.MemoryHigh/10
}

// ErrMissing means that the machine has no sandbox program.
var ErrMissing = errors.New("sandbox: no sandbox program")

// ErrNoLimits means that the machine runs agents without limits (rule 51j).
var ErrNoLimits = errors.New("sandbox: no limits on this machine")

// The folders of the sandbox inside the runner's state folder.
const (
	folderName    = "sandbox"
	homesName     = "homes"
	gitConfigName = "gitconfig"
	probeName     = "probe"
	tempName      = "tmp"
)

// Folder returns the folder of the sandbox in the state folder.
func Folder(state string) string { return filepath.Join(state, folderName) }

// HomeFolder returns the persistent sandbox home of one agent. Its identity, rather than a
// start, sign-in, harness or checkout, keeps the home private and stable across runner restarts.
// The old shared sandbox/home is deliberately left untouched and is never imported.
func HomeFolder(state, agentID string) string {
	sum := sha256.Sum256([]byte(agentID))
	return filepath.Join(state, folderName, homesName, hex.EncodeToString(sum[:]))
}

// GitConfigFile returns the file that the runner writes at each start with the owner's Git name and
// e-mail address. The sandbox shows it as ~/.gitconfig, read-only.
func GitConfigFile(state string) string { return filepath.Join(state, folderName, gitConfigName) }

// ProbeFolder returns the agent's folder of the probe.
func ProbeFolder(state string) string { return filepath.Join(state, folderName, probeName) }

// TempFolder returns the temporary folder of one start, which the sandbox shows as /tmp.
// Each start has its own, named by a hash of the start's identifier.
func TempFolder(state, startID string) string {
	sum := sha256.Sum256([]byte(startID))
	return filepath.Join(state, folderName, tempName, hex.EncodeToString(sum[:16]))
}

// RemoveTempFolder removes the temporary folder of a start after the guard proved its end (rule 23).
// A folder that is already gone is not an error.
func RemoveTempFolder(state, startID string) error {
	root, err := openSandboxRoot(state, tempName, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(filepath.Base(TempFolder(state, startID)))
}

func prepareTempFolder(state, path string) error {
	return preparePrivateFolder(state, tempName, path)
}

func preparePrivateFolder(state, parent, path string) error {
	root, err := openSandboxRoot(state, parent, true)
	if err != nil {
		return err
	}
	defer root.Close()
	name := filepath.Base(path)
	if err := root.Mkdir(name, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return checkTempDirectory(root, name)
}

// openSandboxRoot holds a private parent so creation and cleanup cannot follow a redirected path.
func openSandboxRoot(state, parent string, create bool) (*os.Root, error) {
	root, err := os.OpenRoot(state)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := checkTempDirectory(root, folderName); err != nil {
		return nil, err
	}
	box, err := root.OpenRoot(folderName)
	if err != nil {
		return nil, err
	}
	defer box.Close()
	if create {
		if err := box.Mkdir(parent, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	if err := checkTempDirectory(box, parent); err != nil {
		return nil, err
	}
	return box.OpenRoot(parent)
}

func checkTempDirectory(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		return errors.New("sandbox: temporary directory is not private")
	}
	return nil
}

// prepareFolder makes a folder private to the owner, with its parents, when it is missing.
func prepareFolder(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("sandbox: not a folder: " + path)
	}
	return nil
}

// Wrap returns the command line of the platform's sandbox that starts argv inside a sandbox of plan:
// bubblewrap on Linux and Seatbelt on macOS. The runner's guard calls it for each launch.
func Wrap(program string, plan *Plan, argv []string) (Command, error) {
	return wrapCommand(program, plan, argv)
}
