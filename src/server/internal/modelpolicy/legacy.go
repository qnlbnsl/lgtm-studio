package modelpolicy

import (
	"context"
	"fmt"
	"slices"
	"time"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// MigrateLegacy commits bounded batches, resuming completed scopes after a restart.
func (s *Service) MigrateLegacy(ctx context.Context) error {
	for {
		var done bool
		err := s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if err := s.migrateLegacyBatch(ctx, tx); err != nil {
				return err
			}
			return tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM model_policy_migration WHERE id=1)`).Scan(&done)
		})
		if err != nil || done {
			return err
		}
	}
}

// migrateLegacyBatch imports at most 100 project scopes, or the service scope.
// Original bytes, including conflicting lead complexities and inactive proposals,
// remain in the audit. No inventory guesses a choice.
func (s *Service) migrateLegacyBatch(ctx context.Context, tx *store.Tx) error {
	if err := Lock(ctx, tx); err != nil {
		return err
	}
	var done bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM model_policy_migration WHERE id=1)`).Scan(&done); err != nil || done {
		return err
	}
	record, err := readService(ctx, tx)
	if err != nil {
		return err
	}
	local, err := s.readScope(ctx, tx, "service", s.options.ServiceID)
	if err != nil {
		return err
	}
	var at time.Time
	if err = tx.QueryRow(ctx, `SELECT transaction_timestamp()`).Scan(&at); err != nil {
		return err
	}
	audit := func(kind, id, source string, original proto.Message, bad bool) error {
		data, e := proto.Marshal(original)
		if e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `INSERT INTO model_policy_migration_audit(scope_kind,scope_id,source,original,needs_valid_choice) VALUES($1,$2,$3,$4,$5)`, kind, id, source, data, bad)
		return e
	}
	add := func(target *v1.ScopedModelOverrides, key md.Key, harness string, choices []*v1.ModelChoice, replace bool) bool {
		var w *v1.ModelWorkOverride
		for _, existing := range target.WorkOverrides {
			if workKey(existing.Key) == key {
				w = existing
			}
		}
		if w == nil {
			w = &v1.ModelWorkOverride{Key: keyPB(key), Ladder: &v1.ModelLadder{Revision: target.Revision + 1, Origin: v1.ModelOrigin_MODEL_ORIGIN_USER_EDIT, SourceListVersion: s.list.ListVersion, AuthorUserId: "owner", SavedAt: timestamppb.New(at)}}
			target.WorkOverrides = append(target.WorkOverrides, w)
		}
		if replace {
			w.Ladder.Rungs = nil
		}
		for _, c := range choices {
			canonical := c.ModelId
			for _, m := range s.list.HarnessModels {
				if m.Harness == harness && m.ModelID == c.ModelId {
					canonical = m.Canonical
					break
				}
			}
			r := md.Rung{ID: fmt.Sprintf("legacy-%s-%d", harness, len(w.Ladder.Rungs)+1), Harness: harness, ModelID: c.ModelId, Canonical: canonical, Effort: c.EffortId, Tier: "standard", Origin: "user_edit"}
			duplicate := false
			for _, old := range w.Ladder.Rungs {
				v := rung(old)
				if v.Harness == r.Harness && v.ModelID == r.ModelID && v.Effort == r.Effort {
					duplicate = true
				}
			}
			if !duplicate {
				w.Ladder.Rungs = append(w.Ladder.Rungs, rungPB(r))
			}
		}
		return s.list.ValidateStoredLadder(key, ladder(w.Ladder)) != nil
	}
	var installed bool
	if err = tx.QueryRow(ctx, `SELECT to_regclass('harness_model_scopes') IS NOT NULL`).Scan(&installed); err != nil {
		return err
	}
	if installed {
		rows, e := tx.Query(ctx, `SELECT scope,rows FROM harness_model_scopes h
 WHERE scope<>'' AND NOT EXISTS (SELECT FROM model_policy_migration_scopes m WHERE m.scope=h.scope)
 ORDER BY scope LIMIT 100`)
		if e != nil {
			return e
		}
		type legacy struct {
			id   string
			data []byte
		}
		var levels []legacy
		for rows.Next() {
			var l legacy
			if e = rows.Scan(&l.id, &l.data); e != nil {
				rows.Close()
				return e
			}
			levels = append(levels, l)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		projectsPending := len(levels) > 0
		if !projectsPending {
			var l legacy
			if e = tx.QueryRow(ctx, `SELECT scope,rows FROM harness_model_scopes WHERE scope=''`).Scan(&l.id, &l.data); e != nil {
				return e
			}
			levels = append(levels, l)
		}
		for _, l := range levels {
			target := local
			if l.id != "" {
				target, e = s.readScope(ctx, tx, "project", l.id)
				if e != nil {
					return e
				}
			}
			table := &v1.ModelTable{}
			if e = proto.Unmarshal(l.data, table); e != nil {
				return e
			}
			kind, id := scopeKind(target.Scope)
			for _, row := range table.Overrides {
				bad := false
				if !row.Proposed && len(row.Choices) > 0 {
					for _, key := range legacyKeys(row) {
						bad = add(target, key, row.Harness, row.Choices, false) || bad
					}
				}
				if e = audit(kind, id, "harness_model_scopes", row, bad); e != nil {
					return e
				}
			}
			if l.id != "" && len(target.WorkOverrides) > 0 {
				target.Revision++
				target.SourceListVersion = s.list.ListVersion
				target.AuthorUserId = "owner"
				target.SavedAt = timestamppb.New(at)
				if e = s.saveScope(ctx, tx, target, "", nil); e != nil {
					return e
				}
			}
			if l.id != "" {
				if _, e = tx.Exec(ctx, `INSERT INTO model_policy_migration_scopes(scope) VALUES($1)`, l.id); e != nil {
					return e
				}
			}
		}
		if projectsPending {
			return nil
		}
	}
	if err = tx.QueryRow(ctx, `SELECT to_regclass('harness_settings') IS NOT NULL`).Scan(&installed); err != nil {
		return err
	}
	if installed {
		var data []byte
		if err = tx.QueryRow(ctx, `SELECT settings FROM harness_settings WHERE id=1`).Scan(&data); err != nil {
			return err
		}
		hs := &v1.HarnessSettings{}
		if err = proto.Unmarshal(data, hs); err != nil {
			return err
		}
		bad := false
		if hs.GetLeadModelId() != "" && hs.GetLeadHarness() != "" {
			for _, key := range md.Keys() {
				if key.Group() == md.Leads && key.Area == md.None {
					bad = add(local, key, hs.GetLeadHarness(), []*v1.ModelChoice{{ModelId: hs.GetLeadModelId(), EffortId: hs.GetLeadEffortId()}}, true) || bad
				}
			}
		}
		// Generic harness defaults previously filled only missing model identifiers. A configured
		// role row already supplied an identifier, so an unrelated generic default never masks it.
		for _, h := range hs.Harnesses {
			if h.GetModelId() == "" {
				continue
			}
			for _, key := range md.Keys() {
				if key.Group() != md.Leads || key.Area != md.None || hs.GetLeadModelId() != "" || h.Harness != hs.GetLeadHarness() {
					continue
				}
				exists := slices.ContainsFunc(local.WorkOverrides, func(w *v1.ModelWorkOverride) bool { return workKey(w.Key) == key })
				if !exists {
					bad = add(local, key, h.Harness, []*v1.ModelChoice{{ModelId: h.GetModelId(), EffortId: h.GetEffortId()}}, false) || bad
				}
			}
		}
		if err = audit("service", s.options.ServiceID, "harness_settings", hs, bad); err != nil {
			return err
		}
	}
	if git := record.GitMessages; git != nil {
		key := md.Key{Kind: md.GitMessages, Area: md.None, Complexity: md.ComplexityNone}
		bad := add(local, key, git.Harness, []*v1.ModelChoice{{ModelId: git.ModelId, EffortId: git.GetEffortId()}}, true)
		if err = audit("service", s.options.ServiceID, "git_messages", git, bad); err != nil {
			return err
		}
	}
	if len(local.WorkOverrides) > 0 {
		local.Revision++
		local.AuthorUserId = "owner"
		local.SavedAt = timestamppb.New(at)
		local.SourceListVersion = s.list.ListVersion
		if err = s.saveScope(ctx, tx, local, "", nil); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO model_policy_migration(id) VALUES(1)`)
	return err
}
func legacyKeys(row *v1.ModelRow) []md.Key {
	var out []md.Key
	for _, k := range md.Keys() {
		if row.Role == "lead" {
			if row.Complexity == "medium" && k.Group() == md.Leads && k.Area == md.None {
				out = append(out, k)
			}
		} else if string(k.Kind) == row.Role && string(k.Complexity) == row.Complexity {
			out = append(out, k)
		}
	}
	return out
}
