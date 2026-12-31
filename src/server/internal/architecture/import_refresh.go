package architecture

import (
	"context"
	"errors"
	"path"
	"slices"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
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
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		return s.applyImportCommits(ctx, tx, w, request, probe)
	})
}

// Check the cursor again under lock. A delayed probe cannot close or
// invalidate a session that the owner has already restarted.
func (s *Service) applyImportCommits(ctx context.Context, tx *store.Tx, w importWatch, request *link.ArchitectureProbe, probe *link.ArchitectureProbeReply) error {
	var raw string
	var data []byte
	// A local merge can hold the cursor only for its command's lifetime.
	// Allow a minute from GitHub approval for the receipt. The retry timer
	// moves every 15 seconds and must never extend that window.
	err := tx.QueryRow(ctx, `SELECT import_extras,import_session FROM projects p WHERE id=$1 AND repository_id=$2
 AND kind='import' AND NOT archived AND NOT deleted AND import_status IN ($3,$4)
 AND NOT EXISTS(SELECT 1 FROM agents WHERE id=p.lead_agent_id AND state='starting')
 AND NOT EXISTS(SELECT 1 FROM project_merges m JOIN projects target ON target.id=m.project_id
 WHERE target.repository_id=p.repository_id AND (
   (m.state='merging' AND m.github_merge_commit='' AND EXISTS(
     SELECT 1 FROM link_commands c WHERE c.id=m.command_id AND c.outcome IS NULL AND c.expires_at>clock_timestamp()))
   OR (m.state='waiting' AND m.delivery_phase='merge'
     AND coalesce(m.decided_at,m.requested_at)>clock_timestamp() - interval '1 minute')))
 AND coalesce(nullif(import_checked_commit,''),import_start_commit)=$5`+currentImport+` FOR UPDATE`, w.Project, w.Repo, int32(webv1.ImportStatus_IMPORT_STATUS_COMPLETE), int32(webv1.ImportStatus_IMPORT_STATUS_PARTIAL), w.Since).Scan(&raw, &data)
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
	extras, err := importscope.DecodeExtras(raw)
	if err != nil {
		return err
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
	var scanData []byte
	err = tx.QueryRow(ctx, `SELECT g.scan FROM architecture_graphs g JOIN import_discovery d ON d.job_id=g.job_id
 WHERE d.project_id=$1 AND d.part='architecture' AND g.repository_id=$2 AND g.scan IS NOT NULL ORDER BY g.seq DESC LIMIT 1`, w.Project, w.Repo).Scan(&scanData)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	covered := map[string]bool{}
	if len(scanData) > 0 {
		scan, err := decodeScan(scanData, s.limits.MaxScanBytes)
		if err != nil {
			return err
		}
		for _, f := range scan.Files {
			covered[f.Path] = true
		}
	}
	nextStatus := webv1.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH
	// A cell that only misses its first evidence keeps what it has, unless a change touches it.
	missing := session.Remaining.Cells
	session.Remaining.UnaffectedCells = nil
	session.Remaining.UnaffectedUiKeys = nil
	var touched []*webv1.ImportExtraChoice
	var changed bool
	if probe.ImportCompared && !probe.ImportCommitsTruncated {
		var affected map[string]bool
		if len(request.ImportComponents) == 0 {
			var recorded bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM ui_items WHERE repository_id=$1 AND inventory_project=$2)", w.Repo, w.Project).Scan(&recorded); err != nil {
				return err
			}
			if !recorded {
				affected = map[string]bool{}
			}
		} else if classified := classifiedComponents(request, probe, extras); classified != nil {
			// A component outside the changed file can also import it. The
			// declaration partition proves nothing about such a dependency.
			independent := probe.IndependentSources
			if len(probe.ChangedComponents) == 0 {
				independent = request.ImportDependencySources
			}
			session.Remaining.UnaffectedUiKeys, affected, err = unaffectedUI(ctx, tx, w, classified, independent)
			if err != nil {
				return err
			}
		}
		touched, changed = outsideChanges(probe.ImportCommits, covered, extras, session.Remaining, affected)
		if err := advanceInterfaceEvidence(ctx, tx, w, probe.Revision, extras, touched, session.Remaining.UnaffectedUiKeys); err != nil {
			return err
		}
	}
	if !probe.ImportCompared || probe.ImportCommitsTruncated {
		// History was rewritten or the complete set of paths is unknown.
		// Recheck the saved selection without inventing any changed paths.
		session.Remaining.Architecture = true
		session.Remaining.Cells = nil
		for _, cell := range extras.GetCells() {
			if cell.Timing == webv1.ImportExtraChoice_TIMING_NOW {
				session.Remaining.Cells = append(session.Remaining.Cells, cell)
			}
		}
	} else if !changed {
		session.Remaining.UnaffectedCells = missing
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
func advanceInterfaceEvidence(ctx context.Context, tx *store.Tx, w importWatch, revision string, extras *webv1.ImportExtras, touched []*webv1.ImportExtraChoice, kept []string) error {
	var untouched []string
	for _, cell := range extras.GetCells() {
		if cell.Part == webv1.ImportPart_IMPORT_PART_INTERFACE && cell.Timing == webv1.ImportExtraChoice_TIMING_NOW && !slices.Contains(touched, cell) {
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

// A nested component owns its files even when the owner skipped it.
// Use the same boundary for the comparison and the subsequent refresh.
func ownsImportFile(extras *webv1.ImportExtras, cell *webv1.ImportExtraChoice, file string) bool {
	dir := path.Dir(file)
	return importpaths.OwnsDirectory(cell.Component, dir) && !slices.ContainsFunc(extras.Cells, func(c *webv1.ImportExtraChoice) bool {
		return c.Part == cell.Part && len(c.Component) > len(cell.Component) && importpaths.OwnsDirectory(c.Component, dir)
	})
}

// outsideChanges adds the changed cells and paths to the remainder. It returns every selected cell
// that a commit touched, and whether anything that the import covers changed.
func outsideChanges(commits []*link.ArchitectureScanCommit, covered map[string]bool, extras *webv1.ImportExtras, left *link.ImportRemainder, affected map[string]bool) (touched []*webv1.ImportExtraChoice, changed bool) {
	seen := map[string]bool{}
	for _, commit := range commits {
		for _, file := range commit.Paths {
			if seen[file] {
				continue
			}
			seen[file] = true
			hit := covered[file]
			if hit {
				left.Architecture = true
			}
			for _, cell := range extras.GetCells() {
				if cell.Timing != webv1.ImportExtraChoice_TIMING_NOW {
					continue
				}
				shared := cell.Part == webv1.ImportPart_IMPORT_PART_INTERFACE && (affected[cell.Component] || affected == nil && interfaceInput(file))
				if !shared && !ownsImportFile(extras, cell, file) {
					continue
				}
				hit = true
				touched = append(touched, cell)
				if !slices.ContainsFunc(left.Cells, func(c *webv1.ImportExtraChoice) bool { return c.Component == cell.Component && c.Part == cell.Part }) {
					left.Cells = append(left.Cells, cell)
				}
			}
			if hit {
				changed = true
				if len(left.ChangedPaths) < 20 && len(file) <= 1024 {
					left.ChangedPaths = append(left.ChangedPaths, file)
				}
			}
		}
	}
	return touched, changed
}
