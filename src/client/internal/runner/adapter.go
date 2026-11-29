package runner

import (
	"context"
	"io"
)

// adapterCache is a stub of the test writer.
type adapterCache struct {
	root        string
	pin         adapterPin
	openArchive func(context.Context, string) (io.ReadCloser, error)
}

// resolve is a stub of the test writer. The launch type already lives in guard.go.
func (*adapterCache) resolve(context.Context, bool) (adapterLaunch, error) {
	return adapterLaunch{}, errGuardAdapter
}

// WithAdapterCacheHooks is a stub of the test writer for observing the ordinary cache with a local transport.
func WithAdapterCacheHooks(ctx context.Context, openArchive func(context.Context, string) (io.ReadCloser, error), onResolve func(install bool)) context.Context {
	return ctx
}
