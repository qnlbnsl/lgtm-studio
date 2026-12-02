package runner

import (
	"encoding/hex"
	"os"
	"runtime"
)

// The pinned release of the Agent Client Protocol (ACP) adapter for Claude Code.
// The preflight of 2026-11-28 and 2026-11-29 accepted this release on Linux and macOS.
const (
	adapterReleaseRepository = "agentclientprotocol/claude-agent-acp"
	adapterReleaseTag        = "v0.113.0"
	adapterReleaseVersion    = "0.113.0"
	adapterMemberName        = "claude-agent-acp"
	adapterCompanionName     = "claude"
)

// adapterBuiltinsForVersion returns the plugins and skills that the companion of version 0.113.0
// carries inside its own binary.
//
// The clean-session preflight observed only a part of them. Which built-ins a session reports
// depends on the account: each built-in plugin and several bundled skills have a switch that the
// account's settings at Anthropic turn on, without any change on the machine. A built-in that the
// list lacked ended a start as adapter missing (issue 1819). The lists therefore hold every
// built-in plugin and every bundled skill that the companion of the pinned asset registers, as
// its registrations in the binary name them.
//
// Comparing plugins and skills by name is sound only while session/new sends
// an empty settingSources list with strictMcpConfig set to true and the adapter's
// hash is verified at launch. If any of those conditions is relaxed, include
// the plugin's path in the comparison.
func adapterBuiltinsForVersion(version string) acpBuiltins {
	if version != "0.113.0" {
		return acpBuiltins{}
	}
	return acpBuiltins{
		Plugins: []string{
			"cc-plugin-agents-md", "cc-plugin-claude-test", "cc-plugin-diff", "cc-plugin-easel",
			"cc-plugin-hipaa-default", "cc-plugin-mermaid", "cc-plugin-mods-guide", "cc-plugin-plugin-authoring",
			"cc-plugin-privacy", "cc-plugin-responsive-mode", "cc-plugin-sec-default", "cc-plugin-telemetry",
			"cc-plugin-tips", "cc-plugin-you-should-know",
		},
		Skills: []string{
			"artifact-capabilities", "artifact-design", "artifact-diagramming", "batch", "claude-api",
			"claude-approvals", "claude-code-docs", "claude-in-chrome", "code-review", "commit",
			"cowork-plugin", "dataviz", "debug", "deep-research", "design", "design-sync", "doctor",
			"explain-usage", "fewer-permission-prompts", "keybindings-help", "loop", "motion",
			"plugin-authoring", "pr", "run", "run-skill-generator", "schedule", "send-to-project",
			"setup-claude", "simplify", "update-config", "verify", "whiteboard", "workflow-authoring",
		},
	}
}

// adapterPlatform names a host target and the native loaders it can use.
type adapterPlatform struct {
	OS, Arch  string
	GNU, Musl bool
}

// adapterPin is one pinned release asset and its two members.
// The digest fields hold raw Secure Hash Algorithm 256-bit (SHA-256) digests.
// The zero pin stands for a target without a pinned asset.
type adapterPin struct {
	Asset, Version                 string
	ArchiveSHA256                  [32]byte
	AdapterSHA256, CompanionSHA256 [32]byte
	AdapterSize, CompanionSize     int64
}

type adapterPinRow struct {
	suffix, archive, adapter, companion string
	adapterSize, companionSize          int64
}

// The rows are the table of item 3 of the plan go-s5-client-runner.
var adapterPinRows = []adapterPinRow{
	{"darwin-arm64.zip",
		"68064a101b35cb4b671861270909435c083fdcd35701043394d6e376b192b482",
		"bf613014aa60443a256a2d8168544c02694f1015e09bbbd9c928955b331f63d9",
		"4874591dc39bff1188921b82cbeb8a44e3a33b0f92c888b3d43639b9344101f7", 92_660_610, 381_464_176},
	{"darwin-x64.zip",
		"3ecfe12daa3171bc9a2dbdb07b616ac053e360aa548f69c61f051b8450d9078b",
		"a4d625c2d5c3cac926865b94673d6f98f3ec8240ccb5d3c85f79773d1ab8da60",
		"b5248771cfdcdb2907f7382b748590c976439daffb4bb1f32f2888fc12a06eba", 101_724_464, 396_717_152},
	{"linux-arm64.tar.gz",
		"b695145e2ef07bb8ff9ce8aa9277e5538ff834a6c625fc4b5710116ded228abf",
		"252c45f913e0ceb5c89d9f8af27006e21d9c326641e145824cb12fe921718931",
		"3e5afea76cf6ed53f42076d8b175c4ee3d9ab34cd9b90452da115d21ad0d5d31", 112_708_600, 397_534_392},
	{"linux-x64.tar.gz",
		"493595c4caef6dfb5d20f187ae96f887188262a281b0db95bb794d1977ddaf02",
		"08c37743b14eb0b1c0624be581fa50e5c88771ebce990576498baafd756f9379",
		"4c00839cf46beb2b38ec310105f2d538f7f9321fe46c636299b74bcab94626b1", 112_679_088, 398_622_992},
	{"linux-arm64-musl.tar.gz",
		"1d0bc41870ea7eab5cd1c0d499143fc6ee8a47bdfa59cad0daf467166c32a04f",
		"c8fc9c46ab100d1d0a9bca9fc6e9b331a36eee6e29d969f609ac6a1a94a64d6d",
		"36bd0de0054eb2deff83d62b883e342a443aa3a82d030ec80dc7f9554df2a8d1", 105_127_128, 380_261_080},
	{"linux-x64-musl.tar.gz",
		"f57b8a21a9519f7864449f835a9d99dddebd630d94c352ebd23b946569f1a9b8",
		"618ccaf1b50fe6a65be0cfb64534d8325ab8e891da1c8b21777ff84d257877db",
		"731c86a34566a159eafcf612ecbf2263f70e46519919dd078a0b6fda0d0241a9", 106_272_280, 383_247_112},
}

// adapterPinForPlatform selects the pinned asset of a target.
// Linux prefers the GNU C Library when both it and musl are usable.
func adapterPinForPlatform(platform adapterPlatform) (adapterPin, bool) {
	var arch string
	switch platform.Arch {
	case "amd64":
		arch = "x64"
	case "arm64":
		arch = "arm64"
	default:
		return adapterPin{}, false
	}
	var suffix string
	switch platform.OS {
	case "darwin":
		suffix = "darwin-" + arch + ".zip"
	case "linux":
		switch {
		case platform.GNU:
			suffix = "linux-" + arch + ".tar.gz"
		case platform.Musl:
			suffix = "linux-" + arch + "-musl.tar.gz"
		default:
			return adapterPin{}, false
		}
	default:
		return adapterPin{}, false
	}
	for _, row := range adapterPinRows {
		if row.suffix != suffix {
			continue
		}
		pin := adapterPin{
			Asset: adapterMemberName + "-" + suffix, Version: adapterReleaseVersion,
			AdapterSize: row.adapterSize, CompanionSize: row.companionSize,
		}
		for _, digest := range []struct {
			dst  *[32]byte
			text string
		}{{&pin.ArchiveSHA256, row.archive}, {&pin.AdapterSHA256, row.adapter}, {&pin.CompanionSHA256, row.companion}} {
			if n, err := hex.Decode(digest.dst[:], []byte(digest.text)); err != nil || n != len(digest.dst) {
				return adapterPin{}, false
			}
		}
		return pin, true
	}
	return adapterPin{}, false
}

// The native loaders of the pinned Linux assets. The preflight recorded their host dependencies.
var adapterLinuxLoaders = map[string]struct{ gnu, musl []string }{
	"amd64": {[]string{"/lib64/ld-linux-x86-64.so.2", "/lib/x86_64-linux-gnu/ld-linux-x86-64.so.2"}, []string{"/lib/ld-musl-x86_64.so.1"}},
	"arm64": {[]string{"/lib/ld-linux-aarch64.so.1", "/lib/aarch64-linux-gnu/ld-linux-aarch64.so.1"}, []string{"/lib/ld-musl-aarch64.so.1"}},
}

// hostAdapterPlatform probes this host's target and its usable loaders.
func hostAdapterPlatform() adapterPlatform {
	platform := adapterPlatform{OS: runtime.GOOS, Arch: runtime.GOARCH}
	if platform.OS != "linux" {
		return platform
	}
	loaders := adapterLinuxLoaders[platform.Arch]
	usable := func(paths []string) bool {
		for _, path := range paths {
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				return true
			}
		}
		return false
	}
	platform.GNU, platform.Musl = usable(loaders.gnu), usable(loaders.musl)
	return platform
}
