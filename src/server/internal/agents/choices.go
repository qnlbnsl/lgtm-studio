package agents

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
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
	return nil
}

func (s *Service) applyHarnessFound(ctx context.Context, tx *store.Tx, machineID, choiceHarness string, report *linkv1.HarnessesFound) error {
	for _, harness := range report.GetHarnesses() {
		if harness.GetName() == choiceHarness && harness.GetVersion() != "" {
			return s.requestHarnessDescription(ctx, tx, machineID, choiceHarness)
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

func (s *Service) requestHarnessDescription(ctx context.Context, tx *store.Tx, machineID, choiceHarness string) error {
	command := &linkv1.Command{Action: &linkv1.Command_DescribeHarness{
		DescribeHarness: &linkv1.DescribeHarness{Harness: choiceHarness},
	}}
	commandID, err := s.commands.EnqueueCommand(ctx, tx, machineID, command, 5*time.Minute)
	if err != nil {
		return err
	}

	var id string
	err = tx.QueryRow(ctx, `
UPDATE harness_choices SET describe_command_id = $3
WHERE machine_id = $1 AND harness = $2 AND present
RETURNING id`, machineID, choiceHarness, commandID).Scan(&id)
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	id, err = store.NewID()
	if err != nil {
		return err
	}
	err = tx.QueryRow(ctx, `
INSERT INTO harness_choices (id, machine_id, harness, present, describe_command_id)
VALUES ($1, $2, $3, true, $4)
ON CONFLICT (machine_id, harness) DO UPDATE
SET present = true, describe_command_id = EXCLUDED.describe_command_id
RETURNING id`, id, machineID, choiceHarness, commandID).Scan(&id)
	if err != nil {
		return err
	}
	return recordHarnessChoice(ctx, tx, id, store.Saved)
}

// ApplyHarnessDescribed saves the result of the newest description command for this pair.
func (s *Service) ApplyHarnessDescribed(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.HarnessDescribed) error {
	if !leadHarness(report.GetHarness()) || report.GetCommandId() == "" {
		return nil
	}
	choice := harnessChoiceResult(report.GetHarness(), report)
	if choice == nil {
		return nil
	}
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
			SignedIn:            description.GetSignedIn(),
			Cut:                 description.GetCut(),
			Modes:               translateHarnessOptions(description.GetModes()),
			DefaultModelEfforts: translateHarnessOptions(description.GetDefaultModelEfforts()),
		}
		if translated.GetSignedIn() && !supportsLeadSelection(harness, translated, "", "") {
			return harnessChoiceFailure(webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER)
		}
		for _, model := range description.GetModels() {
			translated.Models = append(translated.Models, &webv1.HarnessModel{
				Id: model.GetId(), Label: model.GetLabel(), Efforts: translateHarnessOptions(model.GetEfforts()),
			})
		}
		return &webv1.HarnessChoice{Result: &webv1.HarnessChoice_Description{Description: translated}}
	}

	switch report.GetFailure() {
	case linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING:
		return harnessChoiceFailure(webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING)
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
