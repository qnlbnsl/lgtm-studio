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

// unmeasuredWorker is what a worker of a browser or command suite is taken to need without a
// measurement of its whole process tree. A command suite never has one that fits all its pools.
const unmeasuredWorker = 2 << 30

func workerFootprint(suite Suite, measured uint64) uint64 {
	switch {
	case suite.Kind == "command":
		return max(measured, unmeasuredWorker)
	case suite.Kind == "playwright" && measured == 0:
		return unmeasuredWorker
	case suite.Kind == "playwright":
		return max(measured, 512<<20)
	case measured == 0:
		return 256 << 20
	}
	return measured
}

// workerLimit is the most workers that the processors and the slots of the machine allow. A
// command may launch a pool of its own, and a browser suite without history has no measured
// cost, so both get a smaller share. Without a current load, a pool stays at two.
func (r runner) workerLimit(suite Suite, used *uint32, cost uint64) uint32 {
	var share uint32
	switch {
	case suite.Kind == "command", suite.Kind == "playwright" && cost == 0:
		share = r.Processors / 4
	case suite.Kind == "playwright":
		share = r.Processors / 2
	default:
		return r.Slots
	}
	if used == nil || r.MemoryBytes == 0 {
		share = min(share, 2)
	}
	return min(r.Slots, max(1, share))
}

// parallelism is how many workers of a suite the machine can take now, and zero when the next
// worker must wait for memory. It keeps headroom for other processes and pads the cost of a
// worker for its variation. A cold runner can still take work before its memory facts arrive.
func (r runner) parallelism(suite Suite, used *uint32, cost uint64) uint32 {
	limit := r.workerLimit(suite, used, cost)
	if r.MemoryBytes == 0 {
		return limit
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
	// One worker must fit without the padding, so a single large job can still run on its own.
	if available < cost {
		return 0
	}
	return uint32(min(uint64(limit), max(1, available/(cost+cost/4))))
}
