package agents

import "context"

func newCursorResolver(ctx context.Context, root string) func(context.Context, bool) (adapterLaunch, error) {
	part, supported := cursorPinForPlatform(hostAdapterPlatform())
	hooks, _ := ctx.Value(adapterCacheHooksKey{}).(adapterCacheHooks)
	return newCursorPartsResolver(root, part, supported, hooks)
}

func newCursorPartsResolver(root string, part adapterPart, supported bool, hooks adapterCacheHooks) func(context.Context, bool) (adapterLaunch, error) {
	return newStandaloneResolver(root, part, supported, hooks, cursorHarness, []string{"acp", "--disable-project-configs"})
}
