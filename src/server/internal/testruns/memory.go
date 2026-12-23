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

func workerFootprint(suite Suite, measured uint64) uint64 {
	if suite.Kind == "playwright" || suite.Kind == "command" {
		return max(measured, 512<<20)
	}
	if measured == 0 {
		return 256 << 20
	}
	return measured
}

// unmeasuredWorkers sizes the first run of a browser or command suite by its
// free memory, as if each worker needed two gibibytes.
func (r runner) unmeasuredWorkers(used uint32) uint32 {
	free := r.MemoryBytes / 100 * uint64(100-min(used, 100))
	return uint32(min(uint64(r.Processors), free/(2<<30)))
}

// Never exceed the machine's configured slots. Keep headroom for other
// processes and pad measured peaks for workload variation. A cold runner
// can still take work when no memory facts have arrived.
func (r runner) parallelism(suite Suite, used *uint32, cost uint64) uint32 {
	slots := r.Slots
	nested := suite.Kind == "playwright" || suite.Kind == "command"
	if nested {
		// Playwright runs one worker per file. A command may launch a pool
		// of its own, and a suite without history has no measured cost, so
		// both get a smaller share. Without live load, stay at two.
		switch {
		case used == nil || r.MemoryBytes == 0:
			slots = min(slots, 2)
		case cost == 0:
			slots = min(slots, max(2, min(r.Processors/4, r.unmeasuredWorkers(*used))))
		case suite.Kind == "command":
			slots = min(slots, max(2, r.Processors/4))
		default:
			slots = min(slots, max(2, r.Processors/2))
		}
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
	cost = workerFootprint(suite, cost)
	// A single worker must fit after reserving headroom. Add the variation
	// margin when sizing a pool, so one large job can still run on its own.
	if available < cost {
		return 0
	}
	return uint32(min(uint64(slots), max(1, available/(cost+cost/4))))
}
