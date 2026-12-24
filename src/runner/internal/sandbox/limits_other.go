//go:build !linux

package sandbox

import "context"

// Limiter keeps the limits of the agents' slice. Only Linux has limits (rule 51k), so on another
// platform a limiter is always nil and every method of a nil limiter does nothing.
type Limiter struct{}

// NewLimiter returns nil: this platform has no limits.
func NewLimiter() *Limiter { return nil }

// Available reports false: this platform has no limits.
func (l *Limiter) Available(context.Context) bool { return false }

// Start returns no limits.
func (l *Limiter) Start(context.Context, int) (Limits, error) { return Limits{}, ErrNoLimits }

// Tick returns no limits.
func (l *Limiter) Tick(context.Context, int) (Limits, error) { return Limits{}, ErrNoLimits }

// Loop returns at once.
func (l *Limiter) Loop(context.Context, func() int, func(Limits)) {}

// Wrap returns the command as it is.
func (l *Limiter) Wrap(command Command) Command { return command }

// ControlProgram is empty on a platform without systemd scopes.
func (l *Limiter) ControlProgram() string { return "" }
