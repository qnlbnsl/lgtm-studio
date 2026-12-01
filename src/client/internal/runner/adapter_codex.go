package runner

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// newCodexResolver returns the resolution of the pinned Codex launch for this host from
// the cache at root. Each of its three parts has its own entry. A description installs
// every missing part; a start only resolves installed parts.
func newCodexResolver(ctx context.Context, root string) func(context.Context, bool) (adapterLaunch, error) {
	pins, ok := codexPinsForPlatform(hostAdapterPlatform())
	hooks, _ := ctx.Value(adapterCacheHooksKey{}).(adapterCacheHooks)
	return newCodexPartsResolver(root, pins, ok, hooks)
}

func newCodexPartsResolver(root string, pins codexPins, ok bool, hooks adapterCacheHooks) func(context.Context, bool) (adapterLaunch, error) {
	caches := make([]*adapterCache, 0, 3)
	for _, part := range []adapterPart{pins.Node, pins.Script, pins.Codex} {
		part := part
		open := func(ctx context.Context, asset string) (io.ReadCloser, error) {
			for _, companion := range part.Companions {
				if asset == companion.Asset {
					return adapterFetch(ctx, companion.URL)
				}
			}
			return adapterFetch(ctx, part.URL)
		}
		if hooks.openArchive != nil {
			open = hooks.openArchive
		}
		caches = append(caches, &adapterCache{root: root, part: &part, openArchive: open})
	}
	return func(ctx context.Context, install bool) (adapterLaunch, error) {
		if hooks.onResolve != nil {
			hooks.onResolve(install)
		}
		if !ok {
			return adapterLaunch{}, errGuardAdapter
		}
		// The parts live in a subfolder of the shared cache, which a machine
		// without Claude Code has not made yet.
		if install && prepareAdapterParent(filepath.Dir(root)) != nil {
			return adapterLaunch{}, errGuardAdapter
		}
		return resolveCodexLaunch(ctx, caches, install)
	}
}

// resolveCodexLaunch joins the verified parts: Node runs the adapter script, and the
// adapter runs the pinned Codex.
func resolveCodexLaunch(ctx context.Context, caches []*adapterCache, install bool) (adapterLaunch, error) {
	if len(caches) != 3 {
		return adapterLaunch{}, errGuardAdapter
	}
	launch := adapterLaunch{
		Version: codexAdapterRelease, Harness: codexHarness,
		Members: make(map[string][32]byte, 3), Identities: make(map[string]adapterFileIdentity, 3),
	}
	var paths [3]string
	for i, cache := range caches {
		part, err := cache.resolve(ctx, install)
		if err != nil {
			return adapterLaunch{}, errGuardAdapter
		}
		paths[i] = part.Program
		for path, digest := range part.Members {
			launch.Members[path] = digest
		}
		for path, identity := range part.Identities {
			launch.Identities[path] = identity
		}
	}
	launch.Program, launch.CodexOverride = paths[0], paths[2]
	launch.Args = []string{paths[1]}
	if filepath.Base(paths[1]) != codexScriptName {
		return adapterLaunch{}, errGuardAdapter
	}
	return launch, nil
}

// prepareAdapterParent makes the shared cache folder, private to its owner, when it is absent.
func prepareAdapterParent(path string) error {
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if !privateAdapterDirectory(path) {
		return errGuardAdapter
	}
	return nil
}
