package agents

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

const harnessDescriptionLimit = 32768

type describer struct {
	// harness names the described harness. Empty means Claude Code.
	harness      string
	stateDir     string
	guardJournal string
	helper       string
	env          []string
	filter       OutputFilter
	resolve      func(context.Context, bool) (adapterLaunch, error)
	start        func(context.Context, guardSpec) (*guardProcess, error)
	startupLimit time.Duration
	// signIns fetches the sign-in that a description names, and signIn and signInID hold it while
	// the description runs (harness_home.go).
	signIns     SignInFetcher
	signInStore SignInStore
	// A bound start verifies the subject before publishing a changed file.
	stageRenewal bool
	signIn       *harnessSignIn
	signInID     string
}

func (d *describer) Describe(ctx context.Context, commandID string, command *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error) {
	report := &linkv1.HarnessDescribed{CommandId: commandID, Harness: command.GetHarness()}
	signIn, err := d.describeSignIn(ctx, command)
	var description *linkv1.HarnessDescription
	if err == nil {
		probe := *d
		probe.signIn, probe.signInID = signIn, command.GetSignInId()
		probe.installing(ctx, command)
		if d.harness == openCodeHarness {
			description, err = probe.describeOpenCode(ctx, command)
		} else {
			description, err = probe.probe(ctx)
		}
	}
	if errors.Is(err, errGuardUnproved) {
		return nil, errGuardUnproved
	}
	if err == nil {
		report.Result = &linkv1.HarnessDescribed_Description{Description: description}
		return report, nil
	}
	failure := linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER
	switch {
	case errors.Is(err, errGuardAdapter):
		failure = linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING
		report.AdapterRefusal = guardAdapterRefusal(err)
	case errors.Is(err, acpSignedOut):
		failure = linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT
	}
	report.Result = &linkv1.HarnessDescribed_Failure{Failure: failure}
	return report, nil
}

func (d *describer) probe(ctx context.Context) (*linkv1.HarnessDescription, error) {
	if d.resolve == nil {
		return nil, errGuardAdapter
	}
	// An installation has its own five-minute transfer budget, so the guard's
	// setup deadline starts after the adapter is resolved.
	launch, err := d.resolve(ctx, true)
	if err != nil {
		return nil, err
	}
	if d.signIn != nil {
		signIn := *d.signIn
		launch.SignIn = &signIn
	}
	if d.harness == antigravityHarness {
		launch.Harness = antigravityHarness
		if !launch.AntigravityAuth.allows(launch.SignIn) {
			return nil, errAntigravityNotAdmitted
		}
	}
	var description *linkv1.HarnessDescription
	err = d.guarded(ctx, launch, cmp.Or(d.startupLimit, guardStartupLimit), func(ctx context.Context, process *guardProcess, dir *os.File) error {
		session, err := openHarnessSession(ctx, process, dir, d.harness, "")
		if err != nil {
			// Without a server sign-in, some adapters return a generic setup error
			// when they cannot open a session in the empty harness home.
			if signInHarness(d.harness) && d.signIn == nil && errors.Is(err, acpSetupFailed) {
				return acpSignedOut
			}
			return err
		}
		if d.harness == antigravityHarness && session.signedIn() {
			mode := harnessPermissionMode(antigravityHarness, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
			if err := session.setConfig(ctx, "mode", mode); err != nil {
				return err
			}
		}
		version := session.version
		if version == "" {
			version = launch.Version
		}
		description, err = d.describeChoices(ctx, session, version)
		return err
	})
	if err != nil {
		return nil, err
	}
	if description.SignedIn && !d.signIn.usesSharedMethod() {
		// The account and its limits are read once more, by the harness itself (usage.go).
		if err := d.attachUsage(ctx, launch, description); err != nil {
			return nil, err
		}
	}
	return description, nil
}

// guarded runs work on a process of launch under the guard, in a private folder of its own, within
// limit. Its error is errGuardUnproved when the process group could not be proven gone.
func (d *describer) guarded(ctx context.Context, launch adapterLaunch, limit time.Duration, work func(context.Context, *guardProcess, *os.File) error) (result error) {
	if !d.filter.complete() {
		// Without the filter, nothing that the harness says could be screened (issue 1781).
		return acpSetupFailed
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	path, err := os.MkdirTemp(d.stateDir, "describe-")
	if err != nil {
		return acpSetupFailed
	}
	startID := filepath.Base(path)
	journal := filepath.Join(d.stateDir, "runner", startID+".json")
	if d.guardJournal != "" {
		journal = d.guardJournal
	}
	remove := true
	defer func() {
		if remove {
			if err := sandbox.RemoveTempFolder(d.stateDir, startID); err != nil {
				result = errGuardJournal
				return
			}
			_ = os.Remove(journal)
			_ = os.Remove(journal + ".lease")
			_ = os.RemoveAll(path)
		}
	}()
	// A covered harness runs in a new harness folder of its own, which goes with the work
	// (stage 2, part 6, rule 27).
	source := launch.SignIn
	if !launch.Registry && !d.stageRenewal && source.needsClaudeRenewal() && d.signInStore != nil {
		unlock, err := d.claimClaudeRenewal(ctx, source)
		if err != nil {
			return err
		}
		defer unlock()
	}
	launch, removeHome, err := d.withDescriptionHome(ctx, launch)
	if errors.Is(err, acpSignedOut) {
		return err
	}
	if err != nil {
		return acpSetupFailed
	}
	defer func() {
		keep := !remove
		if !launch.Registry && launch.Harness == antigravityHarness && !keep {
			home := launch.SignIn.Home
			noteAntigravityChange(d.stateDir, home)
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), acpCleanupLimit)
			defer cancel()
			unlock, err := lockAntigravityRevisions(cleanup, d.stateDir)
			if err != nil {
				keep = true
			} else {
				keep = !renewAntigravityLocked(cleanup, d.stateDir, home, d.signInStore, d.signIns)
				if !keep {
					_ = removeAntigravityRevision(d.stateDir, home)
				}
				unlock()
			}
		}
		if !keep && !launch.Registry && source != nil && len(source.ClaudeCredentials) > 0 && d.signInStore != nil {
			if err := d.captureClaudeRenewal(ctx, source, launch.SignIn.Home); result == nil {
				result = err
			}
		}
		removeHome(keep)
	}()

	physical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return acpSetupFailed
	}
	dir, err := os.Open(physical)
	if err != nil {
		return acpSetupFailed
	}
	defer dir.Close()

	if !launch.Registry && launch.Harness == antigravityHarness &&
		writeAntigravitySettings(launch.SignIn.Home, dir.Name(), "", linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, launch.SignIn, nil) != nil {
		return acpSetupFailed
	}
	start := d.start
	if start == nil {
		start = startGuard
	}
	process, err := start(ctx, guardSpec{
		Helper: d.helper, Launch: launch, Env: d.env, Directory: dir,
		JournalPath: journal, StartupLimit: d.startupLimit,
	})
	if err != nil {
		// A start that returned no handle can still have left a recovery record.
		if _, statErr := os.Lstat(journal); !errors.Is(statErr, os.ErrNotExist) {
			cleanup, finish := context.WithTimeout(context.WithoutCancel(ctx), acpCleanupLimit)
			defer finish()
			if recoverGuard(cleanup, journal, nil) != nil {
				remove = false
				return errGuardUnproved
			}
		}
		return err
	}
	defer func() {
		stopErr := process.Stop()
		_ = process.Input.Close()
		_ = process.Output.Close()
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), acpCleanupLimit)
		defer cancel()
		if process.GroupGone(cleanup) != nil || stopErr != nil {
			// On a busy machine the processes can end after the supervisor's own limit.
			late, cancelLate := context.WithTimeout(context.WithoutCancel(ctx), lateProofLimit)
			defer cancelLate()
			if proveGroupGone(late, journal) != nil {
				remove = false
				result = errGuardUnproved
			}
		}
	}()
	return work(ctx, process, dir)
}

// lateProofLimit bounds the wait for processes that outlived their supervisor's limit.
var lateProofLimit = 20 * time.Second

// proveGroupGone asks the recovery of the record for the proof that the supervisor did not give,
// until ctx ends. It signals nothing, and it accepts only a group without any process.
func proveGroupGone(ctx context.Context, journal string) error {
	for {
		if err := recoverGuard(ctx, journal, nil); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return errGuardUnproved
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (d *describer) describeChoices(ctx context.Context, session *acpSession, version string) (*linkv1.HarnessDescription, error) {
	description := &linkv1.HarnessDescription{
		AdapterVersion: d.display(version),
		SignedIn:       session.signedIn(),
		Cut:            true,
		Levels:         harnessProfileOf(d.harness).offeredLevels(),
	}
	modes := d.screenOptions(session.selectConfig("mode"), harnessRecognizedMode(d.harness))
	efforts := d.screenOptions(session.selectConfig("thought_level"), nil)
	modelConfig := session.selectConfig("model")
	models := d.screenOptions(modelConfig, nil)
	// The description is one fitting prefix of the modes, the default model's efforts, the
	// default model and the remaining models, in that order. The first entry that does not fit
	// ends it, so no later entry is added and no later model is probed (issue 1780).
	cut := !appendDescriptionOptions(description, &description.Modes, modes) ||
		!appendDescriptionOptions(description, &description.DefaultModelEfforts, efforts)
	if !cut {
		for _, option := range models {
			if option.Id == modelConfig.Current {
				cut = !appendDescriptionModel(description, option, efforts)
				break
			}
		}
	}
	for _, option := range models {
		if cut {
			break
		}
		if option.Id == modelConfig.Current {
			continue
		}
		// The model itself must fit before the session is asked to change to it.
		if !appendDescriptionModel(description, option, nil) {
			cut = true
			break
		}
		model := description.Models[len(description.Models)-1]
		if err := session.setConfig(ctx, "model", option.Id); err != nil {
			if errors.Is(err, acpChoiceRefused) {
				// The account is refused this model, and the session keeps its previous one.
				description.Models = description.Models[:len(description.Models)-1]
				continue
			}
			if errors.Is(err, acpSignedOut) && !description.SignedIn {
				// The adapter can advertise choices while signed out and
				// require authentication to inspect an individual model.
				continue
			}
			return nil, err
		}
		cut = !appendDescriptionOptions(description, &model.Efforts, d.screenOptions(session.selectConfig("thought_level"), nil))
	}
	description.Cut = cut

	if description.SignedIn {
		if description.AdapterVersion == "" || !hasDescriptionMode(description.Modes, harnessDefaultMode(d.harness)) {
			return nil, acpSetupFailed
		}
	} else if len(description.Modes)+len(description.DefaultModelEfforts)+len(description.Models) == 0 {
		return nil, acpSignedOut
	}
	return description, nil
}

func (d *describer) screenOptions(config acpConfig, keep func(string) bool) []*linkv1.HarnessOption {
	var options []*linkv1.HarnessOption
	seen := make(map[string]bool)
	config.choices(func(choice acpConfigChoice) bool {
		if acpIdentifier(choice.ID, 128) && utf8.ValidString(choice.ID) && !seen[choice.ID] &&
			d.filter.SafeKey != nil && d.filter.SafeKey(choice.ID) && (keep == nil || keep(choice.ID)) {
			seen[choice.ID] = true
			options = append(options, &linkv1.HarnessOption{Id: choice.ID, Label: d.display(choice.Label)})
		}
		return false
	})
	return options
}

func (d *describer) display(text string) string {
	if d.filter.Display == nil {
		return ""
	}
	text = strings.ReplaceAll(strings.ToValidUTF8(text, "\uFFFD"), "\x00", "\uFFFD")
	text = d.filter.Display(text, 128)
	return text[:outputPrefix([]byte(text), 128)]
}

func hasDescriptionMode(modes []*linkv1.HarnessOption, required string) bool {
	for _, option := range modes {
		if option.Id == required {
			return true
		}
	}
	return false
}

func appendDescriptionOptions(description *linkv1.HarnessDescription, dst *[]*linkv1.HarnessOption, options []*linkv1.HarnessOption) bool {
	for _, option := range options {
		*dst = append(*dst, option)
		if proto.Size(description) > harnessDescriptionLimit {
			*dst = (*dst)[:len(*dst)-1]
			return false
		}
	}
	return true
}

func appendDescriptionModel(description *linkv1.HarnessDescription, option *linkv1.HarnessOption, efforts []*linkv1.HarnessOption) bool {
	model := &linkv1.HarnessModel{Id: option.Id, Label: option.Label}
	description.Models = append(description.Models, model)
	if proto.Size(description) > harnessDescriptionLimit {
		description.Models = description.Models[:len(description.Models)-1]
		return false
	}
	return appendDescriptionOptions(description, &model.Efforts, efforts)
}

// The installation of a harness on a machine (stage 2, part 10, rules 51 and 52). Every description
// installs the pinned parts of its harness into the runner's cache. A description with install set
// also streams the recipe of the parts and the course of the installation, and the link scans the
// machine again afterwards.

// adapterCompanionVersion is the version of Claude Code that the pinned adapter's archive carries
// as its companion: the companion of 0.119.2 answers --version with "2.1.355 (Claude Code)". The
// scan reports it for Claude Code that runs from the runner's cache.
const adapterCompanionVersion = "2.1.355"

// PinnedPart is one archive of the pinned parts of a harness on this machine, with the facts that
// the recipe of an installation shows.
type PinnedPart struct {
	Name, Version, Publisher, Licence string
	// Asset is the archive's file name, URL its address, and SHA256 its published checksum in
	// hexadecimal.
	Asset, URL, SHA256, SHA512 string
}

// PinnedEntry is one entry of the runner's cache of pinned parts: its folder, relative to the
// cache, and its members.
type PinnedEntry struct {
	Folder  string
	Members []PinnedMember
}

// PinnedMember is one file of an entry and its size.
type PinnedMember struct {
	Name string
	Size int64
}

// pinnedFact holds the display facts of a part that its pin does not hold.
type pinnedFact struct{ name, version, publisher, licence string }

var (
	claudePinnedFact = pinnedFact{"Claude Code " + adapterCompanionVersion + " · Claude Code ACP adapter", adapterReleaseVersion,
		"https://github.com/" + adapterReleaseRepository + "/releases/tag/" + adapterReleaseTag, "Apache-2.0 · Anthropic terms"}
	codexAdapterFact = pinnedFact{"Codex ACP adapter", codexAdapterRelease,
		"https://www.npmjs.com/package/@agentclientprotocol/codex-acp/v/" + codexAdapterRelease, "Apache-2.0"}
	codexNodeFact  = pinnedFact{"Node.js", codexNodeRelease, "https://nodejs.org/dist/v" + codexNodeRelease + "/", "MIT"}
	codexFact      = pinnedFact{"Codex", codexRelease, "https://github.com/openai/codex/releases/tag/rust-v" + codexRelease, "Apache-2.0"}
	codexHostFact  = pinnedFact{"Codex tool host", codexRelease, "https://github.com/openai/codex/releases/tag/rust-v" + codexRelease, "Apache-2.0"}
	codexBwrapFact = pinnedFact{"bubblewrap", codexRelease + " (Codex release)", "https://github.com/containers/bubblewrap", "LGPL-2.0-or-later"}
	ripgrepFact    = pinnedFact{"ripgrep", codexRipgrepRelease,
		"https://github.com/BurntSushi/ripgrep/releases/tag/" + codexRipgrepRelease, "MIT / Unlicense"}
)

// pinnedCaches returns the caches of a harness's pinned parts on this host, each with its root
// relative to the cache folder, and the version that the scan reports when every one is in place.
// A harness without pinned parts for this host has none.
func pinnedCaches(harness string) ([]*adapterCache, string) {
	platform := hostAdapterPlatform()
	switch harness {
	case "", claudeHarness:
		pin, ok := adapterPinForPlatform(platform)
		if !ok {
			return nil, ""
		}
		return []*adapterCache{{pin: pin}}, adapterCompanionVersion
	case codexHarness:
		pins, ok := codexPinsForPlatform(platform)
		if !ok {
			return nil, ""
		}
		var caches []*adapterCache
		for _, part := range []adapterPart{pins.Node, pins.Script, pins.Codex, pins.Ripgrep} {
			caches = append(caches, &adapterCache{root: codexHarness, part: &part})
		}
		return caches, codexRelease
	case antigravityHarness:
		if part, target, ok := antigravityPin(platform); ok && antigravityPinAdmitted(part, target) {
			return []*adapterCache{{root: antigravityHarness, part: &part}}, antigravityVersion
		}
	case openCodeHarness:
		if part, ok := openCodePin(platform); ok {
			rg := openCodeRGPin()
			return []*adapterCache{{root: openCodeHarness, part: &part}, {root: openCodeSearch, part: &rg}}, openCodeVersion
		}
	case cursorHarness:
		if part, ok := cursorPinForPlatform(platform); ok {
			return []*adapterCache{{root: cursorHarness, part: &part}}, cursorRelease
		}
	}
	return nil, ""
}

// PinnedEntries returns the entries that the pinned parts of a harness take in the runner's cache
// on this host, as a description publishes them.
func PinnedEntries(harness string) []PinnedEntry {
	caches, _ := pinnedCaches(harness)
	entries := make([]PinnedEntry, 0, len(caches))
	for _, cache := range caches {
		entry := PinnedEntry{Folder: pinnedEntryFolder(cache)}
		for _, member := range cache.members() {
			entry.Members = append(entry.Members, PinnedMember{Name: member.storedName(), Size: member.size})
		}
		entries = append(entries, entry)
	}
	return entries
}

// bundleSince returns when the newest file of a verified bundle was written on this machine. The files of
// an entry are written once, when it is installed. Without a readable file it returns now.
func bundleSince(launch adapterLaunch, now time.Time) time.Time {
	var newest time.Time
	for path := range launch.Members {
		info, err := os.Stat(path)
		if err != nil {
			return now
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	if newest.IsZero() {
		return now
	}
	return newest
}

func pinnedEntryFolder(cache *adapterCache) string {
	return filepath.Join(cache.root, cache.version()+"-"+cache.archiveChecksum())
}

// PinnedInCache reports whether every pinned part of a harness is published in the cache at
// cacheRoot, and the version that the scan then reports. It looks at the entries' modes and the
// members' modes and sizes only, so that a scan reads no archive; a start verifies each member's
// digest before it runs it.
func PinnedInCache(cacheRoot, harness string) (string, bool) {
	caches, version := pinnedCaches(harness)
	if len(caches) == 0 || !filepath.IsAbs(cacheRoot) || !privateAdapterDirectory(cacheRoot) {
		return "", false
	}
	for _, cache := range caches {
		if !privateAdapterDirectory(filepath.Join(cacheRoot, cache.root)) {
			return "", false
		}
		entry := filepath.Join(cacheRoot, pinnedEntryFolder(cache))
		members := cache.members()
		if !publishedAdapterDirectory(entry) {
			return "", false
		}
		if !verifyAdapterLayout(entry, members, cache.part != nil && cache.part.Nested) {
			return "", false
		}
		for _, member := range members {
			if !publishedAdapterPath(filepath.Join(entry, member.storedName()), member.size) {
				return "", false
			}
		}
	}
	return version, true
}

// PinnedParts returns the archives of a harness's pinned parts on this host, in the order of the
// recipe.
func PinnedParts(harness string) []PinnedPart {
	platform := hostAdapterPlatform()
	switch harness {
	case "", claudeHarness:
		pin, ok := adapterPinForPlatform(platform)
		if !ok {
			return nil
		}
		return []PinnedPart{pinnedPart(claudePinnedFact, pin.Asset,
			"https://github.com/"+adapterReleaseRepository+"/releases/download/"+adapterReleaseTag+"/"+pin.Asset, pin.ArchiveSHA256)}
	case codexHarness:
		pins, ok := codexPinsForPlatform(platform)
		if !ok {
			return nil
		}
		parts := []PinnedPart{
			pinnedPart(codexAdapterFact, pins.Script.Asset, pins.Script.URL, pins.Script.ArchiveSHA256),
			pinnedPart(codexNodeFact, pins.Node.Asset, pins.Node.URL, pins.Node.ArchiveSHA256),
			pinnedPart(codexFact, pins.Codex.Asset, pins.Codex.URL, pins.Codex.ArchiveSHA256),
		}
		for _, companion := range pins.Codex.Companions {
			fact := codexHostFact
			if companion.Stored == codexBwrapName {
				fact = codexBwrapFact
			}
			parts = append(parts, pinnedPart(fact, companion.Asset, companion.URL, companion.ArchiveSHA256))
		}
		return append(parts, pinnedPart(ripgrepFact, pins.Ripgrep.Asset, pins.Ripgrep.URL, pins.Ripgrep.ArchiveSHA256))
	case antigravityHarness:
		if part, _, ok := antigravityPin(platform); ok {
			return []PinnedPart{{Name: "Antigravity CLI", Version: antigravityVersion, Publisher: "https://antigravity.google/cli/", Licence: "Google Antigravity Terms of Service",
				Asset: part.Asset, URL: part.URL, SHA512: hex.EncodeToString(part.ArchiveSHA512[:])}}
		}
	case openCodeHarness:
		if part, ok := openCodePin(platform); ok {
			rg := openCodeRGPin()
			return []PinnedPart{pinnedPart(pinnedFact{"OpenCode", openCodeVersion, "https://opencode.ai", "MIT"}, part.Asset, part.URL, part.ArchiveSHA256),
				pinnedPart(pinnedFact{"ripgrep", rg.Version, "https://www.npmjs.com/package/@vscode/ripgrep-linux-x64", "MIT / Unlicense"}, rg.Asset, rg.URL, rg.ArchiveSHA256)}
		}
	case cursorHarness:
		if part, ok := cursorPinForPlatform(platform); ok {
			fact := pinnedFact{"Cursor", cursorRelease, "https://cursor.com/install", "Cursor terms"}
			return []PinnedPart{pinnedPart(fact, part.Asset, part.URL, part.ArchiveSHA256)}
		}
	}
	return nil
}

func pinnedPart(fact pinnedFact, asset, url string, digest [32]byte) PinnedPart {
	return PinnedPart{Name: fact.name, Version: fact.version, Publisher: fact.publisher, Licence: fact.licence,
		Asset: asset, URL: url, SHA256: hex.EncodeToString(digest[:])}
}

// InstallRecipe returns the recipe of a harness's pinned parts on this host, which the output of
// an installation starts with: each part's name, version, publisher's page, licence, checksum and
// install commands, in the words of the install dialog. The runner itself fetches each archive,
// checks its checksum and unpacks the pinned members into its cache; the commands do the same by
// hand.
func InstallRecipe(harness string) []byte {
	var recipe strings.Builder
	for _, part := range PinnedParts(harness) {
		extract := "tar -xf " + part.Asset
		if strings.HasSuffix(part.Asset, ".zip") {
			extract = "unzip " + part.Asset
		}
		check, checksum := "sha256sum", part.SHA256
		if part.SHA512 != "" {
			check, checksum = "sha512sum", part.SHA512
		}
		fmt.Fprintf(&recipe, "%s\nVersion: %s\nPublisher's page: %s\nLicence: %s\nChecksum: %s\nInstall commands:\n"+
			"curl --fail --location --output %s %s &&\necho \"%s  %s\" | %s --check &&\n%s\n\n",
			part.Name, part.Version, part.Publisher, part.Licence, checksum,
			part.Asset, part.URL, checksum, part.Asset, check, extract)
	}
	return []byte(recipe.String())
}

type installProgressKey struct{}
type installProgress struct {
	send func(*linkv1.HarnessInstallOutput)
	last time.Time
	// opened counts the archives that this attempt began to fetch, and archives is how many the bundle has.
	opened, archives int
}

// WithInstallProgress reports progress across all the archives of one description.
func WithInstallProgress(ctx context.Context, send func(*linkv1.HarnessInstallOutput)) context.Context {
	return context.WithValue(ctx, installProgressKey{}, &installProgress{send: send})
}

func (p *installProgress) percent(value uint32) {
	if time.Since(p.last) < time.Second {
		return
	}
	p.last = time.Now()
	if p.archives > 0 {
		value = min(uint32((p.opened-1)*100+int(value))/uint32(p.archives), 100)
	}
	p.send(&linkv1.HarnessInstallOutput{DownloadPercent: &value})
}

type installOutputKey struct{}

// WithInstallOutput gives a description with install set the writer of its output. The link
// sends each piece as HarnessInstallOutput.
func WithInstallOutput(ctx context.Context, write func([]byte)) context.Context {
	return context.WithValue(ctx, installOutputKey{}, write)
}

// installing wraps the resolution of a description with install set: before it, the output holds
// the recipe; after it, whether the pinned parts are installed.
func (d *describer) installing(ctx context.Context, command *linkv1.DescribeHarness) {
	write, _ := ctx.Value(installOutputKey{}).(func([]byte))
	if !command.GetInstall() || write == nil || d.resolve == nil {
		return
	}
	resolve, done := d.resolve, false
	d.resolve = func(ctx context.Context, install bool) (adapterLaunch, error) {
		if done || !install {
			return resolve(ctx, install)
		}
		done = true
		progress, _ := ctx.Value(installProgressKey{}).(*installProgress)
		if progress != nil {
			_, version := pinnedCaches(d.harness)
			progress.archives = len(PinnedParts(d.harness))
			if version != "" {
				progress.send(&linkv1.HarnessInstallOutput{Version: version})
			}
		}
		write(InstallRecipe(d.harness))
		write([]byte("Installing the pinned parts.\n"))
		launch, err := resolve(ctx, install)
		if err == nil && progress != nil {
			progress.send(&linkv1.HarnessInstallOutput{Downloaded: timestamppb.New(bundleSince(launch, time.Now()))})
		}
		if errors.Is(err, errAntigravityNotAdmitted) {
			write([]byte("This Antigravity target is not admitted.\n"))
		} else if err != nil {
			write([]byte("The installation failed.\n"))
		} else if d.harness != openCodeHarness {
			write([]byte("Installed.\n"))
		}
		return launch, err
	}
}
