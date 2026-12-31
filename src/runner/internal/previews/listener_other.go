//go:build !linux

package previews

import (
	"context"
	"errors"
)

// Refuse to expose an external site without proof of listener identity.
func localListener(uint32) (listener, error) {
	return listener{}, errors.New("Sharing an existing site requires a Linux runner.")
}

func (p *preview) probe(ctx context.Context) *endpoint {
	return probe(ctx, p.port)
}
