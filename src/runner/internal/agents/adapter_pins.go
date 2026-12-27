package agents

import (
	"encoding/hex"
	"os"
	"runtime"
)

// The pinned release of the Agent Client Protocol (ACP) adapter for Claude Code.
// The release archives and both members were verified on 2026-12-22.
const (
	adapterReleaseRepository = "agentclientprotocol/claude-agent-acp"
	adapterReleaseTag        = "v0.119.2"
	adapterReleaseVersion    = "0.119.2"
	adapterMemberName        = "claude-agent-acp"
	adapterCompanionName     = "claude"
)

// adapterBuiltinsForVersion returns the plugins and skills that the companion of version 0.119.2
// carries inside its own binary.
//
// The clean-session preflight observed only a part of them. Which built-ins a session reports
// depends on the account: each built-in plugin and several bundled skills have a switch that the
// account's settings at Anthropic turn on, without any change on the machine. A built-in that the
// list lacked ended a start as adapter missing (issue 1819). The lists therefore hold every
// built-in plugin and every bundled skill that the companion of the pinned asset registers, as
// its registrations in the binary name them. A built-in plugin outside the list is known by its
// path and its source in the start report. A skill outside the list is accepted when its name has no plugin
// (acpStartReportProof.readMessage).
//
// The comparison by name relies on a verified adapter, strictMcpConfig and
// disabled account sync. The only optional settings source is the managed
// user profile. startBuiltins adds the skills supplied for this start.
func adapterBuiltinsForVersion(version string) acpBuiltins {
	if version != "0.119.2" {
		return acpBuiltins{}
	}
	return acpBuiltins{
		Plugins: []string{
			"cc-plugin-agents-md", "cc-plugin-claude-test", "cc-plugin-diff", "cc-plugin-easel",
			"cc-plugin-flag", "cc-plugin-flag-gate",
			"cc-plugin-hipaa-default", "cc-plugin-mermaid", "cc-plugin-mods-guide", "cc-plugin-plugin-authoring",
			"cc-plugin-privacy", "cc-plugin-responsive-mode", "cc-plugin-sec-default", "cc-plugin-telemetry",
			"cc-plugin-tips", "cc-plugin-verbs", "cc-plugin-you-should-know",
		},
		Skills: []string{
			"artifact-capabilities", "artifact-design", "artifact-diagramming", "batch", "claude-api",
			"claude-approvals", "claude-code-docs", "claude-in-chrome", "code-review", "commit",
			"cowork-plugin", "dataviz", "debug", "deep-research", "design", "design-sync", "doctor",
			"eval-builder", "explain-usage", "fewer-permission-prompts", "keybindings-help", "loop", "motion",
			"plugin-authoring", "pr", "run", "run-skill-generator", "schedule", "send-to-project",
			"setup-claude", "ship", "ship-local", "simplify", "steward", "update-config", "verify",
			"whiteboard", "workflow-authoring",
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
		"0a17566de066e66845f328516ac9aa0bb9831c9abc3232efdf8762359d4ef294",
		"749646540a2e459b093ad2d83d9bad4d540eae75f7452ac4e97488f7536a280d",
		"6242fc4c883d615fa49ad051efe64b5879bc8d580252cf5e85ebb6860ee64853", 143_343_954, 339_611_984},
	{"darwin-x64.zip",
		"f6fe77f61ccb7c2e723fcd554c1c244cdce3332d2817c32ccbc7a6eb61d52021",
		"347f415e02afa78c4227c6e18ef764cc12a5ad2df0d1137a0f3e87af41b2f54f",
		"fe99e8b15d56c7411accf28e98ad0d72975520690b4f609ff44e0438d7347ec9", 154_534_416, 318_132_368},
	{"linux-arm64.tar.gz",
		"aabd21e155e23adcc9ee79eb832ea5da3f7a5abf163638472b762c7c2a47cf64",
		"07c913aae636108ef2e402b358be43e89923403867bbfabda5ae5d5d71b64285",
		"9122e782be1afe2477fc686d38ef821670a92d5a9ae1b7a24835bf924b4d9947", 148_426_160, 350_545_480},
	{"linux-x64.tar.gz",
		"ab2a823c1f5d6c724b2fdea075ee8c7998f4a0507357d574c94f01cd71d36979",
		"f3bf3361fda9202a42e05ada4134de00297ed654821ca91ec973273a1556472e",
		"74c5538dddbdbacc701f55ada9b49f5b28790929678fcefe7e2e0c0331e48eb2", 164_964_880, 326_361_776},
	{"linux-arm64-musl.tar.gz",
		"f608095ad8607143fdddb5b4ddb9153c0bebe5f8a3fa1f46e50aa973fe7000bf",
		"35add35580ba9ba24ac431875d8d49a5e7114c15ace0db8f5d11e85a26b03887",
		"5e2998af7aca24fd14b62700389a056dcced847ebafc610a09e73c5002436b1c", 137_489_936, 341_865_496},
	{"linux-x64-musl.tar.gz",
		"1dcbdc0f06caa7123a9ce8fc17dbed25965ce3e2b8ca01cc40af0ded644d0fd8",
		"8d043acb57a0983116e50a23b8209df9aa18516a39e569235f97d2dce77531dc",
		"9379e8d2af9f9c0f5ee053d18facf0b6eac6b230fbf2333a519a030e4aff2b18", 151_027_280, 317_002_960},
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
