package mockups

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

// Send only authorized declarations. The runner chooses the dependencies.
// Missing definitions have no placement authority, even if they are declared.
func (j *uiJob) captureInventory(ctx context.Context, tx *store.Tx, project string, extras *web.ImportExtras) error {
	rows, err := tx.Query(ctx, `SELECT item_key,cell,source_path,component_name,route,state,node_id,design_path,checked AND placement_ok AND interaction_ok AND visual_ok,catalog,definition_keys
 FROM ui_items WHERE repository_id=$1 AND inventory_project=$2 AND source_commit<>'' AND
 (route='' OR item_key=$3) AND (design_path='' OR design_path=$4) ORDER BY item_key`, j.repo, project, j.Key, j.Path)
	if err != nil {
		return err
	}
	defer rows.Close()
	j.permitted = map[string]string{}
	j.definitions = map[string][]string{}
	inv := &pb.ImportInventory{}
	size := 0
	for rows.Next() {
		d := new(pb.UiItem)
		var cell, file string
		var observations, defines []byte
		var checked bool
		if err := rows.Scan(&d.Key, &cell, &d.SourcePath, &d.Name, &d.Route, &d.State, &d.NodeId, &file, &checked, &observations, &defines); err != nil {
			return err
		}
		if !selectedUI(extras, cell, d.SourcePath) {
			continue
		}
		row := &pb.ImportItem{Key: d.Key, Component: d.Route == "", Declaration: d}
		if checked && row.Component && d.Key != j.Key && d.NodeId != "" && file == j.Path {
			j.permitted[d.Key] = d.NodeId
			if len(defines) > 0 {
				var keys []string
				if json.Unmarshal(defines, &keys) != nil {
					return errMachineReply
				}
				j.definitions[d.Key] = keys
			}
			if len(observations) > 0 && json.Unmarshal(observations, &row.Observations) != nil {
				return errMachineReply
			}
		}
		size += proto.Size(row) + 6
		if size > 8<<20 {
			return errors.New("The authorized capture inventory exceeds the transfer limit.")
		}
		inv.Items = append(inv.Items, row)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	j.inventory, err = (proto.MarshalOptions{Deterministic: true}).Marshal(inv)
	return err
}

func (j *uiJob) useCapture(c *uiCapture) error {
	if c == nil {
		return errMachineReply
	}
	if c.Blocked {
		if text := strings.TrimSpace(c.Explanation); text != "" && len(text) <= 1024 {
			return errors.New(text)
		}
		return errors.New("The runner needs a component mapping before it can place this item.")
	}
	if c.Script == nil || c.Script.Observe {
		return errMachineReply
	}
	resolved := make(map[string]string, len(c.Script.Instances))
	for _, ref := range c.Script.Instances {
		id := j.permitted[ref.GetKey()]
		if id == "" {
			return errUIScope
		}
		resolved[ref.Key] = id
	}
	j.Capture = *c
	j.Masters = resolved
	return nil
}

// The runner can resolve placements, but cannot redirect the authorized navigation.
func sameNavigation(given, received *pb.UiPageScript) bool {
	if given == nil || received == nil {
		return false
	}
	a, b := proto.CloneOf(given), proto.CloneOf(received)
	a.Instances, b.Instances = nil, nil
	return proto.Equal(a, b)
}

// A blocked capture has no drawing to save. Keep its questions separate
// from the last saved proof and discard them on a successful recapture.
func (s *Service) recordMappingQuestions(ctx context.Context, c caller, role string, req *pb.CallToolRequest, job *uiJob, capture *uiCapture) error {
	raw, err := captureEvidence(job.Key, capture, nil)
	if err != nil {
		return err
	}
	return s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		now, err := authorizedUIPlan(ctx, tx, c, role, req, job)
		if err != nil {
			return err
		}
		if !sameUIPlan(now, job) {
			return errUIScope
		}
		_, err = tx.Exec(ctx, `UPDATE ui_items SET blocked_composition=$4
          WHERE repository_id=$1 AND inventory_project=$2 AND item_key=$3 AND pending_save IS NULL`, c.repositoryID, c.projectID, job.Key, raw)
		return err
	})
}

// Retain only opaque keys for unmatched occurrences. A newly saved master
// invalidates the affected proofs, even when the pixels have not changed.
func saveObservationKeys(ctx context.Context, tx *store.Tx, repo string, j *uiJob) error {
	if len(j.Capture.Defines) > 17 || len(j.Capture.Watches) > 65536 {
		return errMachineReply
	}
	for _, keys := range [][]string{j.Capture.Defines, j.Capture.Watches} {
		for _, k := range keys {
			if len(k) != 64 {
				return errMachineReply
			}
			if _, err := hex.DecodeString(k); err != nil {
				return errMachineReply
			}
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM ui_observation_keys WHERE repository_id=$1 AND item_key=$2`, repo, j.Key); err != nil {
		return err
	}
	for group := range slices.Chunk(j.Capture.Watches, 256) {
		args := []any{repo, j.Key}
		values := make([]string, len(group))
		for i, k := range group {
			args = append(args, k)
			values[i] = fmt.Sprintf("($1,$2,$%d)", len(args))
		}
		if _, err := tx.Exec(ctx, "INSERT INTO ui_observation_keys(repository_id,item_key,observation_key) VALUES "+strings.Join(values, ",")+" ON CONFLICT DO NOTHING", args...); err != nil {
			return err
		}
	}
	// A completed observation with no matching keys is distinct from missing evidence.
	encoded := []byte(`[]`)
	if len(j.Capture.Defines) > 0 {
		encoded, _ = json.Marshal(j.Capture.Defines)
	}
	if _, err := tx.Exec(ctx, "UPDATE ui_items SET definition_keys=$3 WHERE repository_id=$1 AND item_key=$2", repo, j.Key, encoded); err != nil {
		return err
	}
	return invalidateWatches(ctx, tx, repo, j)
}

// Check again when a captured definition becomes eligible. A screen may
// have been checked while the master was waiting for its visual verdict.
func invalidateWatches(ctx context.Context, tx *store.Tx, repo string, j *uiJob) error {
	if len(j.Capture.Defines) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT i.item_key FROM ui_observation_keys k JOIN ui_items i
 ON i.repository_id=k.repository_id AND i.item_key=k.item_key
 WHERE i.repository_id=$1 AND i.inventory_project=$2 AND i.item_key<>$3 AND i.design_path=$4 AND k.observation_key=ANY($5)
 AND i.source_commit<>''`, repo, j.project, j.Key, j.Path, j.Capture.Defines)
	if err != nil {
		return err
	}
	defer rows.Close()
	var stale []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return err
		}
		stale = append(stale, key)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(stale) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, "UPDATE ui_items SET checked=false,valid_digest=NULL WHERE repository_id=$1 AND item_key=ANY($2)", repo, stale); err != nil {
		return err
	}
	return invalidateDependents(ctx, tx, repo, stale...)
}

// A check on a sibling can change while the browser is open. The declaration
// set, the evidence for placed masters and any new match must remain stable.
func sameCatalog(now, plan, work *uiJob) bool {
	if bytes.Equal(now.inventory, plan.inventory) {
		return true
	}
	var old, current pb.ImportInventory
	if proto.Unmarshal(plan.inventory, &old) != nil || proto.Unmarshal(now.inventory, &current) != nil || len(old.Items) != len(current.Items) {
		return false
	}
	watches := map[string]bool{}
	for _, key := range work.Capture.Watches {
		watches[key] = true
	}
	for i, item := range current.Items {
		before := old.Items[i]
		if work.Masters[item.Key] == "" && plan.Masters[item.Key] == "" {
			if now.permitted[item.Key] != "" && !proto.Equal(item, before) {
				keys, known := now.definitions[item.Key]
				if !known || slices.ContainsFunc(keys, func(key string) bool { return watches[key] }) {
					return false
				}
			}
			item.Observations, before.Observations = nil, nil
			if item.Declaration != nil && before.Declaration != nil && item.Key != plan.Key {
				item.Declaration.NodeId, before.Declaration.NodeId = "", ""
			}
		}
		if !proto.Equal(before, item) {
			return false
		}
	}
	return true
}
