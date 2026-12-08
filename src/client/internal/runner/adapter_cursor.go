package runner

import (
	"context"
	"io"
	"path/filepath"
)

func newCursorResolver(ctx context.Context, root string) func(context.Context, bool) (adapterLaunch, error) {
	part, supported := cursorPinForPlatform(hostAdapterPlatform())
	hooks, _ := ctx.Value(adapterCacheHooksKey{}).(adapterCacheHooks)
	return newCursorPartsResolver(root, part, supported, hooks)
}

func newCursorPartsResolver(root string, part adapterPart, supported bool, hooks adapterCacheHooks) func(context.Context, bool) (adapterLaunch, error) {
	open := hooks.openArchive
	if open == nil {
		open = func(ctx context.Context, _ string) (io.ReadCloser, error) {
			return adapterFetch(ctx, part.URL)
		}
	}
	cache := adapterCache{root: root, part: &part, openArchive: open}
	return func(ctx context.Context, install bool) (adapterLaunch, error) {
		if hooks.onResolve != nil {
			hooks.onResolve(install)
		}
		if !supported || install && prepareAdapterParent(filepath.Dir(root)) != nil {
			return adapterLaunch{}, errGuardAdapter
		}
		launch, err := cache.resolve(ctx, install)
		if err != nil {
			return adapterLaunch{}, err
		}
		launch.Harness = cursorHarness
		launch.Args = []string{"acp", "--disable-project-configs"}
		return launch, nil
	}
}
