package architecture

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/linkrevision"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Each component is requested once regardless of how many states it has.
// A partial inventory must never authorize a narrower comparison.
func importComponents(ctx context.Context, q querier, w importWatch, request *link.ArchitectureProbe) error {
	rows, err := q.Query(ctx, `SELECT DISTINCT source_path,component_name FROM ui_items
 WHERE repository_id=$1 AND inventory_project=$2 ORDER BY source_path,component_name LIMIT $3`, w.Repo, w.Project, importlimits.Components+importlimits.Screens+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		c := new(link.ImportComponent)
		if err := rows.Scan(&c.SourcePath, &c.Name); err != nil {
			return err
		}
		if files := request.ImportDependencySources; len(files) == 0 || files[len(files)-1] != c.SourcePath {
			request.ImportDependencySources = append(files, c.SourcePath)
		}
		if c.Name != "" {
			request.ImportComponents = append(request.ImportComponents, c)
		}
	}
	if len(request.ImportComponents) > importlimits.Components || count > importlimits.Components+importlimits.Screens || !fitsImportProbe(w.Path, request) {
		request.ImportComponents = nil
		request.ImportDependencySources = nil
	}
	// Without the complete history, count every commit as potentially external.
	if !fitsImportProbe(w.Path, request) {
		request.ImportTips = nil
		if !fitsImportProbe(w.Path, request) {
			return errBadReply
		}
	}
	return rows.Err()
}

// Include the checkout path, the identifier assigned by the hub and all wrappers.
func fitsImportProbe(checkout string, request *link.ArchitectureProbe) bool {
	action := &link.ArchitectureCall{Action: &link.ArchitectureCall_Probe{Probe: request}}
	call := &link.MachineCall{CallId: strings.Repeat("0", 36), CheckoutPath: checkout, Kind: &link.MachineCall_Architecture{Architecture: action}}
	return proto.Size(&link.ServeResponse{Down: &link.ServeResponse_Call{Call: call}}) < linkrevision.MessageBytes
}

// A refresh is calculated outside the write transaction. The digest binds
// the result to the exact saved dependencies, flow destinations and consent.
type refreshProof struct {
	input  [sha256.Size]byte
	result *link.ImportRemainder
}

func (s *Service) refreshInput(ctx context.Context, q querier, w importWatch, request *link.ArchitectureProbe, probe *link.ArchitectureProbeReply) (*link.ImportRefresh, []byte, error) {
	var raw string
	if err := q.QueryRow(ctx, "SELECT import_extras FROM projects WHERE id=$1 AND repository_id=$2", w.Project, w.Repo).Scan(&raw); err != nil {
		return nil, nil, err
	}
	extras, err := importscope.DecodeExtras(raw)
	if err != nil {
		return nil, nil, err
	}
	in := &link.ImportRefresh{Request: request, Comparison: probe, Selection: extras}
	if probe.ImportCompared && !probe.ImportCommitsTruncated && len(probe.ImportCommits) > 0 {
		if err := s.refreshEvidence(ctx, q, w, in); err != nil {
			return nil, nil, err
		}
	}
	if in.Incomplete || proto.Size(in) > importlimits.InventoryBytes {
		in = &link.ImportRefresh{Request: request, Comparison: probe, Selection: extras, Incomplete: true}
	}
	data, err := (proto.MarshalOptions{Deterministic: true}).Marshal(in)
	if len(data) > importlimits.InventoryBytes {
		return nil, nil, errBadReply
	}
	return in, data, err
}

// Read only the small capture script. Neither the original image nor its
// editable layer tree participates in a refresh dependency comparison.
func (s *Service) refreshEvidence(ctx context.Context, q querier, w importWatch, in *link.ImportRefresh) error {
	var data []byte
	err := q.QueryRow(ctx, `SELECT g.scan FROM architecture_graphs g JOIN import_discovery d ON d.job_id=g.job_id
 WHERE d.project_id=$1 AND d.part='architecture' AND g.repository_id=$2 AND g.scan IS NOT NULL ORDER BY g.seq DESC LIMIT 1`, w.Project, w.Repo).Scan(&data)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if len(data) > 0 {
		scan, err := decodeScan(data, s.limits.MaxScanBytes)
		if err != nil {
			return err
		}
		changed := map[string]bool{}
		for _, c := range in.Comparison.ImportCommits {
			for _, name := range c.Paths {
				changed[name] = true
			}
		}
		for _, file := range scan.Files {
			if changed[file.Path] {
				in.CoveredPaths = append(in.CoveredPaths, file.Path)
			}
		}
	}
	data = nil
	err = q.QueryRow(ctx, "SELECT record FROM mockup_revisions WHERE scope=$1 ORDER BY revision DESC LIMIT 1", "project:"+w.Project).Scan(&data)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if len(data) > 0 {
		var record link.RecordMocksRequest
		if proto.Unmarshal(data, &record) == nil {
			in.Mocks = &link.RecordMocksRequest{}
			for _, screen := range record.Screens {
				in.Mocks.Screens = append(in.Mocks.Screens, &link.MockScreenRecord{Id: screen.Id})
			}
			for _, c := range record.Components {
				in.Mocks.Components = append(in.Mocks.Components, &link.MockComponentRecord{SourcePath: c.SourcePath, Name: c.Name, ScreenIds: c.ScreenIds})
			}
		}
	}
	rows, err := q.Query(ctx, `SELECT item_key,cell,source_path,component_name,route,screen_ids,source_commit,verified_through,capture_script
 FROM ui_items WHERE repository_id=$1 AND inventory_project=$2 ORDER BY item_key`, w.Repo, w.Project)
	if err != nil {
		return err
	}
	defer rows.Close()
	entries := map[string]*link.ImportRefreshItem{}
	size := proto.Size(in)
	for rows.Next() {
		row := new(link.ImportRefreshItem)
		var ids string
		var raw []byte
		if err := rows.Scan(&row.Key, &row.Cell, &row.SourcePath, &row.Name, &row.Route, &ids, &row.SourceCommit, &row.VerifiedThrough, &raw); err != nil {
			return err
		}
		if ids != "" {
			row.ScreenIds = strings.Split(ids, ",")
		}
		var script link.UiPageScript
		if len(raw) > 0 && json.Unmarshal(raw, &script) == nil && script.Route != "" {
			row.Captured = true
			for _, ref := range script.Instances {
				row.Instances = append(row.Instances, ref.GetKey())
			}
			slices.Sort(row.Instances)
			row.Instances = slices.Compact(row.Instances)
		}
		size += proto.Size(row) + 5
		if size > importlimits.InventoryBytes {
			in.Incomplete = true
			return nil
		}
		entries[row.Key] = row
		in.Items = append(in.Items, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	flows, err := q.Query(ctx, `SELECT DISTINCT f.screen_key,f.destination_key FROM ui_flows f JOIN ui_items i ON i.repository_id=f.repository_id AND i.item_key=f.screen_key
 WHERE f.repository_id=$1 AND i.inventory_project=$2 ORDER BY f.screen_key,f.destination_key`, w.Repo, w.Project)
	if err != nil {
		return err
	}
	defer flows.Close()
	for flows.Next() {
		var from, to string
		if err := flows.Scan(&from, &to); err != nil {
			return err
		}
		size += len(to) + 5
		if size > importlimits.InventoryBytes || entries[from] == nil {
			in.Incomplete = true
			return nil
		}
		entries[from].Destinations = append(entries[from].Destinations, to)
	}
	return flows.Err()
}

func (s *Service) refreshDecision(ctx context.Context, w importWatch, request *link.ArchitectureProbe, probe *link.ArchitectureProbeReply) (*refreshProof, error) {
	var raw []byte
	err := s.store.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		var err error
		_, raw, err = s.refreshInput(ctx, q, w, request, probe)
		return err
	})
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(raw)
	header := &link.ArchitectureProbe{ImportSince: w.Since, Revision: probe.Revision, RefreshSize: uint64(len(raw)), RefreshSha256: digest[:]}
	action := &link.ArchitectureCall{Action: &link.ArchitectureCall_Probe{Probe: header}}
	hub := s.hub()
	if hub == nil {
		return nil, errNoAnswer
	}
	result, err := hub.Call(ctx, w.Machine, machinecalls.Request{
		Call:   &link.MachineCall{CheckoutPath: w.Path, Kind: &link.MachineCall_Architecture{Architecture: action}},
		Upload: raw, Download: importlimits.PlanBytes,
	})
	if err != nil {
		return nil, err
	}
	receipt := result.Reply.GetArchitecture().GetProbe()
	sum := sha256.Sum256(result.Data)
	var remaining link.ImportRemainder
	if result.EndError != nil || receipt.GetRevision() != probe.Revision || receipt.Branch != probe.Branch || !bytes.Equal(receipt.RefreshSha256, sum[:]) || proto.Unmarshal(result.Data, &remaining) != nil || remaining.Revision != probe.Revision {
		return nil, errBadReply
	}
	return &refreshProof{input: digest, result: &remaining}, nil
}

// The runner may return only the keys and choices that were granted.
func acceptsRefresh(in *link.ImportRefresh, left *link.ImportRemainder) bool {
	if left == nil || left.Revision != in.Comparison.Revision || len(left.ChangedPaths) > 20 {
		return false
	}
	type scope struct {
		part webv1.ImportPart
		name string
	}
	offered := map[scope]bool{}
	for _, c := range in.Selection.GetCells() {
		if c.Timing == webv1.ImportExtraChoice_TIMING_NOW {
			offered[scope{c.Part, c.Component}] = true
		}
	}
	for _, group := range [][]*webv1.ImportExtraChoice{left.Cells, left.UnaffectedCells} {
		for _, c := range group {
			id := scope{c.Part, c.Component}
			if !offered[id] || c.Timing != webv1.ImportExtraChoice_TIMING_NOW {
				return false
			}
			delete(offered, id)
		}
	}
	entries := map[string]bool{}
	for _, item := range in.Items {
		entries[item.Key] = true
	}
	for _, key := range left.UnaffectedUiKeys {
		if !entries[key] {
			return false
		}
		delete(entries, key)
	}
	return true
}
