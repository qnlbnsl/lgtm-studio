package settings

import (
	"context"
	"errors"
	"regexp"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const maxPortableRepositories = 1024

// A source code is only a label. Never resolve it against local repositories.
var portableLetters = regexp.MustCompile(`^[A-Z0-9]{2}[A-Z]{0,4}$`)

func portableHarness(id string) bool {
	switch id {
	case "claude", "codex", "antigravity", "cursor", "opencode":
		return true
	}
	return false
}

func validPortableSetup(setup *v1.PortableSetup) bool {
	if setup.GetVersion() != 1 || len(setup.ProtoReflect().GetUnknown()) != 0 ||
		setup.SiteCheckIntervalSeconds < 5 || setup.SiteCheckIntervalSeconds > 120 {
		return false
	}
	list := setup.Checklist
	if list == nil || len(list.ProtoReflect().GetUnknown()) != 0 ||
		len(list.Harnesses) > 5 || len(list.Repositories) > maxPortableRepositories {
		return false
	}
	harnesses := make(map[string]bool)
	for _, id := range list.Harnesses {
		if !portableHarness(id) || harnesses[id] {
			return false
		}
		harnesses[id] = true
	}
	codes := make(map[string]bool)
	for _, repo := range list.Repositories {
		if repo == nil || len(repo.ProtoReflect().GetUnknown()) != 0 || !portableLetters.MatchString(repo.Letters) || codes[repo.Letters] {
			return false
		}
		codes[repo.Letters] = true
	}
	return true
}

// GetPortableSetup builds a new projection from the active installation. In
// particular, an imported checklist never becomes a source of machine state.
func (s *Service) GetPortableSetup(ctx context.Context, _ *connect.Request[v1.GetPortableSetupRequest]) (*connect.Response[v1.GetPortableSetupResponse], error) {
	list := &v1.SetupChecklist{}
	setup := &v1.PortableSetup{Version: 1, SiteCheckIntervalSeconds: websiteCheckSeconds, Checklist: list}
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		current, err := Read(ctx, tx)
		if err != nil {
			return err
		}
		if current.SiteCheckIntervalSeconds != nil {
			setup.SiteCheckIntervalSeconds = current.GetSiteCheckIntervalSeconds()
		}
		rows, err := tx.Query(ctx, `
SELECT harness FROM harness_choices WHERE present
UNION SELECT harness FROM sign_ins ORDER BY harness`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			if portableHarness(id) {
				list.Harnesses = append(list.Harnesses, id)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		repos, err := tx.Query(ctx, `
SELECT letters, tracked FROM repositories WHERE NOT removed AND NOT scratch ORDER BY letters LIMIT $1`, maxPortableRepositories+1)
		if err != nil {
			return err
		}
		defer repos.Close()
		for repos.Next() {
			repo := &v1.PortableRepository{}
			if err := repos.Scan(&repo.Letters, &repo.Tracked); err != nil {
				return err
			}
			list.Repositories = append(list.Repositories, repo)
		}
		return repos.Err()
	})
	if err != nil {
		return nil, settingsError(err)
	}
	if !validPortableSetup(setup) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("This setup exceeds the portable backup format."))
	}
	return connect.NewResponse(&v1.GetPortableSetupResponse{Setup: setup}), nil
}

// RestorePortableSetup updates only the two portable fields under the settings
// lock. No repository, sign-in, runner or command is created by this operation.
func (s *Service) RestorePortableSetup(ctx context.Context, req *connect.Request[v1.RestorePortableSetupRequest]) (*connect.Response[v1.RestorePortableSetupResponse], error) {
	change := req.Msg
	if change.BaseRevision == 0 || len(change.ProtoReflect().GetUnknown()) != 0 ||
		(change.ClearChecklist && (change.Setup != nil || change.ReplaceChecklist)) ||
		(!change.ClearChecklist && !validPortableSetup(change.Setup)) {
		return nil, settingsError(errInvalid)
	}
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(change)
	if err != nil {
		return nil, settingsError(errInvalid)
	}
	receipt, err := ownerReceipt(req.Header(), lgtmv1connect.SettingsServiceRestorePortableSetupProcedure, data)
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		current, err := lockSettings(ctx, tx, change.BaseRevision)
		if err != nil {
			return nil, err
		}
		if (current.SetupChecklist != nil) != (change.ReplaceChecklist || change.ClearChecklist) {
			return nil, errChanged
		}
		if change.ClearChecklist {
			current.SetupChecklist = nil
		} else {
			current.SetupChecklist = change.Setup.Checklist
			current.SiteCheckIntervalSeconds = proto.Uint32(change.Setup.SiteCheckIntervalSeconds)
		}
		saved, err := saveRecord(ctx, tx, current)
		if err != nil {
			return nil, err
		}
		// Keep a failed website change failed. Advancing the settings revision
		// alone would otherwise present the listener change as pending again.
		if _, err := tx.Exec(ctx, "UPDATE website_access SET failed_revision = $1 WHERE failed_revision = $2", saved.Revision, change.BaseRevision); err != nil {
			return nil, err
		}
		return proto.Marshal(&v1.RestorePortableSetupResponse{Revision: saved.Revision})
	})
	if err != nil {
		return nil, settingsError(err)
	}
	var response v1.RestorePortableSetupResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, settingsError(err)
	}
	return connect.NewResponse(&response), nil
}
