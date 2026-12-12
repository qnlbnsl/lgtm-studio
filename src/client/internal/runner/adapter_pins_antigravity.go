package runner

import (
	"context"
	"encoding/hex"
	"io"
	"path/filepath"
)

const (
	antigravityVersion       = "1.5.23"
	antigravityRelease       = "1.5.23-4790387785728000"
	antigravityDownloads     = "https://storage.googleapis.com/antigravity-public/antigravity-cli/" + antigravityRelease + "/"
	antigravityArchiveMember = "antigravity"
)

type antigravityTarget struct {
	folder, asset, archiveSHA512, memberSHA256 string
	archiveLimit, memberSize                   int64
	// Executing the pin, delivering tool secrets, and selecting an authentication
	// method each require separate target evidence.
	runtimeVerified, toolsVerified bool
	auth                           antigravityAuth
}

type antigravityAuth uint8

const (
	antigravityGoogleFiles antigravityAuth = 1 << iota
	antigravityGoogleTerminal
	antigravityGeminiKey
	antigravityEnterpriseADC
)

func (a antigravityAuth) allows(signIn *harnessSignIn) bool {
	if signIn == nil {
		return true
	}
	switch {
	case signIn.APIKey != "":
		return a&antigravityGeminiKey != 0
	case signIn.CloudFile != "":
		return a&antigravityEnterpriseADC != 0
	case signIn.AntigravityRevision != 0 || len(signIn.AntigravityDocument) != 0:
		return a&antigravityGoogleFiles != 0
	default:
		return true
	}
}

// The checksums pin the 1.5.23 archives and executables for each platform.
var antigravityPins = map[adapterPlatform]antigravityTarget{
	{OS: "linux", Arch: "amd64", GNU: true}: {
		folder: "linux-x64", asset: "cli_linux_x64.tar.gz",
		archiveSHA512: "cc4e39f1b45ea810ffebb0616d0d411202462429078fc95bd70ca944f6d9845c55b07c2a768107b19460aa8b7cdd83ec6894d050d43eba56dcee36414ca88397",
		memberSHA256:  "df8abb2cbdec63537fef6ff2dc4b9cc5791b5de73630dfcc0e6c83339d18d6c9",
		archiveLimit:  105384468, memberSize: 286528488,
		// The host canary of 2026-12-04 passed on this target with the ticket delivery (rule 21).
		runtimeVerified: true, toolsVerified: true, auth: antigravityGoogleFiles,
	},
	{OS: "linux", Arch: "arm64", GNU: true}: {
		folder: "linux-arm", asset: "cli_linux_arm64.tar.gz",
		archiveSHA512: "88cae256113f33260a6bff218c23e69724f07d2e62a50637b0195b5082abd73e7d2189fde58ed7ee8d6014b1720e71feab529f9a3579ddc26834c3c9eeeaa4e3",
		memberSHA256:  "06216df2b020c80b012e1e931a2926e83252c45949fb985848db4d4c9d85e53b",
		archiveLimit:  96008628, memberSize: 268391400,
	},
	{OS: "darwin", Arch: "arm64"}: {
		folder: "darwin-arm", asset: "cli_mac_arm64.tar.gz",
		archiveSHA512: "cb909cb8f3d72d2681b7f024fb7d95b58ef7fdffbca8f762bb839685b3f17ad537c15b4633aa3fb33fbd41f3414f59e14d7d637582a9186e817d901cf0e1ff90",
		memberSHA256:  "11b89f933b5657a42eb487f3ba20ede6520441989d89776a4a30a41ceb4b7744",
		archiveLimit:  87513136, memberSize: 234095040,
		// The Apple silicon canary authenticated list_workers through the relay on 2026-12-12.
		runtimeVerified: true, toolsVerified: true, auth: antigravityGoogleFiles,
	},
}

func antigravityPin(platform adapterPlatform) (adapterPart, antigravityTarget, bool) {
	platform.Musl = false
	target, ok := antigravityPins[platform]
	if !ok {
		return adapterPart{}, target, false
	}
	part := adapterPart{
		URL: antigravityDownloads + target.folder + "/" + target.asset, Asset: target.asset,
		Version: antigravityVersion, ArchiveLimit: target.archiveLimit,
		Member: antigravityArchiveMember, Stored: "agy", MemberSize: target.memberSize,
	}
	for _, digest := range []struct {
		encoded string
		value   []byte
	}{{target.archiveSHA512, part.ArchiveSHA512[:]}, {target.memberSHA256, part.MemberSHA256[:]}} {
		if len(digest.encoded) != hex.EncodedLen(len(digest.value)) {
			return adapterPart{}, target, false
		}
		if _, err := hex.Decode(digest.value, []byte(digest.encoded)); err != nil {
			return adapterPart{}, target, false
		}
	}
	return part, target, true
}

func antigravityPinAdmitted(part adapterPart, target antigravityTarget) bool {
	return target.runtimeVerified && part.ArchiveLimit > 0 && part.MemberSize > 0 &&
		part.ArchiveSHA512 != ([64]byte{}) && part.MemberSHA256 != ([32]byte{})
}

func newAntigravityResolver(ctx context.Context, root string) func(context.Context, bool) (adapterLaunch, error) {
	part, target, supported := antigravityPin(hostAdapterPlatform())
	hooks, _ := ctx.Value(adapterCacheHooksKey{}).(adapterCacheHooks)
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
		if !supported || !antigravityPinAdmitted(part, target) {
			return adapterLaunch{}, errAntigravityNotAdmitted
		}
		if install && prepareAdapterParent(filepath.Dir(root)) != nil {
			return adapterLaunch{}, errGuardAdapter
		}
		launch, err := cache.resolve(ctx, install)
		launch.AntigravityToolsVerified = target.toolsVerified
		launch.AntigravityAuth = target.auth
		launch.Harness, launch.Args = antigravityHarness, []string{"acp", "--disable-telemetry", "--sandbox"}
		return launch, err
	}
}
