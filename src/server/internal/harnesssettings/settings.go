package harnesssettings

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
)

const settingsTopic = "harness_settings"

var harnesses = []string{"claude", "codex", "antigravity", "cursor", "opencode"}

var errMigratedModels = store.NewDomainError("Use Models settings to change model preferences.")

func checkSettings(settings *webv1.HarnessSettings) (*webv1.HarnessSettings, error) {
	bad := connect.NewError(connect.CodeInvalidArgument, errors.New("The harness settings are invalid."))
	if settings == nil ||
		(settings.GetLeadHarness() != "" && !selection.SupportedHarness(settings.GetLeadHarness())) ||
		!selection.ValidOptionalIdentifier(settings.GetLeadModelId()) ||
		!selection.ValidOptionalIdentifier(settings.GetLeadEffortId()) {
		return nil, bad
	}
	rows := make(map[string]*webv1.HarnessDefault, len(harnesses))
	for _, row := range settings.GetHarnesses() {
		harness := row.GetHarness()
		if !selection.SupportedHarness(harness) || rows[harness] != nil ||
			!selection.ValidOptionalIdentifier(row.GetModelId()) || !selection.ValidOptionalIdentifier(row.GetEffortId()) {
			return nil, bad
		}
		switch row.GetRunMode() {
		case webv1.RunMode_RUN_MODE_INTERACTIVE:
			if !nativeLifecycleProven(harness) {
				return nil, connect.NewError(connect.CodeFailedPrecondition, errUnprovenHarness)
			}
			rows[harness] = row
		case webv1.RunMode_RUN_MODE_UNSPECIFIED, webv1.RunMode_RUN_MODE_ACP:
			rows[harness] = row
		default:
			return nil, bad
		}
	}
	out := proto.CloneOf(settings)
	out.Harnesses = nil
	for _, harness := range harnesses {
		row := &webv1.HarnessDefault{Harness: harness, RunMode: webv1.RunMode_RUN_MODE_ACP}
		if saved := rows[harness]; saved != nil {
			row.ModelId, row.EffortId = saved.ModelId, saved.EffortId
			if saved.GetRunMode() == webv1.RunMode_RUN_MODE_INTERACTIVE {
				row.RunMode = saved.GetRunMode()
			}
		}
		out.Harnesses = append(out.Harnesses, row)
	}
	return out, nil
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func readSettings(ctx context.Context, q querier) (*webv1.HarnessSettings, error) {
	var data []byte
	if err := q.QueryRow(ctx, `SELECT settings FROM harness_settings WHERE id = 1`).Scan(&data); err != nil {
		return nil, err
	}
	settings := &webv1.HarnessSettings{}
	if err := proto.Unmarshal(data, settings); err != nil {
		return nil, err
	}
	return checkSettings(settings)
}

func readInstalledSettings(ctx context.Context, q querier) (*webv1.HarnessSettings, error) {
	var installed bool
	if err := q.QueryRow(ctx, "SELECT to_regclass('harness_settings') IS NOT NULL").Scan(&installed); err != nil || !installed {
		return nil, err
	}
	return readSettings(ctx, q)
}

// Defaults reads the model and effort defaults for one harness.
func Defaults(ctx context.Context, q querier, harness string) (selection.Choice, error) {
	settings, err := readInstalledSettings(ctx, q)
	if err != nil {
		return selection.Choice{}, err
	}
	for _, row := range settings.GetHarnesses() {
		if row.GetHarness() == harness {
			return selection.Choice{Model: row.GetModelId(), Effort: row.GetEffortId()}, nil
		}
	}
	return selection.Choice{}, nil
}

func saveSettings(ctx context.Context, tx *store.Tx, settings *webv1.HarnessSettings) error {
	if err := preserveMigratedModels(ctx, tx, settings); err != nil {
		return err
	}
	data, err := proto.Marshal(settings)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE harness_settings SET settings = $1 WHERE id = 1`, data); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: settingsTopic, Key: "settings", Change: store.Saved})
}

// Model preferences move to Models once migration completes. Retain the historical
// fields for older readers while allowing the harness settings to change run modes.
func preserveMigratedModels(ctx context.Context, tx *store.Tx, settings *webv1.HarnessSettings) error {
	var installed, migrated bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('model_policy_migration') IS NOT NULL`).Scan(&installed); err != nil || !installed {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM model_policy_migration WHERE id=1)`).Scan(&migrated); err != nil || !migrated {
		return err
	}
	previous, err := readSettings(ctx, tx)
	if err != nil {
		return err
	}
	preserve := func(next **string, old *string) error {
		if *next != nil && (old == nil || **next != *old) {
			return errMigratedModels
		}
		*next = old
		return nil
	}
	for _, field := range []struct {
		next **string
		old  *string
	}{
		{&settings.LeadHarness, previous.LeadHarness},
		{&settings.LeadModelId, previous.LeadModelId},
		{&settings.LeadEffortId, previous.LeadEffortId},
	} {
		if err := preserve(field.next, field.old); err != nil {
			return err
		}
	}
	for _, next := range settings.Harnesses {
		for _, old := range previous.Harnesses {
			if next.Harness != old.Harness {
				continue
			}
			if err := preserve(&next.ModelId, old.ModelId); err != nil {
				return err
			}
			if err := preserve(&next.EffortId, old.EffortId); err != nil {
				return err
			}
		}
	}
	return nil
}
