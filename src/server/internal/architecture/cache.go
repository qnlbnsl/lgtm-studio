package architecture

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"sync"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// scanVersion is the version of ArchitectureScan that this server reads.
const scanVersion = 1

var (
	errScanTooLarge = errors.New("The scan is larger than the server accepts.")
	errScanDamaged  = errors.New("The scan could not be read.")
	errScanVersion  = errors.New("The scan has a version that this server does not know.")
)

// decodeScan decompresses and decodes the result of a scan. It stops at limit bytes, so that a
// small compressed result cannot fill the server's memory.
func decodeScan(compressed []byte, limit uint64) (*linkv1.ArchitectureScan, error) {
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, errScanDamaged
	}
	defer reader.Close()
	raw, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	if err != nil {
		return nil, errScanDamaged
	}
	if uint64(len(raw)) > limit {
		return nil, errScanTooLarge
	}
	scan := &linkv1.ArchitectureScan{}
	if err := proto.Unmarshal(raw, scan); err != nil {
		return nil, errScanDamaged
	}
	if scan.GetVersion() != scanVersion {
		return nil, errScanVersion
	}
	return scan, nil
}

// built is one graph in memory with what it was built from.
type built struct {
	// key is the identifier of a saved graph, or the key of a job's provisional graph.
	key string
	// version is the version of the corrections that the graph applies.
	version int64
	reader  graph.Reader
	scan    *linkv1.ArchitectureScan
	// previous is the scan of the graph before this one. It may be nil.
	previous *linkv1.ArchitectureScan
	// row says where a saved graph belongs. It is empty for a provisional graph.
	row graphRow
	// used orders the entries by their last use.
	used uint64
}

// graphCache keeps a few built graphs. A graph is built again from its scan, its plan and the
// corrections when it is missing, so losing an entry costs time and nothing else.
type graphCache struct {
	mu      sync.Mutex
	limit   int
	clock   uint64
	entries map[string]*built
	locks   map[string]*keyLock
	// scans holds the decoded scan of each job that this process drives, until the job ends.
	scans map[string]*linkv1.ArchitectureScan
}

type keyLock struct {
	mu      sync.Mutex
	waiters int
}

// get returns the graph of a key when it applies the version of the corrections.
func (c *graphCache) get(key string, version int64) *built {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[key]
	if entry == nil || entry.version != version {
		return nil
	}
	c.clock++
	entry.used = c.clock
	return entry
}

// stale returns the graph of a key whatever corrections it applies, for its decoded scans.
func (c *graphCache) stale(key string) *built {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.entries[key]
}

// put keeps a graph and drops the entry that was used longest ago when the cache is full.
func (c *graphCache) put(entry *built) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]*built)
	}
	c.clock++
	entry.used = c.clock
	c.entries[entry.key] = entry
	for len(c.entries) > max(c.limit, 1) {
		oldest := ""
		for key, candidate := range c.entries {
			if oldest == "" || candidate.used < c.entries[oldest].used {
				oldest = key
			}
		}
		delete(c.entries, oldest)
	}
}

// drop forgets the graph of a key.
func (c *graphCache) drop(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

// lock serialises the builds of one key, so that two readers of a missing graph build it once.
func (c *graphCache) lock(key string) func() {
	c.mu.Lock()
	if c.locks == nil {
		c.locks = make(map[string]*keyLock)
	}
	held := c.locks[key]
	if held == nil {
		held = &keyLock{}
		c.locks[key] = held
	}
	held.waiters++
	c.mu.Unlock()
	held.mu.Lock()
	return func() {
		held.mu.Unlock()
		c.mu.Lock()
		held.waiters--
		if held.waiters == 0 {
			delete(c.locks, key)
		}
		c.mu.Unlock()
	}
}

// keepScan keeps the decoded scan of a running job.
func (c *graphCache) keepScan(jobID string, scan *linkv1.ArchitectureScan) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.scans == nil {
		c.scans = make(map[string]*linkv1.ArchitectureScan)
	}
	c.scans[jobID] = scan
}

// jobScan returns the decoded scan of a running job, or nil.
func (c *graphCache) jobScan(jobID string) *linkv1.ArchitectureScan {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.scans[jobID]
}

// dropJob forgets the scan and the provisional graph of a job.
func (c *graphCache) dropJob(jobID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.scans, jobID)
	delete(c.entries, provisionalKey(jobID))
}

// provisionalKey names the graph that a job builds for its agent before the plan arrives.
func provisionalKey(jobID string) string { return "job:" + jobID }

// materials is what a saved graph is built from, read in one read or one write.
type materials struct {
	row          graphRow
	version      int64
	scan         *linkv1.ArchitectureScan
	previous     *linkv1.ArchitectureScan
	scanData     []byte
	previousGz   []byte
	plan         *lgtmv1.ArchitecturePlan
	corrections  []*lgtmv1.ArchitectureCorrection
	descriptions []graph.Description
	work         []graph.Work
	notes        []graph.ChangeNote
}

// gather reads what the build of a saved graph needs. It reuses the decoded scans of an entry
// that applies older corrections.
func (s *Service) gather(ctx context.Context, q querier, row graphRow) (*materials, error) {
	if !row.hasScan {
		return nil, errSummaryOnly
	}
	repo, err := readRepo(ctx, q, row.repositoryID)
	if err != nil {
		return nil, err
	}
	m := &materials{row: row, version: repo.correctionsVersion}
	if old := s.cache.stale(row.id); old != nil {
		m.scan, m.previous = old.scan, old.previous
	} else {
		if m.scanData, err = readGraphScan(ctx, q, row.id); err != nil {
			return nil, err
		}
		if len(m.scanData) == 0 {
			return nil, errSummaryOnly
		}
		if _, m.previousGz, err = previousScanOf(ctx, q, row.repositoryID, row.seq); err != nil {
			return nil, err
		}
	}
	if m.plan, err = readGraphPlan(ctx, q, row.id); err != nil {
		return nil, err
	}
	if m.work, err = s.teamWorkOf(ctx, q, row.repositoryID); err != nil {
		return nil, err
	}
	if m.corrections, err = listCorrections(ctx, q, row.repositoryID); err != nil {
		return nil, err
	}
	if m.descriptions, err = listDescriptions(ctx, q, row.repositoryID); err != nil {
		return nil, err
	}
	if m.notes, err = listChangeNotes(ctx, q, row.id); err != nil {
		return nil, err
	}
	return m, nil
}

// assemble builds a saved graph from its materials and keeps it.
func (s *Service) assemble(m *materials) (*built, error) {
	if m.scan == nil {
		scan, err := decodeScan(m.scanData, s.limits.MaxScanBytes)
		if err != nil {
			return nil, errRead
		}
		m.scan = scan
		if len(m.previousGz) > 0 {
			// The recent changes are an extra. A previous scan that cannot be read leaves them out.
			if previous, err := decodeScan(m.previousGz, s.limits.MaxScanBytes); err == nil {
				m.previous = previous
			}
		}
		m.scanData, m.previousGz = nil, nil
	}
	reader, err := s.engine.Build(s.input(m.row, m.scan, m.previous, m.plan, m.corrections, m.descriptions, m.work, m.notes))
	if err != nil || reader == nil {
		return nil, errBuild
	}
	entry := &built{key: m.row.id, version: m.version, reader: reader, scan: m.scan, previous: m.previous, row: m.row}
	s.cache.put(entry)
	return entry, nil
}

// input is the input of the build of one saved graph.
func (s *Service) input(row graphRow, scan, previous *linkv1.ArchitectureScan, plan *lgtmv1.ArchitecturePlan,
	corrections []*lgtmv1.ArchitectureCorrection, descriptions []graph.Description, work []graph.Work, notes []graph.ChangeNote) graph.Input {
	return graph.Input{
		ID: row.id, RepositoryID: row.repositoryID, JobID: row.jobID, CreatedAt: row.createdAt,
		Scan: scan, Plan: plan, AgentReviewed: row.agentReviewed, Previous: previous, Corrections: corrections,
		Descriptions: descriptions, Work: work, Notes: notes,
		Checkout: &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_FolderId{FolderId: row.folderID}},
		RunnerID: row.machineID, RunnerName: row.machineName,
	}
}

// graphFor returns the built graph of a saved graph inside a read or a write. It builds the graph
// when the cache does not hold it with the corrections of now.
func (s *Service) graphFor(ctx context.Context, q querier, row graphRow) (*built, error) {
	if !row.hasScan {
		s.cache.drop(row.id)
		return nil, errSummaryOnly
	}
	repo, err := readRepo(ctx, q, row.repositoryID)
	if err != nil {
		return nil, err
	}
	if entry := s.cache.get(row.id, repo.correctionsVersion); entry != nil {
		return entry, nil
	}
	unlock := s.cache.lock(row.id)
	defer unlock()
	if entry := s.cache.get(row.id, repo.correctionsVersion); entry != nil {
		return entry, nil
	}
	m, err := s.gather(ctx, q, row)
	if err != nil {
		return nil, err
	}
	return s.assemble(m)
}

// open returns the built graph of a saved graph for a read of the website. It reads the database
// in short reads and builds outside them, so that a large build holds no database connection.
func (s *Service) open(ctx context.Context, graphID string) (*built, error) {
	if !validOwnID(graphID) {
		return nil, errInvalid
	}
	var row graphRow
	var version int64
	var blueprint blueprintRow
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		if row, err = readGraph(ctx, tx, graphID); errors.Is(err, errNoGraph) {
			// A version of a blueprint is read like a graph, from its own table.
			blueprint, err = readBlueprint(ctx, tx, graphID)
			row.blueprint = err == nil
			return err
		} else if err != nil {
			return err
		}
		repo, err := readRepo(ctx, tx, row.repositoryID)
		version = repo.correctionsVersion
		return err
	})
	if err != nil {
		return nil, err
	}
	if row.blueprint {
		return s.openBlueprint(blueprint)
	}
	if !row.hasScan {
		s.cache.drop(row.id)
		return nil, errSummaryOnly
	}
	if entry := s.cache.get(row.id, version); entry != nil {
		return entry, nil
	}
	unlock := s.cache.lock(row.id)
	defer unlock()
	if entry := s.cache.get(row.id, version); entry != nil {
		return entry, nil
	}
	var m *materials
	err = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		m, err = s.gather(ctx, tx, row)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.assemble(m)
}

// infoOf describes a built graph. The identity of the graph comes from its row, because the row
// is what the server saved.
func infoOf(reader graph.Reader, row graphRow, scan *linkv1.ArchitectureScan) *lgtmv1.ArchitectureGraphInfo {
	info := &lgtmv1.ArchitectureGraphInfo{}
	if described := reader.Info(); described != nil {
		info = proto.Clone(described).(*lgtmv1.ArchitectureGraphInfo)
	}
	info.Id, info.RepositoryId, info.JobId = row.id, row.repositoryID, row.jobID
	info.CreatedAt = timestamppb.New(row.createdAt)
	if row.blueprint {
		// A blueprint has no checkout, no runner and no revision.
		info.Blueprint, info.AgentReviewed = true, true
		info.Checkout, info.RunnerId, info.RunnerName, info.Revision = nil, "", "", ""
		return info
	}
	info.AgentReviewed = row.agentReviewed
	info.Analysis, info.IncompleteSentence = row.analysis, row.incompleteSentence
	info.Checkout = &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_FolderId{FolderId: row.folderID}}
	info.RunnerId, info.RunnerName = row.machineID, row.machineName
	if scan != nil {
		info.Revision, info.Branch, info.Dirty = scan.GetRevision(), scan.GetBranch(), scan.GetDirty()
		if info.DirtyFiles == 0 {
			info.DirtyFiles = uint32(len(scan.GetDirtyPaths()))
		}
	}
	return info
}
