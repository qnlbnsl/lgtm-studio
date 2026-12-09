package store

import "context"

type requestIdentityKey struct{}

// RequestIdentity identifies one authenticated keyed operation without disclosing its key.
// Domain audit retention can use it to coalesce a refused operation's replay.
func RequestIdentity(ctx context.Context) string {
	identity, _ := ctx.Value(requestIdentityKey{}).(string)
	return identity
}
