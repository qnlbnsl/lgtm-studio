package agents

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const choiceTopic = "harness_choices"

// ApplyHarnessesFound reconciles the reported installations of the lead harnesses under the machine lock.
func (s *Service) ApplyHarnessesFound(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.HarnessesFound) error {
	for _, choiceHarness := range leadHarnesses {
		if err := s.applyHarnessFound(ctx, tx, machineID, choiceHarness, report); err != nil {
			return err
		}
	}
	return harnesssettings.RecordCapabilityChange(tx)
}

func (s *Service) applyHarnessFound(ctx context.Context, tx *store.Tx, machineID, choiceHarness string, report *linkv1.HarnessesFound) error {
	for _, harness := range report.GetHarnesses() {
		if harness.GetName() == choiceHarness && harness.GetVersion() != "" {
			if err := s.requestHarnessDescription(ctx, tx, machineID, choiceHarness, true); err != nil {
				return err
			}
			if choiceHarness != "claude" {
				return nil
			}
			var id string
			if err := tx.QueryRow(ctx, "SELECT id FROM harness_choices WHERE machine_id = $1 AND harness = $2 AND present",
				machineID, choiceHarness).Scan(&id); err != nil {
				return err
			}
			if err := recordResumableLeads(ctx, tx, machineID, choiceHarness); err != nil {
				return err
			}
			return tx.RecordOnce(store.ChangeRef{Topic: choiceTopic, Key: id, Change: store.Saved})
		}
	}
	var id string
	err := tx.QueryRow(ctx, `
UPDATE harness_choices SET present = false, describe_command_id = NULL, result = NULL
WHERE machine_id = $1 AND harness = $2 AND present
RETURNING id`, machineID, choiceHarness).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := recordResumableLeads(ctx, tx, machineID, choiceHarness); err != nil {
		return err
	}
	return recordHarnessChoice(ctx, tx, id, store.Removed)
}

func (s *Service) requestHarnessDescription(ctx context.Context, tx *store.Tx, machineID, choiceHarness string, inventory bool) error {
	// The machine describes the harness with the preferred sign-in there (rule 37 of stage 2, part
	// 6). A harness without a usable sign-in is described without one, and the harness then reports
	// itself signed out.
	signIn, err := s.chooseLeadSignIn(ctx, tx, machineID, choiceHarness, nil)
	if err != nil {
		return err
	}
	// Only a passive scan can reuse an in-flight check. A failed launch, and a scan that
	// was requested after the check was queued, explicitly ask for new evidence.
	if inventory && s.signIns.Outcome != nil {
		pending, err := pendingInventoryCheck(ctx, tx, machineID, choiceHarness, signIn)
		if err != nil || pending {
			return err
		}
	}
	_, err = s.queueHarnessDescription(ctx, tx, machineID, choiceHarness, startSignInID(signIn), false)
	return err
}

// A scan triggered by a profile installation must not replace the command
// for that same account. PendingHarnessDescription excludes superseded secrets.
// A check that was queued before a requested scan may have read the harness as it
// was before the request, so the scan asks for another one. An installation reads the
// harness only after it ends, and its result belongs to its own command.
func pendingInventoryCheck(ctx context.Context, tx *store.Tx, machineID, harness string, signIn *SignInChoice) (bool, error) {
	var current string
	var rescanned bool
	err := tx.QueryRow(ctx, `SELECT hc.describe_command_id, EXISTS (
     SELECT FROM link_commands s WHERE s.machine_id=hc.machine_id AND s.action='scan_harnesses'
       AND s.seq>c.seq AND s.outcome IS NULL AND s.expires_at>now())
 FROM harness_choices hc
 JOIN link_commands c ON c.id=hc.describe_command_id AND c.machine_id=hc.machine_id
 WHERE hc.machine_id=$1 AND hc.harness=$2 AND hc.present AND c.outcome IS NULL AND c.expires_at>now()`, machineID, harness).Scan(&current, &rescanned)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	pending, err := link.PendingHarnessDescription(ctx, tx, machineID, harness, current)
	if err != nil || pending == nil || pending.RegistryId != "" || rescanned && !pending.Install {
		return false, err
	}
	if signIn == nil {
		return pending.SignInId == nil, nil
	}
	return pending.GetSignInId() == signIn.ID, nil
}

// RefreshHarnessSignIn describes an installed harness when its preferred sign-in differs from
// the last request. It reports whether a server sign-in now covers the installed pair.
// The caller holds the machine lock.
func (s *Service) RefreshHarnessSignIn(ctx context.Context, tx *store.Tx, machineID, harness string, signInID *string) (bool, error) {
	var changed bool
	err := tx.QueryRow(ctx, `
SELECT hc.sign_in_id IS DISTINCT FROM $3 OR EXISTS (
        SELECT FROM sign_in_machines AS m
        WHERE m.machine_id = $1 AND m.sign_in_id = $3 AND m.state = 'not_checked'
)
FROM harness_choices AS hc
WHERE hc.machine_id = $1 AND hc.harness = $2 AND hc.present`, machineID, harness, signInID).Scan(&changed)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if changed {
		if _, err := s.queueHarnessDescription(ctx, tx, machineID, harness, signInID, false); err != nil {
			return false, err
		}
	}
	return signInID != nil, nil
}

// QueueHarnessInstall requests an installation and tracks the resulting description. The caller
// checked the inventory and holds the machine lock.
func (s *Service) QueueHarnessInstall(ctx context.Context, tx *store.Tx, machineID, harness, localURL string) (string, error) {
	var pending bool
	err := tx.QueryRow(ctx, `
SELECT EXISTS (
  SELECT 1 FROM harness_installs
  WHERE machine_id = $1 AND harness = $2 AND state = 1
)`, machineID, harness).Scan(&pending)
	if err != nil {
		return "", err
	}
	if pending {
		return "", connect.NewError(connect.CodeFailedPrecondition, errors.New("This harness is already being installed on the machine."))
	}
	if harness == "opencode" {
		return s.queueProfileDescription(ctx, tx, machineID, &linkv1.DescribeHarness{Harness: harness, Install: true, LocalModelUrl: localURL})
	}
	signIn, err := s.chooseLeadSignIn(ctx, tx, machineID, harness, nil)
	if err != nil {
		return "", err
	}
	// A registry account only accepts a new model list from a profile
	// command bound to its delivered revision. An ordinary description
	// would update the machine card while leaving the account stale.
	if signIn != nil && signIn.Revision > 0 {
		var nativeProfile bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT FROM sign_ins WHERE id=$1 AND harness=$2 AND document_revision=$3
			AND registry_id IN ($2,$4) AND enabled
		)`, signIn.ID, harness, signIn.Revision, harness+"-acp").Scan(&nativeProfile); err != nil {
			return "", err
		}
		if nativeProfile {
			return s.queueRegistryProfile(ctx, tx, machineID, harness, signIn.ID, uint64(signIn.Revision))
		}
	}
	return s.queueHarnessDescription(ctx, tx, machineID, harness, startSignInID(signIn), true)
}

// PrepareRegistryProfile installs the Studio runtime for registry accounts with
// a native profile. Other agents continue to use their published ACP runtime.
func (s *Service) PrepareRegistryProfile(ctx context.Context, tx *store.Tx, machineID, harness, registryID, account string, revision uint64) error {
	if !leadHarness(harness) || (registryID != harness && registryID != harness+"-acp") {
		return nil
	}
	_, err := s.queueRegistryProfile(ctx, tx, machineID, harness, account, revision)
	return err
}

func (s *Service) queueRegistryProfile(ctx context.Context, tx *store.Tx, machineID, harness, account string, revision uint64) (string, error) {
	commandID, err := s.queueProfileDescription(ctx, tx, machineID, &linkv1.DescribeHarness{Harness: harness, SignInId: &account, AccountRevision: revision, Install: true})
	if err != nil {
		return "", err
	}
	// A result can arrive before the command receipt. For a missing profile,
	// mark this attempt pending until the result records its revision, even
	// when that result is a failure. Preserve an existing verified profile.
	_, err = tx.Exec(ctx, `UPDATE sign_in_machines SET registry_check_id=$3,
		description_revision=CASE WHEN harness_description IS NULL THEN 0 ELSE description_revision END
		WHERE sign_in_id=$1 AND machine_id=$2`, account, machineID, commandID)
	if err != nil {
		return "", err
	}
	return commandID, tx.RecordOnce(store.ChangeRef{Topic: "sign_ins", Key: account, Change: store.Saved})
}

func (s *Service) queueHarnessDescription(ctx context.Context, tx *store.Tx, machineID, choiceHarness string, signInID *string, install bool) (string, error) {
	return s.queueProfileDescription(ctx, tx, machineID, &linkv1.DescribeHarness{Harness: choiceHarness, SignInId: signInID, Install: install})
}

func (s *Service) queueProfileDescription(ctx context.Context, tx *store.Tx, machineID string, cmd *linkv1.DescribeHarness) (string, error) {
	choiceHarness, signInID := cmd.Harness, cmd.SignInId
	commandID, err := s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{Action: &linkv1.Command_DescribeHarness{DescribeHarness: cmd}}, 5*time.Minute)
	if err != nil {
		return "", err
	}

	var id string
	err = tx.QueryRow(ctx, `
UPDATE harness_choices SET describe_command_id = $3, sign_in_id = $4
WHERE machine_id = $1 AND harness = $2 AND present
RETURNING id`, machineID, choiceHarness, commandID, signInID).Scan(&id)
	if !errors.Is(err, pgx.ErrNoRows) {
		return commandID, err
	}

	id, err = store.NewID()
	if err != nil {
		return "", err
	}
	err = tx.QueryRow(ctx, `
INSERT INTO harness_choices (id, machine_id, harness, present, describe_command_id, sign_in_id)
VALUES ($1, $2, $3, true, $4, $5)
ON CONFLICT (machine_id, harness) DO UPDATE
SET present = true, describe_command_id = EXCLUDED.describe_command_id, sign_in_id = EXCLUDED.sign_in_id
RETURNING id`, id, machineID, choiceHarness, commandID, signInID).Scan(&id)
	if err != nil {
		return "", err
	}
	return commandID, recordHarnessChoice(ctx, tx, id, store.Saved)
}

// ApplyHarnessDescribed saves the result of the newest description command for this pair.
// A description that ran with a sign-in records its outcome for that sign-in on the machine, also
// a check of the Sign-ins part that is not the newest description (rule 40 of stage 2, part 6).
func (s *Service) ApplyHarnessDescribed(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.HarnessDescribed) error {
	if check := report.GetRegistryAccount(); check != nil {
		if check.Revision == 0 || s.signIns.Outcome == nil {
			return nil
		}
		command, err := link.PendingHarnessDescription(ctx, tx, machineID, report.GetHarness(), report.GetCommandId())
		if err != nil {
			return err
		}
		if command.GetRegistryId() == "" {
			return nil
		}
		if current, err := link.CurrentRegistryCheck(ctx, tx, machineID, report.CommandId, command, check.Revision); err != nil || !current {
			return err
		}
		if !check.Works {
			if _, known := webv1.RegistryCheckFailure_name[int32(check.Failure)]; !known {
				return link.ErrInvalidMessage
			}
			// A check that could not run says nothing about the account.
			// Retain a verified profile for this revision and retry the check.
			if check.Failure != webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED {
				tag, err := tx.Exec(ctx, `UPDATE sign_in_machines SET check_failure=$3
 WHERE sign_in_id=$1 AND machine_id=$2 AND state='works'
 AND description_revision=session_revision AND harness_description IS NOT NULL`, command.GetSignInId(), machineID, int32(check.Failure))
				if err != nil || tag.RowsAffected() != 0 {
					return err
				}
			}
		}
		if err := s.signIns.Outcome(ctx, tx, machineID, command.GetSignInId(), check.Works, nil); err != nil {
			return err
		}
		if !check.Works {
			_, err = tx.Exec(ctx, `UPDATE sign_in_machines SET check_failure=$3, harness_description=NULL WHERE sign_in_id=$1 AND machine_id=$2 AND state='refused'`,
				command.GetSignInId(), machineID, int32(check.Failure))
			return err
		}
		return s.PrepareRegistryProfile(ctx, tx, machineID, command.Harness, command.RegistryId, command.GetSignInId(), check.Revision)
	}
	if !leadHarness(report.GetHarness()) || report.GetCommandId() == "" {
		return nil
	}
	if s.signIns.Outcome != nil {
		cmd, err := link.PendingHarnessDescription(ctx, tx, machineID, report.Harness, report.CommandId)
		if err != nil {
			return err
		}
		if cmd.GetAccountRevision() != 0 {
			if current, err := link.CurrentRegistryCheck(ctx, tx, machineID, report.CommandId, cmd, cmd.AccountRevision); err != nil || !current {
				return err
			}
		}
	}
	choice := harnessChoiceResult(report.GetHarness(), report)
	if err := s.recordDescribedOutcome(ctx, tx, machineID, report, choice.GetDescription()); err != nil {
		return err
	}
	if choice == nil {
		return nil
	}
	var signInID *string
	err := tx.QueryRow(ctx, `
SELECT sign_in_id FROM harness_choices
WHERE machine_id = $1 AND harness = $2 AND describe_command_id = $3 AND present`,
		machineID, report.GetHarness(), report.GetCommandId()).Scan(&signInID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	choice.SignInId = signInID
	data, err := proto.Marshal(choice)
	if err != nil {
		return link.ErrInvalidMessage
	}
	var id string
	err = tx.QueryRow(ctx, `
UPDATE harness_choices SET result = $4
WHERE machine_id = $1 AND harness = $2 AND describe_command_id = $3 AND present
RETURNING id`, machineID, report.GetHarness(), report.GetCommandId(), data).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := recordResumableLeads(ctx, tx, machineID, report.GetHarness()); err != nil {
		return err
	}
	return recordHarnessChoice(ctx, tx, id, store.Saved)
}

func recordHarnessChoice(ctx context.Context, tx *store.Tx, id string, change store.Change) error {
	if link.UseFeedRefresh(ctx) {
		id, change = agentCollectionRefreshKey, store.Saved
	}
	return tx.RecordOnce(store.ChangeRef{Topic: choiceTopic, Key: id, Change: change})
}

func harnessChoiceResult(harness string, report *linkv1.HarnessDescribed) *webv1.HarnessChoice {
	if description := report.GetDescription(); description != nil {
		if !description.GetSignedIn() && len(description.GetModes()) == 0 &&
			len(description.GetDefaultModelEfforts()) == 0 && len(description.GetModels()) == 0 {
			return harnessChoiceFailure(webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT)
		}
		translated := &webv1.HarnessDescription{
			AdapterVersion:      description.GetAdapterVersion(),
			LocalModelFailure:   description.GetLocalModelFailure(),
			SignedIn:            description.GetSignedIn(),
			Cut:                 description.GetCut(),
			Modes:               translateHarnessOptions(description.GetModes()),
			DefaultModelEfforts: translateHarnessOptions(description.GetDefaultModelEfforts()),
		}
		// The levels come from the runner's profile of the harness (issue 272).
		for _, level := range description.GetLevels() {
			translated.Levels = append(translated.Levels, webv1.PermissionLevel(level))
		}
		if translated.GetSignedIn() && !supportsLeadSelection(harness, translated, "", "") {
			return harnessChoiceFailure(webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER)
		}
		for _, model := range description.GetModels() {
			if harness == "antigravity" && !antigravityModelAllowed(model.GetId(), model.GetLabel()) {
				continue
			}
			translated.Models = append(translated.Models, &webv1.HarnessModel{
				Id: model.GetId(), Label: model.GetLabel(), Efforts: translateHarnessOptions(model.GetEfforts()),
				CanonicalModel: model.CanonicalModel, ModelProvider: model.ModelProvider,
				NormalizedEffort: model.NormalizedEffort, FixedEffortSemantics: model.FixedEffortSemantics,
				LaunchTiers: append([]webv1.ModelLaunchTier(nil), model.LaunchTiers...),
			})
		}
		if harness == "antigravity" && len(description.GetModels()) > 0 && len(translated.Models) == 0 {
			return harnessChoiceFailure(webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER)
		}
		return &webv1.HarnessChoice{Result: &webv1.HarnessChoice_Description{Description: translated}}
	}

	switch report.GetFailure() {
	case linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING:
		choice := harnessChoiceFailure(webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING)
		choice.AdapterRefusal = report.GetAdapterRefusal()
		return choice
	case linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT:
		return harnessChoiceFailure(webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT)
	case linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER:
		return harnessChoiceFailure(webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER)
	default:
		return nil
	}
}

func harnessChoiceFailure(failure webv1.HarnessDescriptionFailure) *webv1.HarnessChoice {
	return &webv1.HarnessChoice{Result: &webv1.HarnessChoice_Failure{Failure: failure}}
}

func translateHarnessOptions(options []*linkv1.HarnessOption) []*webv1.HarnessOption {
	var translated []*webv1.HarnessOption
	for _, option := range options {
		translated = append(translated, &webv1.HarnessOption{Id: option.GetId(), Label: option.GetLabel()})
	}
	return translated
}
