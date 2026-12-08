package modelpolicy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func (s *Service) inventory(ctx context.Context, q Querier) (Inventory, error) {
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
		return inv, err
	}
	rows, err := q.Query(ctx, `SELECT c.machine_id,c.harness,c.result,m.hosts_server,m.approval
 FROM harness_choices c JOIN machines m ON m.id=c.machine_id WHERE c.present ORDER BY m.hosts_server DESC,c.machine_id,c.harness`)
	if err != nil {
		return Inventory{}, err
	}
	type description struct {
		machine, harness string
		data             []byte
		server, approved bool
	}
	var descriptions []description
	for rows.Next() {
		var d description
		var approval string
		if err := rows.Scan(&d.machine, &d.harness, &d.data, &d.server, &approval); err != nil {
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
		accounts, err := q.Query(ctx, `SELECT s.id,CASE WHEN s.harness='antigravity' AND s.kind='subscription' THEN coalesce(a.session_revision,0) ELSE s.revision END,
  coalesce(a.preferred,false),coalesce(a.state,'not_checked'),a.harness_description
  FROM sign_ins s LEFT JOIN sign_in_machines a ON a.sign_in_id=s.id AND a.machine_id=$1
  WHERE s.harness=$2 AND s.enabled AND (s.has_token OR coalesce(a.has_session,false))
  ORDER BY coalesce(a.preferred,false) DESC,s.position,s.id`, d.machine, d.harness)
		if err != nil {
			return inv, err
		}
		type account struct {
			id, state string
			revision  uint64
			preferred bool
			data      []byte
		}
		var as []account
		for accounts.Next() {
			var a account
			if err = accounts.Scan(&a.id, &a.revision, &a.preferred, &a.state, &a.data); err != nil {
				accounts.Close()
				return inv, err
			}
			as = append(as, a)
		}
		err = accounts.Err()
		accounts.Close()
		if err != nil {
			return inv, err
		}
		if len(as) == 0 && choice.GetDescription().GetSignedIn() {
			as = append(as, account{id: "local:" + d.machine + ":" + d.harness, revision: 1, preferred: true})
		}
		for ai, a := range as {
			desc := &v1.HarnessDescription{}
			if len(a.data) > 0 {
				if err = proto.Unmarshal(a.data, desc); err != nil {
					return inv, err
				}
			} else if a.preferred || ai == 0 {
				desc = choice.GetDescription()
			}
			if desc == nil {
				desc = &v1.HarnessDescription{}
			}
			// A usable server credential keeps its Guide column even before its inventory arrives.
			p := md.Placement{MachineID: d.machine, SignInID: a.id, CredentialRevision: a.revision, Harness: d.harness, RunMode: "acp", EligibleMachine: d.approved && s.options.Online != nil && s.options.Online(d.machine), SignedIn: true, Authorized: true, Blocked: a.state == "refused" || a.state == "signed_out", Cut: desc.GetCut() || len(desc.GetModels()) == 0, Priority: mi*1000 + ai}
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
			var accountUsage usage.Account
			var exists bool
			if len(a.id) > 6 && a.id[:6] == "local:" {
				accountUsage, exists, err = usage.ReadAccount(ctx, q, d.machine, d.harness)
			} else {
				accountUsage, _, exists, err = usage.ReadSignInAccount(ctx, q, d.machine, a.id)
			}
			if err != nil {
				return inv, err
			}
			if exists {
				usageRevisions = append(usageRevisions, fmt.Sprint(a.id, "/", accountUsage.ObservationRevision))
				p.QuotaExhausted = accountUsage.Blocks(now, "__account_only__")
			}
			for _, m := range desc.GetModels() {
				am := md.AdvertisedModel{ModelID: m.Id, Canonical: m.GetCanonicalModel(), NormalizedEffort: enumWord(m.NormalizedEffort.String(), "MODEL_EFFORT_"), FixedSemantics: enumWord(m.FixedEffortSemantics.String(), "MODEL_EFFORT_")}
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
				if exists && accountUsage.Blocks(now, m.Id) {
					p.ExhaustedModels = append(p.ExhaustedModels, m.Id)
				}
				p.Models = append(p.Models, am)
			}
			inv.Placements = append(inv.Placements, p)
			if !p.Blocked && !slices.Contains(inv.SignedInHarnesses, p.Harness) {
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
	return inv, nil
}
