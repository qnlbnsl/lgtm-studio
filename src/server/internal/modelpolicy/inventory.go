package modelpolicy

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func (s *Service) inventory(ctx context.Context, q Querier, continuing bool) (Inventory, error) {
	if s.options.Inventory != nil {
		inv, err := s.options.Inventory(ctx, q)
		if len(inv.SignedInHarnesses) == 0 {
			for _, p := range inv.Placements {
				if p.SignedIn && p.Authorized && !p.Blocked && !slices.Contains(inv.SignedInHarnesses, p.Harness) {
					inv.SignedInHarnesses = append(inv.SignedInHarnesses, p.Harness)
				}
			}
		}
		slices.Sort(inv.SignedInHarnesses)
		return s.withProfileRevisions(inv), err
	}
	rows, err := q.Query(ctx, `SELECT c.machine_id,c.harness,c.result,m.hosts_server,m.approval,m.runs_agents,m.harnesses
 FROM harness_choices c JOIN machines m ON m.id=c.machine_id WHERE c.present ORDER BY m.hosts_server DESC,c.machine_id,c.harness`)
	if err != nil {
		return Inventory{}, err
	}
	type description struct {
		machine, harness string
		data, harnesses  []byte
		server, approved bool
		runsAgents       bool
	}
	var descriptions []description
	for rows.Next() {
		var d description
		var approval string
		if err := rows.Scan(&d.machine, &d.harness, &d.data, &d.server, &approval, &d.runsAgents, &d.harnesses); err != nil {
			rows.Close()
			return Inventory{}, err
		}
		d.approved = approval == "approved"
		descriptions = append(descriptions, d)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return Inventory{}, err
	}
	inv := Inventory{}
	var usageRevisions []string
	var now time.Time
	if err = q.QueryRow(ctx, `SELECT transaction_timestamp()`).Scan(&now); err != nil {
		return inv, err
	}
	for mi, d := range descriptions {
		choice := &v1.HarnessChoice{}
		if err = proto.Unmarshal(d.data, choice); err != nil {
			return inv, err
		}
		// Match GetSignIn. A machine session can renew without changing the sign-in revision.
		accounts, err := q.Query(ctx, `SELECT s.id,
  CASE WHEN s.registry_id<>'' OR s.document_revision>0 THEN s.document_revision
       WHEN NOT s.has_token AND a.has_session THEN a.session_revision
       ELSE s.revision END,
  s.registry_id<>'',coalesce(a.state,'not_checked'),coalesce(a.session_revision,0),
  coalesce(a.description_revision,0),a.harness_description
  FROM sign_ins s LEFT JOIN sign_in_machines a ON a.sign_in_id=s.id AND a.machine_id=$1
  WHERE s.harness=$2 AND s.enabled AND (s.has_token OR coalesce(a.has_session,false))
  ORDER BY coalesce(a.preferred,false) DESC,s.position,s.id`, d.machine, d.harness)
		if err != nil {
			return inv, err
		}
		type account struct {
			id, state                                      string
			revision, sessionRevision, descriptionRevision uint64
			registry                                       bool
			data                                           []byte
		}
		var as []account
		for accounts.Next() {
			var a account
			if err = accounts.Scan(&a.id, &a.revision, &a.registry, &a.state, &a.sessionRevision, &a.descriptionRevision, &a.data); err != nil {
				accounts.Close()
				return inv, err
			}
			if d.harness != "opencode" {
				as = append(as, a)
			}
		}
		err = accounts.Err()
		accounts.Close()
		if err != nil {
			return inv, err
		}
		if d.harness != "claude" && len(as) == 0 && choice.GetDescription().GetSignedIn() && choice.GetSignInId() == "" {
			var held bool
			if err = q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM sign_ins WHERE harness=$1)`, d.harness).Scan(&held); err != nil {
				return inv, err
			}
			if !held || d.harness == "opencode" {
				digest := sha256.Sum256(d.data)
				revision := binary.BigEndian.Uint64(digest[:8]) & 0x7fffffffffffffff
				// OpenCode has no machine login. Its model identifier binds the
				// endpoint. Adding a model does not change existing credentials.
				if revision == 0 || d.harness == "opencode" {
					revision = 1
				}
				as = append(as, account{id: "local:" + d.machine + ":" + d.harness, revision: revision})
			}
		}
		for ai, a := range as {
			desc := &v1.HarnessDescription{}
			known := false
			// A machine-wide choice can outlive both the login and its profile.
			// Only the profile verified for this account revision can supply its models.
			verified := !a.registry || a.revision > 0 && a.sessionRevision == a.revision && a.state == "works"
			if len(a.data) > 0 && (!a.registry || verified && a.descriptionRevision == a.revision) {
				known = true
				if err = proto.Unmarshal(a.data, desc); err != nil {
					return inv, err
				}
			} else if !a.registry && (choice.GetSignInId() == a.id || strings.HasPrefix(a.id, "local:") && choice.GetSignInId() == "") {
				desc = choice.GetDescription()
				known = desc != nil
			}
			if desc == nil {
				desc = &v1.HarnessDescription{}
			}
			// A usable server credential keeps its Guide column even before its inventory arrives.
			p := md.Placement{
				MachineID: d.machine, SignInID: a.id, CredentialRevision: a.revision, Harness: d.harness, RunMode: "acp",
				EligibleMachine: d.approved && d.runsAgents && s.options.Online != nil && s.options.Online(d.machine),
				SignedIn:        verified && (!known || desc.GetSignedIn()), Authorized: true,
				Blocked: a.state == "refused" || a.state == "signed_out", Cut: desc.GetCut() || !known, Priority: mi*1000 + ai,
			}
			var runSettings []byte
			if err = q.QueryRow(ctx, `SELECT settings FROM harness_settings WHERE id=1`).Scan(&runSettings); err != nil {
				return inv, err
			}
			hs := &v1.HarnessSettings{}
			if err = proto.Unmarshal(runSettings, hs); err != nil {
				return inv, err
			}
			for _, h := range hs.Harnesses {
				if h.Harness == d.harness && h.RunMode == v1.RunMode_RUN_MODE_INTERACTIVE {
					p.RunMode = "interactive"
				}
			}
			var accountUsage UsageState
			var exists bool
			if s.options.ReadUsage != nil {
				accountUsage, exists, err = s.options.ReadUsage(ctx, q, d.machine, d.harness, a.id)
			} else if s.options.RequireRunnerPolicy {
				return inv, ErrAssignment
			}
			if err != nil {
				return inv, err
			}
			if continuing && accountUsage.BlocksContinuation != nil {
				accountUsage.Blocks = accountUsage.BlocksContinuation
			}
			if exists && accountUsage.Blocks == nil {
				return inv, ErrAssignment
			}
			if exists {
				usageRevisions = append(usageRevisions, fmt.Sprint(a.id, "/", accountUsage.Revision))
				p.QuotaExhausted = accountUsage.Blocks(now, "__account_only__")
			}
			for _, m := range desc.GetModels() {
				am := md.AdvertisedModel{ModelID: m.Id, Canonical: m.GetCanonicalModel(), NormalizedEffort: enumWord(m.NormalizedEffort.String(), "MODEL_EFFORT_"), FixedSemantics: enumWord(m.FixedEffortSemantics.String(), "MODEL_EFFORT_")}
				am.AdapterVersion = desc.AdapterVersion
				am.Provider = m.GetModelProvider()
				if len(m.Label) <= 128 {
					am.Label = strings.TrimSpace(m.Label)
				}
				if m.NormalizedEffort == 0 {
					am.NormalizedEffort = ""
				}
				if m.FixedEffortSemantics == 0 {
					am.FixedSemantics = ""
				}
				for _, e := range m.Efforts {
					am.Efforts = append(am.Efforts, e.Id)
				}
				for _, tier := range m.LaunchTiers {
					am.Tiers = append(am.Tiers, enumWord(tier.String(), "MODEL_LAUNCH_TIER_"))
				}
				// An alias supplies availability only through the approved, versioned identity bridge.
				if approved, ok := s.catalog().AdvertisedIdentity(d.harness, desc.AdapterVersion, m.Id); ok {
					if m.Id != approved.ModelID {
						am.AdvertisedAlias = m.Id
					}
					am.ModelID = approved.ModelID
					if am.Canonical != "" && am.Canonical != approved.Canonical {
						am.Label = ""
					}
					if approved.ProfileID != "" && approved.FixedSemantics != "" && len(am.Efforts) == 0 {
						am.Efforts = []string{"fixed"}
						am.FixedSemantics = approved.FixedSemantics
					}
					if am.Canonical == "" {
						am.Canonical = approved.Canonical
					}
					if len(am.Tiers) == 0 {
						am.Tiers = []string{"standard"}
					}
					if am.NormalizedEffort == "" && approved.EncodedEffort != "" {
						am.NormalizedEffort = approved.EncodedEffort
					}
				} else {
					p.UnknownAliasMapping = true
				}
				if exists && (accountUsage.Blocks(now, m.Id) || accountUsage.Blocks(now, am.ModelID)) {
					p.ExhaustedModels = append(p.ExhaustedModels, am.ModelID)
				}
				p.Models = append(p.Models, am)
			}
			p.ConfiguredRunMode = p.RunMode
			// Configured mode is first for trusted new lead starts and settings projections.
			// ACP workers and explicit native starts retain independent placements.
			native := harnesssettings.Support(d.harness, d.harnesses) == v1.InteractiveSupport_INTERACTIVE_SUPPORT_AVAILABLE
			if p.RunMode != "interactive" || native {
				inv.Placements = append(inv.Placements, p)
			}
			if p.RunMode == "interactive" {
				p.RunMode = "acp"
				inv.Placements = append(inv.Placements, p)
			} else if native {
				p.RunMode = "interactive"
				inv.Placements = append(inv.Placements, p)
			}
			if d.approved && d.runsAgents && p.SignedIn && !p.Blocked && !slices.Contains(inv.SignedInHarnesses, p.Harness) {
				inv.SignedInHarnesses = append(inv.SignedInHarnesses, p.Harness)
			}
		}
	}
	slices.Sort(inv.SignedInHarnesses)
	data, _ := json.Marshal(struct {
		Inventory Inventory
		Usage     []string
	}{inv, usageRevisions})
	digest := sha256.Sum256(data)
	inv.Revision = hex.EncodeToString(digest[:])
	for i := range inv.Placements {
		inv.Placements[i].InventoryRevision = inv.Revision
	}
	return s.withProfileRevisions(inv), nil
}

func (s *Service) withProfileRevisions(inv Inventory) Inventory {
	for _, m := range s.catalog().HarnessModels {
		if m.ProfileID != "" {
			revision := fmt.Sprintf("%s:%d", m.ProfileID, m.ProfileRevision)
			if !slices.Contains(inv.ProfileRevisions, revision) {
				inv.ProfileRevisions = append(inv.ProfileRevisions, revision)
			}
		}
	}
	slices.Sort(inv.ProfileRevisions)
	return inv
}

// InventorySnapshot reads the machine and account evidence in the caller's snapshot.
func (s *Service) InventorySnapshot(ctx context.Context, q Querier) (Inventory, error) {
	return s.inventory(ctx, q, false)
}
