package runner

import (
	"context"
	"encoding/hex"
	"io"
	"path/filepath"
)

// The pinned parts of the Agent Client Protocol (ACP) adapter for Codex.
//
// The adapter's current home is agentclientprotocol/codex-acp. Its release
// 2.12.1 of 2026-11-26 is published only as an npm package: one JavaScript
// file that needs Node and a Codex executable, and no program per platform.
// The client therefore pins four archives and verifies each by its SHA-256
// digest: the adapter's npm package, the Codex release that the adapter
// requires (^0.172.0), a Node release on the long-term support line, and the
// ripgrep that Codex's own package ships.
// The adapter receives the pinned Codex through CODEX_PATH, so it never runs
// a Codex from the search path or from npm.
const (
	codexAdapterRelease = "2.12.1"
	codexRelease        = "0.172.0"
	codexNodeRelease    = "26.13.1"
	// codexRipgrepRelease is the ripgrep of Codex 0.172.0's own package
	// (scripts/codex_package/rg, which pins the archives of the ripgrep release below).
	codexRipgrepRelease = "15.2.0"

	codexScriptName = "codex-acp.mjs"
	codexNodeName   = "node"
	codexBinaryName = "codex"
	// codexHostName is Codex's companion program for tool calls. Codex 0.172.0 looks for it beside
	// its own program and runs every tool call through it, so it is stored in the entry of Codex
	// (issue 1852).
	codexHostName = "codex-code-mode-host"
	// codexBwrapName is the bubblewrap that the Codex release builds for its Linux sandbox. Codex
	// 0.172.0 runs a bwrap from the search path when there is one, and otherwise the bundled one,
	// which it also looks for beside its own program (codex-rs/linux-sandbox/src/launcher.rs
	// lines 149 to 161 and src/bundled_bwrap.rs line 134). So a Codex agent below Full access can
	// run shell commands on a Linux machine without bubblewrap (issue 1854). macOS uses Seatbelt.
	codexBwrapName = "bwrap"
	// codexRipgrepName is ripgrep. A Codex package keeps it in its folder codex-path, which Codex
	// puts first on its search path (codex-rs/arg0/src/lib.rs, path_env_with_package_path_dir), so
	// a Codex agent expects rg. The client stores it in an entry of its own, which holds nothing
	// else, and the guard puts that folder first on a Codex adapter's search path (issue 1856).
	codexRipgrepName = "rg"
)

// codexPinRow is one archive of a part. An empty suffix means every platform.
type codexPinRow struct {
	platform       string
	url, archive   string
	member, digest string
	size           int64
}

var codexScriptRow = codexPinRow{"",
	"https://registry.npmjs.org/@agentclientprotocol/codex-acp/-/codex-acp-" + codexAdapterRelease + ".tgz",
	"eb0823ed12856193624dd1aeaf293f4fe63d4d44ef82666a35a4567923986cce",
	"package/dist/index.js",
	"df41d2b8fc9d1247c035adcaf73d639c610b579ed84dbe5e6e98f51cc2940827", 2_295_208}

// The Codex release publishes a static musl program for Linux, which also runs on a GNU host.
var codexBinaryRows = []codexPinRow{
	{"linux-amd64",
		"https://github.com/openai/codex/releases/download/rust-v" + codexRelease + "/codex-x86_64-unknown-linux-musl.tar.gz",
		"a2342a8f7f68f088be30620ccfe9cb84162c93a6b56177855961cda3ed6be392",
		"codex-x86_64-unknown-linux-musl",
		"ad83b94c093f0cdd8176a6bc8005a461bdf23a759863e157d40f562b8a9d664d", 321_244_472},
	{"linux-arm64",
		"https://github.com/openai/codex/releases/download/rust-v" + codexRelease + "/codex-aarch64-unknown-linux-musl.tar.gz",
		"0b99526c185a4425fe96a2214fb7b6a6a7f7c1471883b7afbebe97e15e83e79e",
		"codex-aarch64-unknown-linux-musl",
		"28c24ad7fb3bf29c95cd66a12e72d2219f06170efefae8b02002ceb50e2866b9", 314_123_416},
	{"darwin-arm64",
		"https://github.com/openai/codex/releases/download/rust-v" + codexRelease + "/codex-aarch64-apple-darwin.tar.gz",
		"bd121f8abd6b28b3fc476da04a348e25a83e89eda19d39107f68f8e966053092",
		"codex-aarch64-apple-darwin",
		"f30a99714dc984876864239ef60563949b1e21421a7c9180422f51fd39186bc6", 304_630_320},
}

// The official Node builds for Linux need the GNU C Library.
var codexHostRows = []codexPinRow{
	{"linux-amd64",
		"https://github.com/openai/codex/releases/download/rust-v" + codexRelease + "/codex-code-mode-host-x86_64-unknown-linux-musl.tar.gz",
		"20b0a4bcf332415a5997914c943d04af6c3627af0c379fdbf65400550e352bb4",
		"codex-code-mode-host-x86_64-unknown-linux-musl",
		"1800682c85429ff546b23a1aa96b5c1405fe74ac6743690d89d6dc5cfaf3b4f1", 69_339_672},
	{"linux-arm64",
		"https://github.com/openai/codex/releases/download/rust-v" + codexRelease + "/codex-code-mode-host-aarch64-unknown-linux-musl.tar.gz",
		"b6637ebaa353ea3a934d40e3751289a9a39ed81cf96fe3fa3afea11e3840dc68",
		"codex-code-mode-host-aarch64-unknown-linux-musl",
		"1d3fe18a94191af82b5d58af3441b04016f8256501f309388f2a05a011b90bd7", 71_559_520},
	{"darwin-arm64",
		"https://github.com/openai/codex/releases/download/rust-v" + codexRelease + "/codex-code-mode-host-aarch64-apple-darwin.tar.gz",
		"eab24f88e6e20c881d8c11b7f70ee220fd19a94c586ec6bcead12a20e02cb6e4",
		"codex-code-mode-host-aarch64-apple-darwin",
		"0694f0e5c606a0015786cb94fb527b9526b4d892574cf5ba0e6bc7618cbc0d9d", 70_103_536},
}

// The bubblewrap of the Codex release is a static musl program, so it also runs on a GNU host.
var codexBwrapRows = []codexPinRow{
	{"linux-amd64",
		"https://github.com/openai/codex/releases/download/rust-v" + codexRelease + "/bwrap-x86_64-unknown-linux-musl.tar.gz",
		"e3968d3fdca4d9e078c118a52b2d0d76c7b55a03fc012cc210c544e9e60561d8",
		"bwrap-x86_64-unknown-linux-musl",
		"512b7d47b27de10e13e86525a03d43c1a85422021b013bb15dc6384ae51f6425", 492_984},
	{"linux-arm64",
		"https://github.com/openai/codex/releases/download/rust-v" + codexRelease + "/bwrap-aarch64-unknown-linux-musl.tar.gz",
		"930aa531c655619af55ba6ea0323bb739ffeb33a2fafd509c5b9a1706718b305",
		"bwrap-aarch64-unknown-linux-musl",
		"f5065eb8b9ddd9c89cac0ce79ed1aafab5841c7d9c3e73674c94724d6bf8f7c0", 529_304},
}

var codexNodeRows = []codexPinRow{
	{"linux-amd64",
		"https://nodejs.org/dist/v" + codexNodeRelease + "/node-v" + codexNodeRelease + "-linux-x64.tar.gz",
		"518674de2b621728a5e4486f5fb3b7d2900bb3cc4aa97969edaa463db99f9778",
		"node-v" + codexNodeRelease + "-linux-x64/bin/node",
		"d931c649850ffa7155b8ceffb400dc916ef325866e509cc52ae36e33e8fbb9a9", 150_348_872},
	{"linux-arm64",
		"https://nodejs.org/dist/v" + codexNodeRelease + "/node-v" + codexNodeRelease + "-linux-arm64.tar.gz",
		"80a330b35415382878df18d41afbd106ea89bfb3be0087d6608e289a14c5cc7d",
		"node-v" + codexNodeRelease + "-linux-arm64/bin/node",
		"de21e5b6e081aa16f86413aeba8c77fac44670cb6fe2748cc7c00329e6e6aa3a", 150_330_040},
	{"darwin-arm64",
		"https://nodejs.org/dist/v" + codexNodeRelease + "/node-v" + codexNodeRelease + "-darwin-arm64.tar.gz",
		"aec2514ea1ceb2ba52455e9ec65986f6749a06dd759e5db2a72e6889668c9735",
		"node-v" + codexNodeRelease + "-darwin-arm64/bin/node",
		"266dec4dce3a6cdcf5cdc38722a00cf5ae6a12cc51068d2a227655bbb75751ec", 147_366_176},
}

// The ripgrep of each platform, as Codex 0.172.0 pins it: a static musl program for Linux on
// amd64, and a GNU program on arm64, where the client's Node needs the GNU C Library anyway.
var codexRipgrepRows = []codexPinRow{
	{"linux-amd64",
		"https://github.com/BurntSushi/ripgrep/releases/download/" + codexRipgrepRelease + "/ripgrep-" + codexRipgrepRelease + "-x86_64-unknown-linux-musl.tar.gz",
		"33e15bcf1624b25cdd2a55813a47a2f95dbe126268203e76aa6a585d1e7b149c",
		"ripgrep-" + codexRipgrepRelease + "-x86_64-unknown-linux-musl/rg",
		"e62198eb19b136b88c330af83647b5a962cb99b6b1f066758568f12de1974849", 5_408_904},
	{"linux-arm64",
		"https://github.com/BurntSushi/ripgrep/releases/download/" + codexRipgrepRelease + "/ripgrep-" + codexRipgrepRelease + "-aarch64-unknown-linux-gnu.tar.gz",
		"a740b91c82eaf9914cfedd353572f2791cbe0162c84101ee0951058f4dcbc90d",
		"ripgrep-" + codexRipgrepRelease + "-aarch64-unknown-linux-gnu/rg",
		"e36d0eb52e70696bdf1781392722e05a21bb91d3b7b762ef5ec20e5df2ec687b", 4_506_992},
	{"darwin-arm64",
		"https://github.com/BurntSushi/ripgrep/releases/download/" + codexRipgrepRelease + "/ripgrep-" + codexRipgrepRelease + "-aarch64-apple-darwin.tar.gz",
		"3750b2e93f37e0c692657da574d7019a101c0084da05a790c83fd335bad973e4",
		"ripgrep-" + codexRipgrepRelease + "-aarch64-apple-darwin/rg",
		"a326a1fb48074202e9ad41e4cd1e389eeea372c8c6f7d7e80da81176d5d9430e", 4_014_576},
}

// adapterPart is one pinned archive whose listed members the launch uses. Its first member is
// stored under Stored and is the program of the entry. Other members of the archive that the pin
// does not list are skipped (stage 2, part 7, rule 7).
type adapterPart struct {
	URL, Asset, Version string
	ArchiveSHA256       [32]byte
	ArchiveSHA512       [64]byte
	ArchiveLimit        int64
	Member, Stored      string
	MemberSHA256        [32]byte
	MemberSize          int64
	// Nested preserves the runtime layout of an archive such as Cursor.
	Nested bool
	// Extras are further members of the same archive, each with its size and digest, stored in the
	// same entry under its own name.
	Extras []adapterPartMember
	// Companions are further archives whose one member each is stored in the same entry, beside
	// this part's member. Their URLs, assets, digests, members and stored names are used; their
	// versions are not.
	Companions []adapterPart
}

// adapterPartMember is one further member of a part's archive.
type adapterPartMember struct {
	Member, Stored string
	SHA256         [32]byte
	Size           int64
}

// validPartMembers reports whether every member of the part is stored under one name inside its
// entry, and no two members share a stored name.
func validPartMembers(part *adapterPart) bool {
	names := map[string]bool{}
	add := func(member adapterMember) bool {
		name := member.storedName()
		if name == "" || name == "." || name == ".." || filepath.IsAbs(name) || !filepath.IsLocal(name) || filepath.Clean(name) != name ||
			!part.Nested && filepath.Base(name) != name || names[name] {
			return false
		}
		names[name] = true
		return true
	}
	if !add(partMember(part)) {
		return false
	}
	for _, extra := range part.Extras {
		if extra.Stored == "" || !add(extraMember(extra)) {
			return false
		}
	}
	for i := range part.Companions {
		if !add(partMember(&part.Companions[i])) {
			return false
		}
	}
	for name := range names {
		for dir := filepath.Dir(name); dir != "."; dir = filepath.Dir(dir) {
			if names[dir] {
				return false
			}
		}
	}
	return true
}

// codexPins are the four parts of a Codex launch: the script, Node, Codex and ripgrep.
type codexPins struct {
	Script, Node, Codex, Ripgrep adapterPart
}

func (row codexPinRow) part(version, stored string) (adapterPart, bool) {
	part := adapterPart{URL: row.url, Version: version, Member: row.member, Stored: stored, MemberSize: row.size}
	if i := lastSlash(row.url); i >= 0 {
		part.Asset = row.url[i+1:]
	}
	for _, digest := range []struct {
		dst  *[32]byte
		text string
	}{{&part.ArchiveSHA256, row.archive}, {&part.MemberSHA256, row.digest}} {
		if n, err := hex.Decode(digest.dst[:], []byte(digest.text)); err != nil || n != len(digest.dst) {
			return adapterPart{}, false
		}
	}
	return part, part.Asset != ""
}

func lastSlash(text string) int {
	for i := len(text) - 1; i >= 0; i-- {
		if text[i] == '/' {
			return i
		}
	}
	return -1
}

// codexPinsForPlatform selects the parts of a target. Linux needs the GNU C Library for Node.
func codexPinsForPlatform(platform adapterPlatform) (codexPins, bool) {
	var name string
	switch {
	case platform.OS == "linux" && platform.GNU && (platform.Arch == "amd64" || platform.Arch == "arm64"):
		name = "linux-" + platform.Arch
	case platform.OS == "darwin" && platform.Arch == "arm64":
		name = "darwin-arm64"
	default:
		return codexPins{}, false
	}
	pins := codexPins{}
	var ok bool
	if pins.Script, ok = codexScriptRow.part("codex-acp-"+codexAdapterRelease, codexScriptName); !ok {
		return codexPins{}, false
	}
	for _, group := range []struct {
		rows    []codexPinRow
		dst     *adapterPart
		version string
		stored  string
	}{
		{codexNodeRows, &pins.Node, "node-" + codexNodeRelease, codexNodeName},
		{codexBinaryRows, &pins.Codex, "codex-" + codexRelease, codexBinaryName},
		{codexRipgrepRows, &pins.Ripgrep, "ripgrep-" + codexRipgrepRelease, codexRipgrepName},
	} {
		found := false
		for _, row := range group.rows {
			if row.platform == name {
				if *group.dst, found = row.part(group.version, group.stored); !found {
					return codexPins{}, false
				}
				break
			}
		}
		if !found {
			return codexPins{}, false
		}
	}
	for _, companion := range []struct {
		rows     []codexPinRow
		version  string
		stored   string
		required bool
	}{
		{codexHostRows, "codex-code-mode-host-" + codexRelease, codexHostName, true},
		{codexBwrapRows, "bwrap-" + codexRelease, codexBwrapName, platform.OS == "linux"},
	} {
		found := false
		for _, row := range companion.rows {
			if row.platform == name {
				part, ok := row.part(companion.version, companion.stored)
				if !ok {
					return codexPins{}, false
				}
				pins.Codex.Companions = append(pins.Codex.Companions, part)
				found = true
				break
			}
		}
		if !found && companion.required {
			return codexPins{}, false
		}
	}
	return pins, true
}

// bubblewrapCacheFolder is the folder of the adapter cache that holds the pinned bubblewrap of the
// sandbox, in an entry of its own (stage 2, part 12, rule 7). Its one member is stored as bwrap.
// The entry of Codex keeps its own copy beside codex, because Codex looks for it there (rule 8).
const bubblewrapCacheFolder = "bubblewrap"

// bubblewrapPinForPlatform selects the pinned bubblewrap of the sandbox: the bwrap of the Codex
// release, a static musl program that also runs on a GNU host. Only Linux has one.
func bubblewrapPinForPlatform(platform adapterPlatform) (adapterPart, bool) {
	if platform.OS != "linux" {
		return adapterPart{}, false
	}
	for _, row := range codexBwrapRows {
		if row.platform == "linux-"+platform.Arch {
			return row.part("bwrap-"+codexRelease, codexBwrapName)
		}
	}
	return adapterPart{}, false
}

// newBubblewrapCache returns the cache of the pinned bubblewrap in the adapter cache at cacheRoot.
// A resolution with install set fetches the archive of the part when the entry is missing.
func newBubblewrapCache(cacheRoot string, part adapterPart) *adapterCache {
	return &adapterCache{
		root: filepath.Join(cacheRoot, bubblewrapCacheFolder), part: &part,
		openArchive: func(ctx context.Context, _ string) (io.ReadCloser, error) { return adapterFetch(ctx, part.URL) },
	}
}
