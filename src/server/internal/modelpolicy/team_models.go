package modelpolicy

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Only the owner can publish an addition. The immutable shipped list is
// always the starting point, including after a revocation or a restart.
type teamCatalog struct {
	revision uint64
	list     *md.List
	profiles []*v1.TeamModelProfile
}

func (s *Service) catalog() *md.List {
	if c := s.active.Load(); c != nil {
		return c.list
	}
	return s.list
}

func (s *Service) publish(c *teamCatalog) {
	for {
		old := s.active.Load()
		if old != nil && old.revision >= c.revision {
			return
		}
		if s.active.CompareAndSwap(old, c) {
			return
		}
	}
}

func (s *Service) LoadTeamModels(ctx context.Context) error {
	return s.options.Store.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		c, err := s.readTeamCatalog(ctx, q, 0)
		if err == nil {
			s.publish(c)
		}
		return err
	})
}

func (s *Service) readTeamCatalog(ctx context.Context, q Querier, revision uint64) (*teamCatalog, error) {
	rows, err := q.Query(ctx, "SELECT profile FROM model_team_profiles ORDER BY harness, model_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	c := &teamCatalog{revision: revision, list: s.list}
	for rows.Next() {
		var data []byte
		if err = rows.Scan(&data); err != nil {
			return nil, err
		}
		p := new(v1.TeamModelProfile)
		if err = proto.Unmarshal(data, p); err != nil {
			return nil, err
		}
		// An upgrade may ship this model. Shipped permissions take precedence.
		if s.reservedModel(p.Harness, p.ModelId) {
			continue
		}
		id := fmt.Sprintf("owner-%d", p.Revision)
		h := md.HarnessModel{ImageInput: p.ImageInput, Harness: p.Harness, ModelID: p.ModelId, Canonical: p.CanonicalModel, Efforts: p.Efforts, Tiers: []string{"standard"}, PolicyRevision: id}
		if slices.Equal(p.Efforts, []string{"fixed"}) {
			// An adapter without a selectable effort cannot establish the
			// high-effort guarantee required of whole-flow reviewers.
			h.FixedSemantics = "low"
		}
		for _, cap := range p.Capabilities {
			h.Tags = append(h.Tags, md.Capability(enumWord(cap.String(), "MODEL_CAPABILITY_")))
		}
		profile := md.Profile{ID: id, Revision: p.Revision, Approved: true, GovernsHarness: p.Harness, AppendOnly: true,
			Models: []md.Model{{Canonical: p.CanonicalModel, Vendor: p.Vendor}}, HarnessModels: []md.HarnessModel{h}}
		c.list, err = c.list.WithProfile(profile)
		if err != nil {
			return nil, err
		}
		c.profiles = append(c.profiles, p)
		c.revision = max(c.revision, p.Revision)
	}
	return c, rows.Err()
}

const maxTeamModels = 64

type teamOptionKey struct{ harness, model string }

// A short alias can only be trusted on its verified adapter version.
// Never turn it into an unversioned exact identifier through owner review.
func (s *Service) reservedModel(harness, id string) bool {
	for _, h := range s.list.HarnessModels {
		if h.Harness != harness {
			continue
		}
		if h.ModelID == id {
			return true
		}
		for _, alias := range h.AdapterAliases {
			if alias.ModelID == id {
				return true
			}
		}
	}
	return false
}

func (s *Service) teamOptions(inv Inventory) []*v1.TeamModelProfile {
	byID := map[teamOptionKey]*v1.TeamModelProfile{}
	var out []*v1.TeamModelProfile
	if c := s.active.Load(); c != nil {
		for _, item := range c.profiles {
			p := proto.CloneOf(item)
			p.Available = false
			byID[teamOptionKey{p.Harness, p.ModelId}] = p
			out = append(out, p)
		}
	}
	for _, placement := range inv.Placements {
		if !placement.EligibleMachine || !placement.SignedIn || !placement.Authorized || placement.Blocked || placement.RunMode != "acp" {
			continue
		}
		for _, m := range placement.Models {
			if m.ModelID == "" || m.ModelID == "default" || m.ModelID == "auto" || len(m.ModelID) > 128 || len(m.AdapterVersion) > 128 ||
				len(m.Tiers) > 0 && !slices.Contains(m.Tiers, "standard") {
				continue
			}
			if s.reservedModel(placement.Harness, m.ModelID) || strings.Contains(strings.ToLower(m.ModelID), "fast") || strings.Contains(strings.ToLower(m.ModelID), "turbo") {
				continue
			}
			k := teamOptionKey{placement.Harness, m.ModelID}
			p := byID[k]
			var efforts []string
			for _, e := range []string{"low", "medium", "high"} {
				if slices.Contains(m.Efforts, e) && (m.NormalizedEffort == "" || m.NormalizedEffort == e) {
					efforts = append(efforts, e)
				}
			}
			if len(m.Efforts) == 0 || slices.Equal(m.Efforts, []string{"fixed"}) {
				efforts = []string{"fixed"}
			}
			if len(efforts) == 0 {
				continue
			}
			canonical := m.Canonical
			if canonical == "" {
				canonical = m.ModelID
			}
			if p == nil {
				if len(out) >= maxTeamModels*2 {
					continue
				}
				p = &v1.TeamModelProfile{Harness: k.harness, ModelId: k.model, Vendor: m.Provider, CanonicalModel: canonical, Efforts: efforts, AdapterVersion: m.AdapterVersion}
				byID[k] = p
				out = append(out, p)
			}
			if p.CanonicalModel != canonical || m.Provider != "" && !strings.EqualFold(m.Provider, p.Vendor) {
				continue
			}
			p.Available = true
			p.Label = m.Label
		}
	}
	return out
}

var vendorName = regexp.MustCompile("^[a-z0-9][a-z0-9._-]{0,63}$")

// The browser can name one reported option, confirm its vendor and choose
// capabilities. It cannot supply a canonical identity, launch tier or effort.
func (s *Service) saveTeamModel(ctx context.Context, tx *store.Tx, current *v1.ResolvedModelDefaults, choice *v1.TeamModelProfile, actor string) ([]byte, error) {
	var selected *v1.TeamModelProfile
	count := 0
	for _, p := range current.TeamModels {
		if p.Revision != 0 {
			count++
		}
		if p.Harness == choice.Harness && p.ModelId == choice.ModelId {
			selected = proto.CloneOf(p)
		}
	}
	if selected == nil || selected.Revision != choice.Revision || len(choice.Capabilities) > 6 {
		return nil, invalid
	}
	next := proto.CloneOf(current.Local)
	next.Revision++
	next.AuthorUserId = actor
	next.SourceListVersion = s.list.ListVersion
	var now time.Time
	if err := tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&now); err != nil {
		return nil, err
	}
	next.SavedAt = timestamppb.New(now)
	if len(choice.Capabilities) == 0 {
		if selected.Revision == 0 {
			return nil, invalid
		}
		if _, err := tx.Exec(ctx, "DELETE FROM model_team_profiles WHERE harness=$1 AND model_id=$2", choice.Harness, choice.ModelId); err != nil {
			return nil, err
		}
	} else {
		vendor := strings.ToLower(strings.TrimSpace(choice.Vendor))
		if !selected.Available || !vendorName.MatchString(vendor) || selected.Vendor != "" && !strings.EqualFold(vendor, selected.Vendor) || selected.Revision == 0 && count >= maxTeamModels {
			return nil, invalid
		}
		if choice.ContextWindow != 0 && (selected.Harness != "opencode" || choice.ContextWindow < 1024 || choice.ContextWindow > 10000000) {
			return nil, invalid
		}
		if choice.ImageInput && !slices.Contains(choice.Capabilities, v1.ModelCapability_MODEL_CAPABILITY_REVIEWS) {
			return nil, invalid
		}
		selected.ImageInput = choice.ImageInput
		selected.ContextWindow = choice.ContextWindow
		selected.Vendor = vendor
		selected.Capabilities = slices.Clone(choice.Capabilities)
		selected.Revision = next.Revision
		data, err := proto.Marshal(selected)
		if err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO model_team_profiles(harness,model_id,profile) VALUES($1,$2,$3)
          ON CONFLICT(harness,model_id) DO UPDATE SET profile=excluded.profile`, selected.Harness, selected.ModelId, data); err != nil {
			return nil, err
		}
	}
	catalog, err := s.readTeamCatalog(ctx, tx, next.Revision)
	if err != nil {
		return nil, invalid
	}
	if err = s.saveScope(ctx, tx, next, "", nil); err != nil {
		return nil, err
	}
	tx.AfterCommit(func() { s.publish(catalog) })
	return proto.Marshal(&v1.SetModelDefaultsResponse{})
}
