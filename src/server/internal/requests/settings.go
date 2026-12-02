package requests

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ReadSettings returns the owner's permission settings, or their defaults when the owner never
// set them: automatic review for a lead and for a worker, and standing rules on.
func ReadSettings(ctx context.Context, q machines.Querier) (*webv1.PermissionSettings, error) {
	settings := &webv1.PermissionSettings{
		LeadLevel:   webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		WorkerLevel: webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		RulesAnswer: true,
	}
	var lead, worker int32
	err := q.QueryRow(ctx, `SELECT lead_level, worker_level, rules_answer FROM permission_settings WHERE id = 1`).
		Scan(&lead, &worker, &settings.RulesAnswer)
	if errors.Is(err, pgx.ErrNoRows) {
		return settings, nil
	}
	if err != nil {
		return nil, err
	}
	settings.LeadLevel, settings.WorkerLevel = webv1.PermissionLevel(lead), webv1.PermissionLevel(worker)
	return settings, nil
}

// WorkerLevel returns the level of a worker whose lead names none. The Agents part caps it by the
// lead's level.
func (s *Service) WorkerLevel(ctx context.Context, tx *store.Tx) (webv1.PermissionLevel, error) {
	settings, err := ReadSettings(ctx, tx)
	if err != nil {
		return 0, err
	}
	return settings.GetWorkerLevel(), nil
}

// SetPermissionSettings replaces the owner's permission settings.
func (s *Service) SetPermissionSettings(ctx context.Context, req *connect.Request[webv1.SetPermissionSettingsRequest]) (*connect.Response[webv1.SetPermissionSettingsResponse], error) {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in to continue."))
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	// An empty key would opt out of Store receipt validation.
	if len(keys) != 1 || keys[0] == "" {
		return nil, writeError(store.ErrInvalidRequestKey)
	}
	settings, err := s.setSettings(ctx, keys[0], req.Msg.GetSettings())
	if err != nil {
		return nil, writeError(err)
	}
	return connect.NewResponse(&webv1.SetPermissionSettingsResponse{Settings: settings}), nil
}

// setSettings runs the keyed write of SetPermissionSettings.
func (s *Service) setSettings(ctx context.Context, key string, settings *webv1.PermissionSettings) (*webv1.PermissionSettings, error) {
	if !validLevel(settings.GetLeadLevel()) || !validLevel(settings.GetWorkerLevel()) {
		return nil, errInvalidLevels
	}
	fingerprint, err := proto.MarshalOptions{Deterministic: true}.Marshal(settings)
	if err != nil {
		return nil, errInternal
	}
	const version = 1
	receipt := store.Request{
		Key: key, Caller: requestOwner, Procedure: lgtmv1connect.RequestServiceSetPermissionSettingsProcedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if _, err := tx.Exec(ctx, `
INSERT INTO permission_settings (id, lead_level, worker_level, rules_answer) VALUES (1, $1, $2, $3)
ON CONFLICT (id) DO UPDATE SET lead_level = EXCLUDED.lead_level, worker_level = EXCLUDED.worker_level,
    rules_answer = EXCLUDED.rules_answer`,
			int32(settings.GetLeadLevel()), int32(settings.GetWorkerLevel()), settings.GetRulesAnswer()); err != nil {
			return nil, err
		}
		if err := tx.RecordOnce(store.ChangeRef{Topic: settingsTopic, Key: settingsKey, Change: store.Saved}); err != nil {
			return nil, err
		}
		saved, err := ReadSettings(ctx, tx)
		if err != nil {
			return nil, err
		}
		return proto.Marshal(saved)
	})
	if err != nil {
		return nil, err
	}
	saved := new(webv1.PermissionSettings)
	if err := proto.Unmarshal(reply, saved); err != nil {
		return nil, errInternal
	}
	return saved, nil
}

func validLevel(level webv1.PermissionLevel) bool {
	return level >= webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY && level <= webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS
}
