package machines

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type targets struct{ cpu, memory, disk uint32 }

var levels = map[string]targets{
	"low":      {40, 55, 5},
	"balanced": {65, 72, 10},
	"high":     {80, 82, 20},
	"maximum":  {90, 90, 30},
}

func target(level string) targets {
	if t, ok := levels[level]; ok {
		return t
	}
	return levels["balanced"]
}

func AllowsResourceUsage(machine, project string) bool {
	t, ok := levels[project]
	return project == "" || ok && t.cpu <= target(machine).cpu
}

// Pressure describes one machine. The window grows from work actually in
// progress, so an idle machine cannot accumulate a burst of starts.
type Pressure struct {
	CPU, Memory, Disk             *uint32
	At                            *time.Time
	Reserved, WorkerCores, Window uint32
}

func (p Pressure) busy(t targets) bool {
	return p.CPU != nil && *p.CPU >= t.cpu || p.Memory != nil && *p.Memory >= t.memory || p.Disk != nil && *p.Disk >= t.disk
}

func (p Pressure) Next(machine string, active uint32) uint32 {
	if p.busy(target(machine)) {
		return max(2, min(p.Window, active)*3/4)
	}
	if p.CPU == nil || p.Memory == nil {
		return 2
	}
	return min(active, p.Window, 8190) + 2
}

// Capacity is a ceiling for new starts. Work already running always drains
// normally. On machines without I/O pressure readings we use CPU and RAM.
func (p Pressure) Capacity(machine, project string, cores uint32, memory uint64, now time.Time) uint32 {
	t := target(machine)
	if project != "" && AllowsResourceUsage(machine, project) {
		t = target(project)
	}
	n := max(1, p.Window)
	// The quota may be smaller than the worker CPU set. In that case
	// subtracting the service core from the quota again would count it twice.
	if p.WorkerCores > 0 {
		n = min(n, max(1, p.WorkerCores*t.cpu/100))
	} else if cores > 0 {
		n = min(n, max(1, (cores-min(p.Reserved, cores))*t.cpu/100))
	}
	if memory > 0 {
		n = min(n, uint32(max(1, (memory>>20)*uint64(t.memory)/(100*1024))))
	}
	// Expiry alone is no evidence of recovery from a hard stop. A fresh
	// heartbeat can release it. Missing readings still have a small window.
	if p.busy(target("maximum")) {
		return 0
	}
	if p.At == nil || now.Sub(*p.At) > maxLoadAge || p.At.After(now.Add(maxLoadAge)) {
		return min(n, 2)
	}
	if p.busy(target(machine)) {
		return 0
	}
	if p.CPU == nil || p.Memory == nil {
		return min(n, 2)
	}
	return n
}

// Delay names the limiting resource. An otherwise idle pool gets one
// worker under background load, but never at the hard headroom boundary.
func (p Pressure) Delay(machine string, active uint32) string {
	t := target(machine)
	if active == 0 {
		t = target("maximum")
	}
	switch {
	case p.Memory != nil && *p.Memory >= t.memory:
		return "Memory use is at the machine target."
	case p.CPU != nil && *p.CPU >= t.cpu:
		return "Processor use is at the machine target."
	case p.Disk != nil && *p.Disk >= t.disk:
		return "The machine is waiting for disk access."
	}
	return ""
}

var errResourceLevel = store.NewDomainError("Choose a resource level within the machine's budget.")

func (s *Service) SetResourceUsage(ctx context.Context, req *connect.Request[web.SetResourceUsageRequest]) (*connect.Response[web.SetResourceUsageResponse], error) {
	id, level, project := req.Msg.GetId(), req.Msg.GetLevel(), req.Msg.GetProjectId()
	write := recordRequest(req.Header(), lgtmv1connect.RunnerServiceSetResourceUsageProcedure, id, level, project)
	err := s.writeRecordChange(ctx, write, func(ctx context.Context, tx *store.Tx) error {
		m, err := s.registry.Lock(ctx, tx, id)
		if err != nil {
			return err
		}
		if m.Approval != ApprovalApproved {
			return errResourceLevel
		}
		if project != "" {
			if !AllowsResourceUsage(m.ResourceUsage, level) {
				return errResourceLevel
			}
			var raw string
			err := tx.QueryRow(ctx, `SELECT import_extras FROM projects WHERE id=$1 AND coalesce(new_agents_machine_id,machine_id)=$2 AND kind='import'
 AND import_status=1 AND NOT import_end_requested AND NOT archived AND NOT deleted AND import_extras<>'' FOR UPDATE`, project, id).Scan(&raw)
			if err == pgx.ErrNoRows {
				return errResourceLevel
			}
			if err != nil {
				return err
			}
			var e web.ImportExtras
			if err = protojson.Unmarshal([]byte(raw), &e); err != nil {
				return err
			}
			if e.ResourceUsage == level {
				return nil
			}
			e.ResourceUsage = level
			data, err := protojson.MarshalOptions{UseEnumNumbers: true}.Marshal(&e)
			if err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, "UPDATE projects SET import_extras=$2 WHERE id=$1", project, string(data)); err != nil {
				return err
			}
			return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
		}
		if _, ok := levels[level]; !ok {
			return errResourceLevel
		}
		tag, err := tx.Exec(ctx, "UPDATE machines SET resource_usage=$2 WHERE id=$1 AND resource_usage<>$2", id, level)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			if err = s.registry.Touch(ctx, tx, id); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&web.SetResourceUsageResponse{}), nil
}
