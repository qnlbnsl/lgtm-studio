package testruns

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

// Pool the last sixteen completed parts across compatible runners. Replacing
// the definition starts a new history. Never train on a canceled or empty job.
const memoryEstimate = `(
 SELECT coalesce(cast(avg(cost) as bigint),0) FROM (
 SELECT coalesce(sample.peak_memory_bytes / nullif(sample.peak_workers,0), sample.command_peak_bytes) AS cost
 FROM test_runs history JOIN test_jobs sample ON sample.run_id=history.id
 WHERE history.repository_id=r.repository_id AND history.definition_sha256=r.definition_sha256
   AND sample.suite_key=j.suite_key AND sample.os=j.os AND sample.kind='part'
   AND sample.state='finished' AND sample.peak_workers>0
   AND (sample.peak_memory_bytes>0 OR sample.command_peak_bytes>0)
 ORDER BY sample.ended_at DESC, sample.id LIMIT 16
 ) recent)`

func workerBytes(ctx context.Context, q machines.Querier, jobID string) (uint64, error) {
	var estimate int64
	err := q.QueryRow(ctx, `SELECT `+memoryEstimate+` FROM test_jobs j JOIN test_runs r ON r.id=j.run_id WHERE j.id=$1`, jobID).Scan(&estimate)
	return uint64(estimate), err
}

// Never exceed the machine's configured slots. Keep headroom for other
// processes and pad measured peaks for workload variation. A cold runner
// can still take work when no memory facts have arrived.
func (r runner) parallelism(suite Suite, used *uint32, cost uint64) uint32 {
	slots := r.Slots
	nested := suite.Kind == "playwright" || suite.Kind == "command"
	if nested {
		// A command may launch a pool of its own. Playwright runs one
		// worker per file. Only expand it with both history and live load.
		if suite.Kind == "command" || cost == 0 || used == nil || r.MemoryBytes == 0 {
			slots = min(slots, 2)
		} else {
			slots = min(slots, max(2, r.Processors/2))
		}
		cost = max(cost, 512<<20)
	}
	if r.MemoryBytes == 0 {
		return slots
	}
	available := r.MemoryBytes / 5 * 4
	if used != nil {
		available = r.MemoryBytes / 100 * uint64(100-min(*used, 100))
		reserve := min(r.MemoryBytes/10, uint64(2<<30))
		if available <= reserve {
			return 0
		}
		available -= reserve
	}
	if cost == 0 {
		// Unknown jobs ramp up conservatively on small or loaded machines.
		cost = 256 << 20
	}
	// Don't send a heavy item to a loaded host just because one slot is
	// configured. On an idle machine allow an indivisible job to make progress.
	if used != nil && *used > 50 && available < cost {
		return 0
	}
	return uint32(max(1, min(uint64(slots), available/(cost+cost/4))))
}
