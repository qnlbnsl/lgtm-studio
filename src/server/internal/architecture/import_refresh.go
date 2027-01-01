package architecture

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type importWatch struct {
	Project, Repo, Machine, Path, Branch, Since string
}

// Only the latest import owns the repository watch. A delayed check of a
// completed predecessor must not take the unfinished slot from its successor.
const currentImport = ` AND NOT EXISTS(SELECT 1 FROM projects newer WHERE newer.repository_id=p.repository_id
 AND newer.kind='import' AND NOT newer.archived AND NOT newer.deleted AND newer.id<>p.id
 AND p.import_status=2 AND (newer.id>p.id OR newer.import_status<>2))`

// The graph can have been drawn from a worktree that has since closed.
// Compare the registered base checkout, even when no page watches the graph.
func (s *Service) checkFinishedImports(ctx context.Context) {
	var imports []importWatch
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `SELECT p.id,p.repository_id,f.machine_id,f.resolved_path,p.merge_target,
 coalesce(nullif(p.import_checked_commit,''),p.import_start_commit) FROM projects p
 JOIN repository_folders f ON f.id=p.folder_id AND f.repository_id=p.repository_id AND f.machine_id=p.machine_id
 WHERE p.kind='import' AND NOT p.archived AND NOT p.deleted AND p.import_status IN ($1,$2)
 AND p.import_start_commit IS NOT NULL AND p.import_session IS NOT NULL`+currentImport, int32(webv1.ImportStatus_IMPORT_STATUS_COMPLETE), int32(webv1.ImportStatus_IMPORT_STATUS_PARTIAL))
		if err != nil {
			return err
		}
		imports, err = pgx.CollectRows(rows, pgx.RowToStructByPos[importWatch])
		return err
	})
	if err != nil {
		s.log.WarnContext(ctx, "Studio could not read finished imports.", "error", err)
		return
	}
	for _, watch := range imports {
		if !s.online(watch.Machine) {
			continue
		}
		s.mu.Lock()
		if s.stopped || s.shutdown.Err() != nil {
			s.mu.Unlock()
			return
		}
		s.working.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.working.Done()
			ctx, cancel := context.WithTimeout(s.shutdown, s.limits.CallTimeout)
			defer cancel()
			if err := s.checkImport(ctx, watch); err != nil && ctx.Err() == nil {
				s.log.DebugContext(ctx, "Studio could not check an import.", "error", err)
			}
		}()
	}
}

func (s *Service) checkImport(ctx context.Context, w importWatch) error {
	request := &link.ArchitectureProbe{ImportSince: w.Since}
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return s.importTips(ctx, tx, w, request)
	}); err != nil {
		return err
	}
	reply, _, err := s.call(ctx, w.Machine, w.Path, &link.ArchitectureCall{Action: &link.ArchitectureCall_Probe{Probe: request}}, 0)
	if err != nil {
		return err
	}
	probe := reply.GetProbe()
	if probe.GetBranch() != w.Branch || probe.GetRevision() == "" || probe.Revision == w.Since {
		return nil
	}
	proof, err := s.refreshDecision(ctx, w, request, probe)
	if err != nil {
		return err
	}
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		return s.applyImportCommits(ctx, tx, w, request, probe, proof)
	})
}

// Check the cursor again under lock. A delayed probe cannot close or
// invalidate a session that the owner has already restarted.
func (s *Service) applyImportCommits(ctx context.Context, tx *store.Tx, w importWatch, request *link.ArchitectureProbe, probe *link.ArchitectureProbeReply, proof *refreshProof) error {
	var data []byte
	// A local merge can hold the cursor only for its command's lifetime.
	// Allow a minute from GitHub approval for the receipt. The retry timer
	// moves every 15 seconds and must never extend that window.
	err := tx.QueryRow(ctx, `SELECT import_session FROM projects p WHERE id=$1 AND repository_id=$2
 AND kind='import' AND NOT archived AND NOT deleted AND import_status IN ($3,$4)
 AND NOT EXISTS(SELECT 1 FROM agents WHERE id=p.lead_agent_id AND state='starting')
 AND NOT EXISTS(SELECT 1 FROM project_merges m JOIN projects target ON target.id=m.project_id
 WHERE target.repository_id=p.repository_id AND (
   (m.state='merging' AND m.github_merge_commit='' AND EXISTS(
     SELECT 1 FROM link_commands c WHERE c.id=m.command_id AND c.outcome IS NULL AND c.expires_at>clock_timestamp()))
   OR (m.state='waiting' AND m.delivery_phase='merge'
     AND coalesce(m.decided_at,m.requested_at)>clock_timestamp() - interval '1 minute')))
 AND coalesce(nullif(import_checked_commit,''),import_start_commit)=$5`+currentImport+` FOR UPDATE`, w.Project, w.Repo, int32(webv1.ImportStatus_IMPORT_STATUS_COMPLETE), int32(webv1.ImportStatus_IMPORT_STATUS_PARTIAL), w.Since).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// The runner may have observed a merge before its receipt arrived.
	// Pending merges defer the probe above. If one settled during the
	// probe, discard the old comparison and retry from the same cursor.
	current := &link.ArchitectureProbe{ImportSince: w.Since}
	if err := s.importTips(ctx, tx, w, current); err != nil {
		return err
	}
	if !proto.Equal(request, current) {
		return nil
	}
	in, payload, err := s.refreshInput(ctx, tx, w, request, probe)
	if err != nil {
		return err
	}
	if proof == nil || sha256.Sum256(payload) != proof.input {
		return nil
	}
	if !acceptsRefresh(in, proof.result) {
		return errBadReply
	}
	session := new(link.ImportSession)
	if err = proto.Unmarshal(data, session); err != nil {
		return err
	}
	if session.Remaining == nil {
		session.Remaining = new(link.ImportRemainder)
	}
	if !session.Archived {
		return nil
	}
	nextStatus := webv1.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH
	left := session.Remaining
	result := proof.result
	missing := slices.Clone(left.Cells)
	left.UnaffectedCells = nil
	left.UnaffectedUiKeys = result.UnaffectedUiKeys
	left.Architecture = left.Architecture || result.Architecture
	left.ChangedPaths = result.ChangedPaths
	touched := result.Cells
	for _, cell := range touched {
		if !slices.ContainsFunc(left.Cells, func(c *webv1.ImportExtraChoice) bool { return cell.Component == c.Component && cell.Part == c.Part }) {
			left.Cells = append(left.Cells, cell)
		}
	}
	if err := advanceInterfaceEvidence(ctx, tx, w, probe.Revision, result.UnaffectedCells, result.UnaffectedUiKeys); err != nil {
		return err
	}
	if !result.Architecture && len(touched) == 0 {
		left.UnaffectedCells = missing
		// A pending automatic delivery is pinned to an exact base. Even
		// an unrelated change can invalidate it. Keep the Partial status
		// and update the next start without reopening unaffected cells.
		var pending bool
		if session.Remaining.Delivery {
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM import_local_delivery WHERE project_id=$1 AND delivered_commit='')
 OR EXISTS(SELECT 1 FROM import_github_delivery WHERE project_id=$1)`, w.Project).Scan(&pending); err != nil {
				return err
			}
		}
		if !pending {
			_, err = tx.Exec(ctx, "UPDATE projects SET import_checked_commit=$2 WHERE id=$1", w.Project, probe.Revision)
			return err
		}
		nextStatus = webv1.ImportStatus_IMPORT_STATUS_PARTIAL
	} else {
		for _, cell := range missing {
			if !slices.ContainsFunc(touched, func(c *webv1.ImportExtraChoice) bool { return c.Component == cell.Component && c.Part == cell.Part }) {
				session.Remaining.UnaffectedCells = append(session.Remaining.UnaffectedCells, cell)
			}
		}
	}
	session.Remaining.Revision = probe.Revision
	data, err = proto.Marshal(session)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "UPDATE projects SET import_checked_commit=$2, import_status=$3, import_session=$4 WHERE id=$1", w.Project, probe.Revision, int32(nextStatus), data); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: w.Project, Change: store.Saved})
}

// Move the evidence with the cursor, including when a partial import needs
// no refresh or only a new architecture map. Never bridge a missing comparison.
func advanceInterfaceEvidence(ctx context.Context, tx *store.Tx, w importWatch, revision string, cells []*webv1.ImportExtraChoice, kept []string) error {
	var untouched []string
	for _, cell := range cells {
		if cell.Part == webv1.ImportPart_IMPORT_PART_INTERFACE {
			untouched = append(untouched, cell.Component)
		}
	}
	if len(untouched) == 0 && len(kept) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE ui_items SET verified_through=$4
 WHERE repository_id=$1 AND inventory_project=$2 AND source_commit<>''
 AND (source_commit=$3 OR verified_through=$3)
 AND (cell=ANY($5) OR item_key=ANY($6))`, w.Repo, w.Project, w.Since, revision, untouched, kept)
	return err
}

func (s *Service) importTips(ctx context.Context, tx querier, w importWatch, request *link.ArchitectureProbe) error {
	repo := w.Repo
	add := func(hash, base string, merge bool) {
		if hash != "" {
			request.ImportTips = append(request.ImportTips, &link.ImportHistoryTip{Commit: hash, DeliveryBase: base, ProjectMerge: merge})
		}
	}
	work, err := s.teamWorkOf(ctx, tx, repo)
	if err != nil {
		return err
	}
	for _, task := range work {
		for _, hash := range task.Commits {
			add(hash, "", false)
		}
	}
	rows, err := tx.Query(ctx, `SELECT commit_id,delivery_base FROM studio_history WHERE repository_id=$1 ORDER BY commit_id`, repo)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var hash, base string
		if err := rows.Scan(&hash, &base); err != nil {
			return err
		}
		add(hash, base, base == "")
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	return importComponents(ctx, tx, w, request)
}
