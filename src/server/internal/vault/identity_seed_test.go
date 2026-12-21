package vault

import "testing"

// Issue 1648, point 3: deriving the identity clears the caller's copy of the seed.
func TestNewIdentityClearsTheSeed(t *testing.T) {
	t.Parallel()
	key := storedKey{seed: [32]byte{1, 2, 3}, version: 1}
	identity := newIdentity(&key)
	if key.seed != [32]byte{} {
		t.Error("The seed stayed in the caller's key after the identity was derived.")
	}
	if len(identity.SigningKey) == 0 || identity.Fingerprint == "" {
		t.Error("The identity was not derived.")
	}
}
