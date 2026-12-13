package vault

import "context"

// UserKeys protects a random installation key for the current operating system user.
// Save must copy key before returning. Load returns a fresh copy that the caller clears.
// Load may return os.ErrNotExist only when the requested key is absent.
// A locked store, missing helper or failed read must return a different error.
type UserKeys interface {
	Load(ctx context.Context, dir, id string) ([]byte, error)
	Save(ctx context.Context, dir, id string, key []byte) error
}

// Backend serves all named credentials for one server lifetime.
type Backend interface {
	ReadSecret(context.Context, string) ([]byte, bool, error)
	WriteSecret(context.Context, string, []byte) error
	DeleteSecret(context.Context, string) error
	Probe(context.Context) error
	Close()
}

// Probe checks that OpenBao can still answer authenticated reads.
func (c *Client) Probe(ctx context.Context) error {
	_, _, err := c.ReadSecret(ctx, "settings/status-probe")
	return err
}
