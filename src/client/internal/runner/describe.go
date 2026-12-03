package runner

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

const harnessDescriptionLimit = 32768

type describer struct {
	// harness names the described harness. Empty means Claude Code.
	harness      string
	stateDir     string
	helper       string
	env          []string
	filter       OutputFilter
	resolve      func(context.Context, bool) (adapterLaunch, error)
	start        func(context.Context, guardSpec) (*guardProcess, error)
	startupLimit time.Duration
	// signIns fetches the sign-in that a description names, and signIn and signInID hold it while
	// the description runs (harness_home.go).
	signIns  SignInFetcher
	signIn   *harnessSignIn
	signInID string
}

func (d *describer) Describe(ctx context.Context, commandID string, command *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error) {
	report := &linkv1.HarnessDescribed{CommandId: commandID, Harness: command.GetHarness()}
	signIn, err := d.describeSignIn(ctx, command)
	if err == nil {
		d.signIn, d.signInID = signIn, command.GetSignInId()
	}
	var description *linkv1.HarnessDescription
	if err == nil {
		description, err = d.probe(ctx)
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
	var description *linkv1.HarnessDescription
	err = d.guarded(ctx, launch, cmp.Or(d.startupLimit, guardStartupLimit), func(ctx context.Context, process *guardProcess, dir *os.File) error {
		session, err := openHarnessSession(ctx, process, dir, d.harness, "")
		if err != nil {
			return err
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
	if description.SignedIn {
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
	journal := filepath.Join(d.stateDir, "runner", filepath.Base(path)+".json")
	remove := true
	defer func() {
		if remove {
			_ = os.Remove(journal)
			_ = os.Remove(journal + ".lease")
			_ = os.RemoveAll(path)
		}
	}()
	// A covered harness runs in a new harness folder of its own, which goes with the work
	// (stage 2, part 6, rule 27).
	launch, removeHome, err := d.withDescriptionHome(launch)
	if err != nil {
		return acpSetupFailed
	}
	defer func() { removeHome(!remove) }()

	physical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return acpSetupFailed
	}
	dir, err := os.Open(physical)
	if err != nil {
		return acpSetupFailed
	}
	defer dir.Close()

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
			remove = false
			result = errGuardUnproved
		}
	}()
	return work(ctx, process, dir)
}

func (d *describer) describeChoices(ctx context.Context, session *acpSession, version string) (*linkv1.HarnessDescription, error) {
	description := &linkv1.HarnessDescription{
		AdapterVersion: d.display(version),
		SignedIn:       session.signedIn(),
		Cut:            true,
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

func recognizedPermissionMode(id string) bool {
	switch id {
	case "plan", "default", "acceptEdits", "auto", "bypassPermissions":
		return true
	}
	return false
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
