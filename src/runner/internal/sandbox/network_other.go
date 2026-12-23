//go:build !linux

package sandbox

import (
	"context"
	"errors"
)

// SystemPasta has no meaning outside Linux: macOS denies the loopback in its profile instead
// (rule 58), and another platform has no sandbox.
const SystemPasta = ""

// network is the private network of a start on Linux. Other platforms have none in the plan.
type network struct{}

func (n *network) close() {}

// UsePrivateNetwork is refused outside Linux. On macOS every profile denies the loopback (rule 58).
func (p *Plan) UsePrivateNetwork(string) error {
	return errors.New("sandbox: a private network through pasta exists only on Linux")
}

// PrivateNetwork reports whether the plan has its own network namespace, which only Linux has.
func (p *Plan) PrivateNetwork() bool { return false }

// JoinNetwork has nothing to join outside Linux.
func (p *Plan) JoinNetwork() <-chan error { return nil }

// gatewayAddresses has no routing table to read outside Linux. Seatbelt does not translate the
// gateway address, so the loopback check needs only the loopback address.
func gatewayAddresses() []string { return nil }

// probePrivateNetwork runs the checks of the network in a sandbox of the platform. On macOS the
// profile always denies the loopback, and the network works when the loopback check fails as it
// should and a name resolves (rule 58). Another platform has no sandbox to check.
func probePrivateNetwork(ctx context.Context, program string, opts ProbeOptions) (State, string) {
	if platformKind != KindSeatbelt {
		return StateMissing, ""
	}
	if err := runNetworkProbe(ctx, program, opts, nil); err != nil {
		return StateRefused, ""
	}
	return StateWorks, ""
}

// UsePinnedPrivateNetwork has no meaning outside Linux.
func (p *Plan) UsePinnedPrivateNetwork(string, [32]byte) error {
	return errors.New("sandbox: a private network through pasta exists only on Linux")
}
