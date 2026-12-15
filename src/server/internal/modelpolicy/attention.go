package modelpolicy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func overrideKey(src *v1.ModelLadderSource) string {
	if src.WorkOverrideKey != nil {
		k := workKey(src.WorkOverrideKey)
		return fmt.Sprintf("work/%s/%s/%s", k.Kind, k.Area, k.Complexity)
	}
	return "group/" + slotID(slot(src.GroupSlot))
}
func attentionID(src *v1.ModelLadderSource) string {
	k, id := scopeKind(src.Scope)
	h := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%s/%d", k, id, overrideKey(src), src.LadderRevision)))
	return hex.EncodeToString(h[:])
}
func (s *Service) recordFallbacks(ctx context.Context, tx *store.Tx, launch string, contextData []byte, out *v1.ModelResolution) error {
	for _, f := range out.ScopeFallbacks {
		id := attentionID(f.Source)
		kind, scopeID := scopeKind(f.Source.Scope)
		source, err := proto.Marshal(f.Source)
		if err != nil {
			return err
		}
		var occurrence uint64
		// One atomic upsert reopens a recovered revision and advances its failure generation.
		err = tx.QueryRow(ctx, `INSERT INTO model_policy_attention(id,scope_kind,scope_id,override_key,override_revision,source,state)
  VALUES($1,$2,$3,$4,$5,$6,'open') ON CONFLICT(scope_kind,scope_id,override_key,override_revision)
  DO UPDATE SET occurrence=CASE WHEN model_policy_attention.state='recovered' THEN model_policy_attention.occurrence+1 ELSE model_policy_attention.occurrence END,
  state='open',generation=model_policy_attention.generation+1,acknowledged=false,updated_at=transaction_timestamp()
  RETURNING occurrence`, id, kind, scopeID, overrideKey(f.Source), f.Source.LadderRevision, source).Scan(&occurrence)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO model_policy_attention_occurrences(item_id,occurrence) VALUES($1,$2) ON CONFLICT DO NOTHING`, id, occurrence); err != nil {
			return err
		}
		history, err := store.NewID()
		if err != nil {
			return err
		}
		f.AttentionItemId = id
		f.OccurrenceId = fmt.Sprint(occurrence)
		f.HistoryEntryId = history
		data, err := proto.Marshal(f)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO model_policy_attention_history(id,item_id,occurrence,launch_id,resolution_id,attempt_id,context,fallback) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, history, id, occurrence, launch, out.Id, out.AttemptId, contextData, data); err != nil {
			return err
		}
		if err = tx.RecordOnce(store.ChangeRef{Topic: "model_policy_attention", Key: id, Change: store.Saved}); err != nil {
			return err
		}
	}
	return nil
}

// ConfirmAttempt changes only the selected attempt's outcomes. Out-of-order reports cannot
// overwrite another launch, and selection alone never implies that a process ran.
func (s *Service) ConfirmAttempt(ctx context.Context, tx *store.Tx, resolutionID, attemptID string) error {
	if err := Lock(ctx, tx); err != nil {
		return err
	}

	var data []byte
	if err := tx.QueryRow(ctx, `SELECT resolution FROM model_policy_resolutions WHERE id=$1 AND attempt_id=$2`, resolutionID, attemptID).Scan(&data); err != nil {
		return err
	}
	out := &v1.ModelResolution{}
	if err := proto.Unmarshal(data, out); err != nil {
		return err
	}
	if out.Selection == nil {
		return invalid
	}
	var state string
	if err := tx.QueryRow(ctx, `SELECT state FROM model_policy_attempts WHERE resolution_id=$1 FOR UPDATE`, resolutionID).Scan(&state); err != nil {
		return err
	}
	if state == "refused" || state == "exhausted" || state == "ended" {
		return ErrAssignment
	}
	if _, err := tx.Exec(ctx, `UPDATE model_policy_attempts SET state='started',updated_at=transaction_timestamp() WHERE resolution_id=$1`, resolutionID); err != nil {
		return err
	}

	for _, f := range out.ScopeFallbacks {
		if f.Replacement == nil {
			return invalid
		}
		f.Replacement.LaunchConfirmed = true
		d, err := proto.Marshal(f)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE model_policy_attention_history SET fallback=$1 WHERE item_id=$2 AND resolution_id=$3 AND attempt_id=$4`, d, f.AttentionItemId, resolutionID, attemptID); err != nil {
			return err
		}
		if err = tx.RecordOnce(store.ChangeRef{Topic: "model_policy_attention", Key: f.AttentionItemId, Change: store.Saved}); err != nil {
			return err
		}
	}
	data, err := proto.Marshal(out)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE model_policy_resolutions SET resolution=$2 WHERE id=$1`, resolutionID, data)
	return err
}

// AttentionSummary labels the latest launch and counts launches independently of attempts.
type AttentionSummary struct {
	ID, State, LatestLaunchID           string
	Occurrence, Generation, LaunchCount uint64
	Latest                              *v1.ModelScopeFallback
}
type AttentionHistory struct {
	Sequence                              uint64
	ID, LaunchID, ResolutionID, AttemptID string
	Occurrence                            uint64
	Fallback                              *v1.ModelScopeFallback
}

func (s *Service) Attention(ctx context.Context, q Querier, id string) (AttentionSummary, error) {
	out := AttentionSummary{ID: id}
	err := q.QueryRow(ctx, `SELECT state,occurrence,generation,(SELECT count(DISTINCT launch_id) FROM model_policy_attention_history WHERE item_id=$1) FROM model_policy_attention WHERE id=$1`, id).Scan(&out.State, &out.Occurrence, &out.Generation, &out.LaunchCount)
	if err != nil {
		return out, err
	}
	var data []byte
	err = q.QueryRow(ctx, `SELECT launch_id,fallback FROM model_policy_attention_history WHERE item_id=$1 ORDER BY sequence DESC LIMIT 1`, id).Scan(&out.LatestLaunchID, &data)
	if err != nil {
		return out, err
	}
	out.Latest = &v1.ModelScopeFallback{}
	err = proto.Unmarshal(data, out.Latest)
	return out, err
}

// History uses an exclusive sequence cursor and caps each durable page at 100 entries.
func (s *Service) History(ctx context.Context, q Querier, id string, before uint64, limit int) ([]AttentionHistory, error) {
	if limit < 1 || limit > 100 {
		limit = 100
	}
	rows, err := q.Query(ctx, `SELECT sequence,id,occurrence,launch_id,resolution_id,attempt_id,fallback FROM model_policy_attention_history WHERE item_id=$1 AND ($2::bigint=0 OR sequence<$2) ORDER BY sequence DESC LIMIT $3`, id, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AttentionHistory
	for rows.Next() {
		var h AttentionHistory
		var data []byte
		if err = rows.Scan(&h.Sequence, &h.ID, &h.Occurrence, &h.LaunchID, &h.ResolutionID, &h.AttemptID, &data); err != nil {
			return nil, err
		}
		h.Fallback = &v1.ModelScopeFallback{}
		if err = proto.Unmarshal(data, h.Fallback); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// Recover checks every context in the open occurrence against fresh inventory and this exact
// override revision while holding the same lock as failures and settings edits.
func (s *Service) Recover(ctx context.Context, tx *store.Tx, id string) (bool, error) {
	if err := Lock(ctx, tx); err != nil {
		return false, err
	}
	if err := s.lockInventory(ctx, tx); err != nil {
		return false, err
	}
	var state string
	var occurrence, generation uint64
	var sourceData []byte
	if err := tx.QueryRow(ctx, `SELECT state,occurrence,generation,source FROM model_policy_attention WHERE id=$1 FOR UPDATE`, id).Scan(&state, &occurrence, &generation, &sourceData); err != nil {
		return false, err
	}
	if state != "open" {
		return false, nil
	}
	src := &v1.ModelLadderSource{}
	if err := proto.Unmarshal(sourceData, src); err != nil {
		return false, err
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT context FROM model_policy_attention_history WHERE item_id=$1 AND occurrence=$2`, id, occurrence)
	if err != nil {
		return false, err
	}
	var contexts [][]byte
	for rows.Next() {
		var b []byte
		if err = rows.Scan(&b); err != nil {
			rows.Close()
			return false, err
		}
		contexts = append(contexts, b)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, err
	}
	var evidence []*v1.ModelSourceRevisions
	for _, b := range contexts {
		var r ResolveRequest
		if err = json.Unmarshal(b, &r); err != nil {
			return false, err
		}
		req, revisions, err := s.request(ctx, tx, r.Request)
		if err != nil {
			return false, err
		}
		kind, scopeID := scopeKind(src.Scope)
		var exact []md.Scope
		for _, sc := range req.Scopes {
			if sc.Kind == kind && sc.ID == scopeID {
				exact = append(exact, sc)
			}
		}
		req.Scopes = exact
		result, err := s.catalog().Resolve(req)
		if err != nil {
			return false, err
		}
		if result.Selection == nil || attentionID(sourcePB(result.Selection.Source)) != id {
			return false, nil
		}
		evidence = append(evidence, revisions)
	}
	if len(contexts) == 0 {
		return false, nil
	}
	data, err := json.Marshal(evidence)
	if err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `UPDATE model_policy_attention SET state='recovered',recovered_at=transaction_timestamp(),recovery_evidence=$2,updated_at=transaction_timestamp() WHERE id=$1 AND state='open' AND generation=$3`, id, data, generation)
	if err != nil || tag.RowsAffected() != 1 {
		return false, err
	}
	if _, err = tx.Exec(ctx, `UPDATE model_policy_attention_occurrences SET closed_at=transaction_timestamp(),close_reason='recovered',recovery_evidence=$3 WHERE item_id=$1 AND occurrence=$2`, id, occurrence, data); err != nil {
		return false, err
	}
	return true, tx.RecordOnce(store.ChangeRef{Topic: "model_policy_attention", Key: id, Change: store.Saved})
}
func (s *Service) closeChangedItems(ctx context.Context, tx *store.Tx, old, next *v1.ScopedModelOverrides) error {
	kind, id := scopeKind(old.Scope)
	rows, err := tx.Query(ctx, `SELECT id,source FROM model_policy_attention WHERE scope_kind=$1 AND scope_id=$2 AND state IN ('open','recovered')`, kind, id)
	if err != nil {
		return err
	}
	type item struct {
		id   string
		data []byte
	}
	var items []item
	for rows.Next() {
		var i item
		if err = rows.Scan(&i.id, &i.data); err != nil {
			rows.Close()
			return err
		}
		items = append(items, i)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, i := range items {
		src := &v1.ModelLadderSource{}
		if err = proto.Unmarshal(i.data, src); err != nil {
			return err
		}
		var l *v1.ModelLadder
		if src.WorkOverrideKey != nil {
			for _, w := range next.WorkOverrides {
				if proto.Equal(w.Key, src.WorkOverrideKey) {
					l = w.Ladder
				}
			}
		} else {
			for _, g := range next.GroupSlots {
				if slotID(slot(g)) == slotID(slot(src.GroupSlot)) {
					l = g.Ladder
				}
			}
		}
		state := "superseded"
		if l == nil {
			state = "removed"
		} else if l.Revision == src.LadderRevision {
			continue
		}
		if _, err = tx.Exec(ctx, `UPDATE model_policy_attention SET state=$2,updated_at=transaction_timestamp() WHERE id=$1`, i.id, state); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE model_policy_attention_occurrences SET closed_at=transaction_timestamp(),close_reason=$2 WHERE item_id=$1 AND closed_at IS NULL`, i.id, state); err != nil {
			return err
		}
		if err = tx.RecordOnce(store.ChangeRef{Topic: "model_policy_attention", Key: i.id, Change: store.Saved}); err != nil {
			return err
		}
	}
	return nil
}
