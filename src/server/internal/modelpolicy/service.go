package modelpolicy

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"time"

	"connectrpc.com/connect"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s *Service) SetModelDefaults(ctx context.Context, r *connect.Request[v1.SetModelDefaultsRequest]) (*connect.Response[v1.SetModelDefaultsResponse], error) {
	// Disclosure authority is checked even for a saved request-key replay.
	var actor string
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var e error
		actor, e = s.authorize(ctx, tx, r.Msg.Scope, true)
		return e
	})
	if err != nil {
		return nil, publicError(err)
	}
	keys := r.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, publicError(store.ErrInvalidRequestKey)
	}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(r.Msg)
	if err != nil || len(encoded) > 512*1024 {
		return nil, publicError(invalid)
	}
	digest := sha256.Sum256(encoded)
	var editRejection error
	reply, err := s.options.Store.WriteOnce(ctx, store.Request{Caller: actor, Key: keys[0], Procedure: lgtmv1connect.SettingsServiceSetModelDefaultsProcedure, ReceiptSafe: true, FingerprintVersion: 1, Fingerprints: map[int16][]byte{1: digest[:]}}, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		actor, e := s.authorize(ctx, tx, r.Msg.Scope, true)
		if e != nil {
			return nil, e
		}
		if e = Lock(ctx, tx); e != nil {
			return nil, e
		}
		if e = s.lockInventory(ctx, tx); e != nil {
			return nil, e
		}
		current, e := s.View(ctx, tx, &v1.WatchModelDefaultsRequest{Scope: r.Msg.Scope})
		if e != nil {
			return nil, e
		}
		if current.Local.Revision != r.Msg.BaseRevision {
			return nil, changed
		}
		if !proto.Equal(current.Sources, r.Msg.PreviewSources) {
			return nil, evidenceChanged
		}
		if len(r.Msg.Edits) > 128 {
			return nil, invalid
		}
		kind, _ := scopeKind(r.Msg.Scope)
		if choice := r.Msg.TeamModel; choice != nil {
			if kind != "service" || len(r.Msg.Edits) != 0 || r.Msg.InitialFill || r.Msg.AcknowledgedListVersion != nil {
				return nil, invalid
			}
			return s.saveTeamModel(ctx, tx, current, choice, actor)
		}
		next := proto.CloneOf(current.Local)
		var snapshot string
		if r.Msg.InitialFill {
			if kind != "service" {
				return nil, invalid
			}
			record, e := readService(ctx, tx)
			if e != nil {
				return nil, e
			}
			if record.GetModelDefaults().GetInitialSignInSnapshotId() != "" {
				return nil, changed
			}
			for _, suggestion := range current.SuggestedUpdates {
				exists := slices.ContainsFunc(next.GroupSlots, func(g *v1.ModelGroupSlot) bool { return slotID(slot(g)) == slotID(slot(suggestion)) })
				if !exists {
					next.GroupSlots = append(next.GroupSlots, proto.CloneOf(suggestion))
				}
			}
			snapshot = current.Sources.InventoryRevision
		}
		if r.Msg.AcknowledgedListVersion != nil && (kind != "service" || *r.Msg.AcknowledgedListVersion != s.list.ListVersion) {
			return nil, invalid
		}
		var now time.Time
		if e = tx.QueryRow(ctx, `SELECT transaction_timestamp()`).Scan(&now); e != nil {
			return nil, e
		}
		if r.Msg.InitialFill {
			for _, g := range next.GroupSlots {
				if g.Ladder.GetOrigin() == v1.ModelOrigin_MODEL_ORIGIN_INITIAL_FILL && g.Ladder.GetRevision() == 0 {
					g.Ladder.Revision = next.Revision + 1
					g.Ladder.AuthorUserId = actor
					g.Ladder.SavedAt = timestamppb.New(now)
				}
			}
		}
		_, inv, project, repository, e := s.load(ctx, tx, r.Msg.Scope, false)
		if e != nil {
			return nil, e
		}
		req := md.Request{ServiceID: s.options.ServiceID, ProjectID: project, RepositoryID: repository, UseConfiguredRunModes: true, Inventory: inv.Placements, InventoryRevision: inv.Revision}
		stamp := func(l *v1.ModelLadder) {
			l.Revision = next.Revision + 1
			l.Origin = v1.ModelOrigin_MODEL_ORIGIN_USER_EDIT
			l.SourceListVersion = s.list.ListVersion
			l.SignInSnapshotId = ""
			l.AuthorUserId = actor
			l.SavedAt = timestamppb.New(now)
			for _, r := range l.Rungs {
				r.Selection.Vendor = ""
				for _, m := range s.catalog().Models {
					if m.Canonical == r.Selection.CanonicalModel {
						r.Selection.Vendor = m.Vendor
					}
				}
				r.Origin = v1.ModelOrigin_MODEL_ORIGIN_USER_EDIT
			}
		}
		for _, edit := range r.Msg.Edits {
			switch c := edit.GetChange().(type) {
			case *v1.ModelDefaultsEdit_ContextPolicy:
				if !validContextPolicy(c.ContextPolicy) {
					return nil, invalid
				}
				next.ContextPolicy = proto.CloneOf(c.ContextPolicy)
				if next.ContextPolicy.Tokens == nil && len(next.ContextPolicy.Models) == 0 {
					next.ContextPolicy = nil
				}
			case *v1.ModelDefaultsEdit_GroupSlot:
				g := proto.CloneOf(c.GroupSlot)
				if g == nil || g.Ladder == nil {
					return nil, invalid
				}
				m := slot(g)
				req.Key = slotWorkKey(m)
				if editRejection = s.validateEditedLadderDetail(req, g.Ladder, next, m, nil); editRejection != nil {
					return nil, invalid
				}
				stamp(g.Ladder)
				next.GroupSlots = slices.DeleteFunc(next.GroupSlots, func(v *v1.ModelGroupSlot) bool { return slotID(slot(v)) == slotID(m) })
				next.GroupSlots = append(next.GroupSlots, g)
			case *v1.ModelDefaultsEdit_WorkOverride:
				w := proto.CloneOf(c.WorkOverride)
				if w == nil || w.Ladder == nil {
					return nil, invalid
				}
				req.Key = workKey(w.Key)
				if editRejection = s.validateEditedLadderDetail(req, w.Ladder, next, md.Slot{}, w.Key); editRejection != nil {
					return nil, invalid
				}
				stamp(w.Ladder)
				next.WorkOverrides = slices.DeleteFunc(next.WorkOverrides, func(v *v1.ModelWorkOverride) bool { return proto.Equal(v.Key, w.Key) })
				next.WorkOverrides = append(next.WorkOverrides, w)
			case *v1.ModelDefaultsEdit_ResetGroup:
				m := slot(c.ResetGroup)
				test := md.Scope{Kind: kind, ID: "validation", Groups: []md.Slot{{Group: m.Group, Area: m.Area, Complexity: m.Complexity}}}
				if md.ValidateScope(test) != nil {
					return nil, invalid
				}
				next.GroupSlots = slices.DeleteFunc(next.GroupSlots, func(v *v1.ModelGroupSlot) bool { return slotID(slot(v)) == slotID(m) })
			case *v1.ModelDefaultsEdit_ResetWork:
				k := workKey(c.ResetWork)
				if md.ValidateScope(md.Scope{Kind: kind, ID: "validation", Work: []md.WorkOverride{{Key: k}}}) != nil {
					return nil, invalid
				}
				next.WorkOverrides = slices.DeleteFunc(next.WorkOverrides, func(v *v1.ModelWorkOverride) bool { return workKey(v.Key) == k })
			case *v1.ModelDefaultsEdit_ResetAll:
				if !c.ResetAll {
					return nil, invalid
				}
				next.GroupSlots = nil
				next.WorkOverrides = nil
			default:
				return nil, invalid
			}
		}
		next.Revision++
		next.AuthorUserId = actor
		next.SavedAt = timestamppb.New(now)
		next.SourceListVersion = s.list.ListVersion
		if e = validateScopeEdit(current.Local, next); e != nil {
			return nil, invalid
		}
		if e = s.closeChangedItems(ctx, tx, current.Local, next); e != nil {
			return nil, e
		}
		if e = s.saveScope(ctx, tx, next, snapshot, r.Msg.AcknowledgedListVersion); e != nil {
			return nil, e
		}
		saved, e := s.View(ctx, tx, &v1.WatchModelDefaultsRequest{Scope: r.Msg.Scope})
		if e != nil {
			return nil, e
		}
		// Editor permissions are refreshed by the watch. Keep the immutable save receipt
		// within its 64 KiB budget even when many model and work combinations are offered.
		saved.ModelNames = nil
		saved.TeamModels = nil
		for _, preview := range saved.Previews {
			preview.EditorChoices = nil
		}
		// Fallbacks repeat their source ladders in each work preview. Even an
		// empty group override can exceed the receipt budget after inheritance.
		// Derived display data always comes back through WatchModelDefaults.
		if proto.Size(saved) > 60*1024 {
			saved.Guide, saved.Previews, saved.SuggestedUpdates, saved.Inherited = nil, nil, nil, nil
		}
		if proto.Size(saved) > 60*1024 {
			saved.Local = nil
		}
		return proto.Marshal(&v1.SetModelDefaultsResponse{View: saved})
	})
	if err != nil {
		// The store accepts only fixed domain sentinels across a transaction boundary.
		// Keep this request's safe validation detail outside it, without changing store sanitization.
		if errors.Is(err, invalid) && editRejection != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, editRejection)
		}
		ce := publicError(err)
		if connect.CodeOf(ce) == connect.CodeFailedPrecondition {
			var fresh *v1.ResolvedModelDefaults
			_ = s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
				var e error
				fresh, e = s.View(ctx, tx, &v1.WatchModelDefaultsRequest{Scope: r.Msg.Scope})
				return e
			})
			if fresh != nil {
				if d, e := connect.NewErrorDetail(fresh); e == nil {
					ce.(*connect.Error).AddDetail(d)
				}
			}
		}
		return nil, ce
	}
	response := &v1.SetModelDefaultsResponse{}
	if err = proto.Unmarshal(reply, response); err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(response), nil
}
func slotWorkKey(s md.Slot) md.Key {
	k := md.Key{Kind: map[md.Group]md.Kind{md.Leads: md.ProjectLead, md.Builders: md.Builder, md.TestWriters: md.TestWriter, md.Reviewers: md.Reviewer, md.SmallJobs: md.GitMessages}[s.Group], Area: s.Area, Complexity: s.Complexity}
	if s.Group == md.Leads {
		k.Area = md.None
	}
	return k
}
func (s *Service) validateEditedLadder(req md.Request, l *v1.ModelLadder, current *v1.ScopedModelOverrides, g md.Slot, k *v1.ModelWorkKey) error {
	if s.validateEditedLadderDetail(req, l, current, g, k) != nil {
		return invalid
	}
	return nil
}

func (s *Service) validateEditedLadderDetail(req md.Request, l *v1.ModelLadder, current *v1.ScopedModelOverrides, g md.Slot, k *v1.ModelWorkKey) error {
	// A retained choice may be unavailable now. Only newly introduced choices need positive inventory.
	var old *v1.ModelLadder
	if k != nil {
		for _, w := range current.WorkOverrides {
			if proto.Equal(k, w.Key) {
				old = w.Ladder
			}
		}
	} else {
		for _, v := range current.GroupSlots {
			if slotID(slot(v)) == slotID(g) {
				old = v.Ladder
			}
		}
	}
	proposed := ladder(l)
	if md.ValidateKey(req.Key) != nil {
		return invalid
	}
	if len(proposed.TestCounterparts) > md.MaxRungs {
		return invalid
	}
	previous := ladder(old)
	for _, rule := range proposed.TestCounterparts {
		if req.Key.Kind != md.TestWriter {
			return invalid
		}
		if !slices.Contains(previous.TestCounterparts, rule) && !s.catalog().CanPairBuilder(req, rule) {
			return invalid
		}
	}
	for i, r := range l.GetRungs() {
		if r == nil || r.Selection == nil || r.Selection.Effort != effort(proposed.Rungs[i].Effort) {
			return invalid
		}
	}
	for _, r := range proposed.Rungs {
		retained := false
		for _, v := range previous.Rungs {
			if r.Harness == v.Harness && r.ModelID == v.ModelID && r.Canonical == v.Canonical && r.Effort == v.Effort && r.Tier == v.Tier {
				retained = true
			}
		}
		if !retained {
			if err := s.catalog().ValidateNewLadder(req, md.Ladder{Rungs: []md.Rung{r}}); err != nil {
				if _, missing := s.choiceCapabilities(req, r); len(missing) > 0 {
					return fmt.Errorf("%w Rung %q: Missing: %s.", invalid, r.ID, missingCapabilityLabels(missing))
				}
				return invalid
			}
		}
	}
	return nil
}

// lockInventory prevents accepted writes from racing the evidence used by a durable resolution.
func (s *Service) lockInventory(ctx context.Context, tx *store.Tx) error {
	if s.options.Inventory != nil {
		return nil
	}
	_, err := tx.Exec(ctx, `LOCK TABLE projects,repositories,machines,harness_choices,harness_settings,sign_ins,sign_in_machines,usage_accounts,usage_limits,usage_sign_in_accounts IN SHARE MODE`)
	return err
}

// validateScopeEdit permits unchanged invalid imports while enforcing shape limits on edits.
// This lets an owner repair one ladder without first clearing every other invalid ladder.
func validateScopeEdit(current, next *v1.ScopedModelOverrides) error {
	check := proto.CloneOf(next)
	for _, g := range check.GroupSlots {
		for _, old := range current.GroupSlots {
			if slotID(slot(g)) == slotID(slot(old)) && proto.Equal(g.Ladder, old.Ladder) {
				g.Ladder = nil
			}
		}
	}
	for _, w := range check.WorkOverrides {
		for _, old := range current.WorkOverrides {
			if proto.Equal(w.Key, old.Key) && proto.Equal(w.Ladder, old.Ladder) {
				w.Ladder = nil
			}
		}
	}
	return md.ValidateScope(scope(check))
}
