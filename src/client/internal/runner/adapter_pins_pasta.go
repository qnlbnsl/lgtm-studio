package runner

import (
	"context"
	"encoding/hex"
	"io"
	"path/filepath"
)

// Max Goltzsche's signed podman-static v6.2.1 archives build passt 2026_10_02.cba3570.
// The provenance, signature checks, and hashes are recorded in docs/specs/2026-12-08-pasta-pins.md.
// The archive's pasta is a symlink to passt. Extract the regular passt member as pasta instead:
// passt selects its mode from its executable name. No other Podman files are installed.
const pastaRelease = "2026_10_02.cba3570"

func pastaPinForPlatform(platform adapterPlatform) (adapterPart, bool) {
	if platform.OS != "linux" {
		return adapterPart{}, false
	}
	var archive, member string
	var size int64
	switch platform.Arch {
	case "amd64":
		archive = "e95435d3ad37be41ec00a6b10ea5063563c9f8b485da47fbb1cbc21eb102464f"
		member = "5df880655f33331020240ca65dc47f7e615f281f0efa722861c1198e9e524816"
		size = 1_071_104
	case "arm64":
		archive = "8379c337701ec827bc86916478ba8953aca9992d0a08bc6b85a9de72e352f857"
		member = "bda73f34d66362885eac002e7fe2c4bad0d27326f87837d5041421b234d7ca54"
		size = 1_122_856
	default:
		return adapterPart{}, false
	}
	asset := "podman-linux-" + platform.Arch + ".tar.gz"
	part := adapterPart{
		URL:   "https://github.com/mgoltzsche/podman-static/releases/download/v6.2.1/" + asset,
		Asset: asset, Version: pastaRelease + "-podman-v6.2.1",
		Member: "podman-linux-" + platform.Arch + "/usr/local/bin/passt", Stored: "pasta",
		MemberSize: size,
	}
	if n, err := hex.Decode(part.ArchiveSHA256[:], []byte(archive)); err != nil || n != 32 {
		return adapterPart{}, false
	}
	if n, err := hex.Decode(part.MemberSHA256[:], []byte(member)); err != nil || n != 32 {
		return adapterPart{}, false
	}
	return part, true
}

func newPastaCache(cacheRoot string, part adapterPart) *adapterCache {
	return &adapterCache{
		root: filepath.Join(cacheRoot, "pasta"), part: &part,
		openArchive: func(ctx context.Context, _ string) (io.ReadCloser, error) { return adapterFetch(ctx, part.URL) },
	}
}
