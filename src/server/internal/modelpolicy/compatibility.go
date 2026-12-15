package modelpolicy

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"time"

	"connectrpc.com/connect"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s *Service) legacyScope(project string) *v1.ModelDefaultsScope {
	if project != "" {
		return scopePB("project", project)
	}
	return scopePB("service", s.options.ServiceID)
}

// SaveModelRow translates a deprecated owner edit to exact new work ladders. It never writes
// harness_model_scopes and never turns an agent proposal into a persistent preference.
func (s *Service) SaveModelRow(ctx context.Context, r *connect.Request[v1.SaveModelRowRequest]) (*connect.Response[v1.SaveModelRowResponse], error) {
	target := s.legacyScope(r.Msg.GetProjectId())
	var actor string
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var e error
		actor, e = s.authorize(ctx, tx, target, true)
		return e
	})
	if err != nil {
		return nil, publicError(err)
	}
	keys := r.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, publicError(store.ErrInvalidRequestKey)
	}
	b, _ := proto.MarshalOptions{Deterministic: true}.Marshal(r.Msg)
	h := sha256.Sum256(b)
	_, err = s.options.Store.WriteOnce(ctx, store.Request{Caller: actor, Key: keys[0], Procedure: lgtmv1connect.HarnessSettingsServiceSaveModelRowProcedure, ReceiptSafe: true, FingerprintVersion: 1, Fingerprints: map[int16][]byte{1: h[:]}}, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		actor, e := s.authorize(ctx, tx, target, true)
		if e != nil {
			return nil, e
		}
		if e = Lock(ctx, tx); e != nil {
			return nil, e
		}
		if e = s.lockInventory(ctx, tx); e != nil {
			return nil, e
		}
		v, e := s.View(ctx, tx, &v1.WatchModelDefaultsRequest{Scope: target})
		if e != nil {
			return nil, e
		}
		if v.Local.Revision != r.Msg.BaseRevision {
			return nil, changed
		}
		row := r.Msg.Row
		if row == nil || row.Proposed || row.ProposedBy != "" || len(row.Choices) > 32 || row.Harness == "" || len(row.Harness) > 32 {
			return nil, invalid
		}
		keys := legacyKeys(row)
		if len(keys) == 0 {
			return nil, invalid
		}
		next := proto.CloneOf(v.Local)
		_, inv, project, repository, e := s.load(ctx, tx, target)
		if e != nil {
			return nil, e
		}
		req := md.Request{ServiceID: s.options.ServiceID, ProjectID: project, RepositoryID: repository, UseConfiguredRunModes: true, Inventory: inv.Placements, InventoryRevision: inv.Revision}
		var at time.Time
		if e = tx.QueryRow(ctx, `SELECT transaction_timestamp()`).Scan(&at); e != nil {
			return nil, e
		}
		for _, key := range keys {
			req.Key = key
			var old *v1.ModelLadder
			for _, w := range next.WorkOverrides {
				if workKey(w.Key) == key {
					old = w.Ladder
				}
			}
			l := proto.CloneOf(old)
			if l == nil {
				l = &v1.ModelLadder{}
			}
			insertion := len(l.Rungs)
			for i, v := range l.Rungs {
				if v.GetSelection().GetHarness() == row.Harness {
					insertion = i
					break
				}
			}
			l.Rungs = slices.DeleteFunc(l.Rungs, func(v *v1.ModelLadderRung) bool { return v.GetSelection().GetHarness() == row.Harness })
			remaining := slices.Clone(l.Rungs)
			l.Rungs = nil
			for i, c := range row.Choices {
				canonical := ""
				for _, hm := range s.catalog().HarnessModels {
					if hm.Harness == row.Harness && hm.ModelID == c.GetModelId() {
						canonical = hm.Canonical
					}
				}
				rung := md.Rung{ID: fmt.Sprintf("compat-%s-%d", row.Harness, i+1), Harness: row.Harness, ModelID: c.GetModelId(), Canonical: canonical, Effort: c.GetEffortId(), Tier: "standard", Origin: "user_edit"}
				l.Rungs = append(l.Rungs, rungPB(rung))
			}
			insertion = min(insertion, len(remaining))
			added := l.Rungs
			l.Rungs = append(slices.Clone(remaining[:insertion]), added...)
			l.Rungs = append(l.Rungs, remaining[insertion:]...)
			if e = s.validateEditedLadder(req, l, v.Local, md.Slot{}, keyPB(key)); e != nil {
				return nil, e
			}
			next.WorkOverrides = slices.DeleteFunc(next.WorkOverrides, func(w *v1.ModelWorkOverride) bool { return workKey(w.Key) == key })
			if len(l.Rungs) > 0 {
				l.Revision = next.Revision + 1
				l.Origin = v1.ModelOrigin_MODEL_ORIGIN_USER_EDIT
				l.AuthorUserId = actor
				l.SavedAt = timestamppb.New(at)
				l.SourceListVersion = s.list.ListVersion
				next.WorkOverrides = append(next.WorkOverrides, &v1.ModelWorkOverride{Key: keyPB(key), Ladder: l})
			}
		}
		next.Revision++
		next.SourceListVersion = s.list.ListVersion
		next.AuthorUserId = actor
		next.SavedAt = timestamppb.New(at)
		if validateScopeEdit(v.Local, next) != nil {
			return nil, invalid
		}
		if e = s.closeChangedItems(ctx, tx, v.Local, next); e != nil {
			return nil, e
		}
		if e = s.saveScope(ctx, tx, next, "", nil); e != nil {
			return nil, e
		}
		return []byte{}, nil
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&v1.SaveModelRowResponse{}), nil
}

// legacyTable exposes only policy ladders; it never reintroduces old registry defaults.
func legacyTable(v *v1.ResolvedModelDefaults) *v1.ModelTable {
	out := &v1.ModelTable{Revision: v.Local.Revision}
	rows := func(sc *v1.ScopedModelOverrides) []*v1.ModelRow {
		var out []*v1.ModelRow
		for _, w := range sc.WorkOverrides {
			key := workKey(w.Key)
			role := string(key.Kind)
			complexity := string(key.Complexity)
			if key.Group() == md.Leads {
				if key.Kind != md.ProjectLead || key.Area != md.None {
					continue
				}
				role = "lead"
				complexity = "medium"
			}
			if key.Kind == md.Builder && key.Area != "backend" {
				continue
			}
			if key.Kind == md.GitMessages {
				continue
			}
			for _, r := range w.Ladder.GetRungs() {
				h := r.GetSelection().GetHarness()
				var row *v1.ModelRow
				for _, x := range out {
					if x.Harness == h && x.Role == role && x.Complexity == complexity {
						row = x
					}
				}
				if row == nil {
					row = &v1.ModelRow{Harness: h, Role: role, Complexity: complexity}
					out = append(out, row)
				}
				row.Choices = append(row.Choices, &v1.ModelChoice{ModelId: r.Selection.ModelId, EffortId: r.Selection.EffortId})
			}
		}
		return out
	}
	out.Overrides = rows(v.Local)
	// The compatibility view cannot encode areas or group origins. Its effective rows use the
	// selected complete ladder at the first applicable scope, preserving all of that ladder's rungs.
	for _, preview := range v.Previews {
		k := workKey(preview.Key)
		if k.Kind == md.Builder && k.Area != "backend" || k.Group() == md.Leads && k.Kind != md.ProjectLead || k.Group() == md.Leads && k.Area != md.None || k.Kind == md.GitMessages {
			continue
		}
		res := preview.Resolution
		if res.WinningSource == nil {
			continue
		}
		var ladder *v1.ModelLadder
		for _, sc := range append([]*v1.ScopedModelOverrides{v.Local}, v.Inherited...) {
			if !proto.Equal(sc.Scope, res.WinningSource.Scope) {
				continue
			}
			for _, w := range sc.WorkOverrides {
				if proto.Equal(w.Key, res.WinningSource.WorkOverrideKey) {
					ladder = w.Ladder
				}
			}
			for _, g := range sc.GroupSlots {
				if res.WinningSource.GroupSlot != nil && slotID(slot(g)) == slotID(slot(res.WinningSource.GroupSlot)) {
					ladder = g.Ladder
				}
			}
		}
		if ladder == nil && res.Selection != nil {
			ladder = &v1.ModelLadder{Rungs: []*v1.ModelLadderRung{{Selection: res.Selection}}}
		}
		if ladder != nil {
			temp := &v1.ScopedModelOverrides{WorkOverrides: []*v1.ModelWorkOverride{{Key: preview.Key, Ladder: ladder}}}
			out.Effective = append(out.Effective, rows(temp)...)
		}
	}
	return out
}
func (s *Service) WatchModels(ctx context.Context, r *connect.Request[v1.WatchModelsRequest], stream *connect.ServerStream[v1.WatchModelsResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	if s.options.Follower == nil {
		return connect.NewError(connect.CodeUnavailable, store.ErrFeedUnavailable)
	}
	base := s.Source(&v1.WatchModelDefaultsRequest{Scope: s.legacyScope(r.Msg.GetProjectId())})
	source := watch.Source[*v1.ModelTable]{Topic: Topic, Matches: base.Matches, Authorize: base.Authorize, Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*v1.ModelTable, error) {
		views, e := base.Snapshot(ctx, tx)
		if e != nil {
			return nil, e
		}
		return []*v1.ModelTable{legacyTable(views[0])}, nil
	}, Load: func(ctx context.Context, tx *store.ReadTx, key string) (*v1.ModelTable, bool, error) {
		v, ok, e := base.Load(ctx, tx, key)
		if e != nil {
			return nil, false, e
		}
		return legacyTable(v), ok, nil
	}}
	return publicError(watch.Serve(ctx, s.options.Store, s.options.Follower, source, func(ctx context.Context, m watch.Message[*v1.ModelTable]) error {
		out := &v1.WatchModelsResponse{Position: &v1.FeedPosition{Value: uint64(m.Position)}}
		if m.Snapshot != nil {
			out.Change = &v1.WatchModelsResponse_All{All: &v1.ModelTableList{Tables: m.Snapshot.Records}}
		} else if m.Saved != nil {
			out.Change = &v1.WatchModelsResponse_Saved{Saved: *m.Saved}
		}
		return transport.Send(ctx, func() error { return stream.Send(out) })
	}))
}
