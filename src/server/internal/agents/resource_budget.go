package agents

import (
	"context"
	"errors"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ActiveWorkers limits the next burst to two more launches than the current
// activity. Include coordinators and explorers from every project.
func ActiveWorkers(ctx context.Context, tx *store.Tx, machine string) (uint32, error) {
	var n uint32
	err := tx.QueryRow(ctx, `SELECT count(*) FROM agents WHERE machine_id=$1
 AND role IN ('builder','reviewer','test_writer','explorer','team_lead') AND state IN ('starting','working')`, machine).Scan(&n)
	return n, err
}

func managedWorker(role string) bool {
	return pooledRole(role) || role == roleTeamLead || role == "explorer"
}

// workerBudget runs under the target machine lock. The project setting
// limits its share, never the load allowed from other projects. A wake
// replaces its own reservation. Never count the same agent twice.
func workerBudget(ctx context.Context, tx *store.Tx, projectID, machineID, role, resuming string) (string, error) {
	if !managedWorker(role) {
		return "", nil
	}
	extras, err := projects.ImportExtras(ctx, tx, projectID)
	if err != nil {
		return "", err
	}
	var p machines.Pressure
	var level string
	var data []byte
	err = tx.QueryRow(ctx, `SELECT m.resource_usage,m.facts,c.cpu_percent,c.memory_percent,c.disk_pressure_percent,
 c.load_at,COALESCE(c.reserved_threads,0),COALESCE(c.worker_cores,0),COALESCE(c.resource_window,1)
 FROM machines m LEFT JOIN link_connections c ON c.machine_id=m.id WHERE m.id=$1`, machineID).
		Scan(&level, &data, &p.CPU, &p.Memory, &p.Disk, &p.At, &p.Reserved, &p.WorkerCores, &p.Window)
	if err != nil {
		return "", err
	}
	var facts linkv1.Facts
	if err := proto.Unmarshal(data, &facts); err != nil {
		return "", err
	}
	var active, local, leads, localLeads uint32
	// Include the short claim hold only for imports with confirmed scope.
	// Other workers take a place at launch or when they wake.
	working := " AND a.state IN ('starting','working')"
	if extras != nil {
		working = ` AND (a.state IN ('starting','working') OR a.state='idle' AND EXISTS (
 SELECT 1 FROM tasks t JOIN task_events e ON e.task_id=t.id
 WHERE t.holder_agent_id=a.id AND t.state='claimed'
 AND (e.at>statement_timestamp()-interval '1 minute' OR a.last_output_at>statement_timestamp()-interval '1 minute')))`
	}
	err = tx.QueryRow(ctx, `SELECT count(*),count(CASE WHEN a.project_id=$2 THEN 1 END),
 count(CASE WHEN a.role='team_lead' THEN 1 END),
 count(CASE WHEN a.role='team_lead' AND a.project_id=$2 THEN 1 END)
 FROM agents a WHERE a.machine_id=$1 AND a.id<>$3 AND a.role IN ('builder','test_writer','reviewer','explorer','team_lead')
`+working, machineID, projectID, resuming).Scan(&active, &local, &leads, &localLeads)
	if err != nil {
		return "", err
	}
	// A coordinator waiting for its first worker cannot hold that worker's
	// only place. Additional coordinators still consume the shared budget.
	if role != roleTeamLead && leads > 0 {
		active--
		if localLeads > 0 {
			local--
		}
	}
	now := time.Now()
	total := p.Capacity(level, "", facts.Cores, facts.MemoryBytes, now)
	share := p.Capacity(level, extras.GetResourceUsage(), facts.Cores, facts.MemoryBytes, now)
	if total == 0 || share == 0 {
		if reason := p.Delay(level, active); reason != "" {
			return reason + " Studio will retry.", nil
		}
		total, share = 1, 1
	}
	if role != "reviewer" {
		if total >= 4 {
			total--
		}
		if share >= 4 {
			share--
		}
	}
	if active >= total || local >= share {
		return importAgentsFull, nil
	}
	return "", nil
}

// ReviewerRoom checks the shared machine budget before a queued import
// repeats its delivery checks. The actual start still applies every limit.
func (s *Service) ReviewerRoom(ctx context.Context, tx *store.Tx, project, machine string) (bool, error) {
	if err := s.checkMachineCapacity(ctx, tx, machine); err != nil {
		if errors.Is(err, errChatCapacity) {
			return false, nil
		}
		return false, err
	}
	reason, err := workerBudget(ctx, tx, project, machine, "reviewer", "")
	return reason == "", err
}
