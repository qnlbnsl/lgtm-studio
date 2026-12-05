package teams

import (
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
)

// The bounds of the open requests in a reply, review finding 3 of issue 1904.
const (
	// workerRequestsEach is the most open requests that a reply lists for one worker.
	workerRequestsEach = 16
	// workerReplyBudget bounds a reply that lists workers with their requests, below the Link's
	// bound of 65,536 bytes for one reply, with room for the reply's own frame.
	workerReplyBudget = 60000
	// workerWaitFrame is the most bytes that one listed request adds around its own encoding: its
	// tag and length, and the growth of its worker's length.
	workerWaitFrame = 6
)

// workerRequests are a worker's open requests for read_worker, oldest first, from the position
// from, at most workerRequestsEach, with the number after them, which a read from the next
// position returns. Review round 2 of issue 1904.
func workerRequests(open []agents.RequestWait, from uint32) ([]*linkv1.WorkerWait, uint32) {
	start := min(int(from), len(open))
	end := min(len(open), start+workerRequestsEach)
	requests := make([]*linkv1.WorkerWait, 0, end-start)
	for i := start; i < end; i++ {
		requests = append(requests, workerWait(&open[i]))
	}
	return requests, uint32(len(open) - end)
}

// workerList is the reply of list_workers.
func workerList(workers []agents.Worker) *linkv1.ListWorkersResult {
	result := &linkv1.ListWorkersResult{Workers: make([]*linkv1.WorkerSummary, 0, len(workers))}
	for _, worker := range workers {
		result.Workers = append(result.Workers, workerSummary(worker))
	}
	fitWorkerRequests(proto.Size(result), result.Workers, workers)
	return result
}

// fitWorkerRequests adds the open requests of the workers to their summaries, the oldest request of
// each worker before the second of any, so that every waiting worker names what it waits for first.
// It stops at workerRequestsEach for one worker and when the reply, whose size without requests is
// base, would pass workerReplyBudget. Each summary counts the requests that it leaves out.
func fitWorkerRequests(base int, summaries []*linkv1.WorkerSummary, workers []agents.Worker) {
	size := base
	for round := range workerRequestsEach {
		for i := range workers {
			open := workers[i].Requests
			if round >= len(open) {
				continue
			}
			wait := workerWait(&open[round])
			added := proto.Size(wait) + workerWaitFrame
			if size+added > workerReplyBudget {
				return
			}
			size += added
			summaries[i].Requests = append(summaries[i].Requests, wait)
			summaries[i].RequestsLeftOut--
		}
	}
}
