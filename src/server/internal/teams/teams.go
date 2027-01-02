// Package teams is the Teams part of the server. It owns LGTM Studio's tools for an agent, the
// notices that tell a lead about its workers, and the role instructions of every start.
//
// The tools reach the server through the call CallTool beside the link's stream. The Link part
// checks the token, the machine, the agent, the start and the run, and holds the machine's lock in
// the write that calls this part. The Agents part keeps the records of workers.
package teams

import (
	"context"
	"embed"
	"io/fs"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// Migrations provides the embedded schema of the Teams part to the store.
func Migrations() store.Migrations {
	files, err := fs.Sub(embeddedMigrations, "migrations")
	if err != nil {
		panic(err)
	}
	return store.Migrations{Part: "teams", Files: files}
}

// Workers is what the tools need from the Agents part. Every method runs in the caller's write,
// which holds the machine's lock. A rule that the agent broke returns an *agents.WorkerRefusal.
type Workers interface {
	CheckCaller(ctx context.Context, tx *store.Tx, machineID, agentID string) error
	StartWorker(ctx context.Context, tx *store.Tx, machineID string, request agents.WorkerStart) (agents.StartedWorker, error)
	DeliverAssignment(ctx context.Context, tx *store.Tx, machineID, leadID, workerID, taskID, text string) (agents.DeliveredMessage, error)
	ReadWorker(ctx context.Context, tx *store.Tx, leadID, workerID string) (agents.Worker, error)
	LastAnswer(ctx context.Context, tx *store.Tx, workerID string, limit int) (string, bool, error)
	// StopWorker reports whether the worker files its closing report before it stops.
	StopWorker(ctx context.Context, tx *store.Tx, machineID, leadID, workerID string) (closing bool, err error)
	ListWorkers(ctx context.Context, tx *store.Tx, leadID string) ([]agents.Worker, error)
	// PauseTeams pauses or resumes one team or every team of the lead, and returns their names.
	PauseTeams(ctx context.Context, tx *store.Tx, leadID, workerID string, resume bool) ([]string, error)
}

// Part is the Teams part.
type Part struct {
	ContinueImportRepairs func(context.Context, *store.Tx, string, string) error
	WorkerStatus          func(context.Context, string, machinecalls.Request) (machinecalls.Result, error)
	// SubmitReport saves a report of the calling agent. It returns the sentence of a refusal.
	SubmitReport func(context.Context, *store.Tx, *linkv1.CallToolRequest) (string, error)
	// ReportRefused keeps the refusal of a report with the open request of the agent's closing report.
	ReportRefused func(ctx context.Context, tx *store.Tx, requestID string) error
	// AwaitPlace makes a lead that was refused a place on a machine wait for the next one, or tells it
	// at once that the place is free by now. GotPlace ends that wait.
	AwaitPlace func(ctx context.Context, tx *store.Tx, refusal *agents.WorkerRefusal, leadID string) error
	GotPlace   func(ctx context.Context, tx *store.Tx, leadID, workerID string) error
	// ChangedBoard records that the agent changed the board, and Assigned that a worker got a new
	// assignment, which is a task of the board or empty.
	ChangedBoard func(ctx context.Context, tx *store.Tx, agentID string) error
	Assigned     func(ctx context.Context, tx *store.Tx, workerID, taskID string) error
	// Stopping says whether a stop of this start of an agent was requested.
	Stopping func(ctx context.Context, tx *store.Tx, machineID, agentID, startID string) (bool, error)
	// CloseImportReport settles the lesson of an import that ends. It returns the sentence of a refusal.
	CloseImportReport func(ctx context.Context, tx *store.Tx, req *linkv1.CallToolRequest) (string, error)
	workers           Workers
	workflows         *workflow.Service
	firstStart        FirstStartFunc
}

// New makes the Teams part over the Agents part.
func New(service *agents.Service) *Part {
	return NewWithWorkers(agentWorkers{service})
}

// NewWithWorkers makes the Teams part over any record of workers. Tests use it.
func NewWithWorkers(workers Workers) *Part {
	return &Part{workers: workers}
}

// Register installs the part's answers to the two calls beside the stream: CallTool, and
// GetStartInstructions, which the role instructions answer.
func (p *Part) Register(state *link.State) error {
	return state.RegisterPart(link.PartHooks{
		CallTool:             p.CallTool,
		GetStartInstructions: roles.GetStartInstructions,
	})
}

// agentWorkers adapts the Agents part to Workers.
type agentWorkers struct{ service *agents.Service }

func (a agentWorkers) CheckCaller(ctx context.Context, tx *store.Tx, machineID, agentID string) error {
	return agents.CheckToolCaller(ctx, tx, machineID, agentID)
}

func (a agentWorkers) StartWorker(ctx context.Context, tx *store.Tx, machineID string, request agents.WorkerStart) (agents.StartedWorker, error) {
	return a.service.StartWorker(ctx, tx, machineID, request)
}

func (a agentWorkers) DeliverAssignment(ctx context.Context, tx *store.Tx, machineID, leadID, workerID, taskID, text string) (agents.DeliveredMessage, error) {
	return a.service.DeliverAssignment(ctx, tx, machineID, leadID, workerID, taskID, text)
}

func (a agentWorkers) ReadWorker(ctx context.Context, tx *store.Tx, leadID, workerID string) (agents.Worker, error) {
	return a.service.ReadWorker(ctx, tx, leadID, workerID)
}

func (a agentWorkers) LastAnswer(ctx context.Context, tx *store.Tx, workerID string, limit int) (string, bool, error) {
	return agents.LastAnswer(ctx, tx, workerID, limit)
}

func (a agentWorkers) StopWorker(ctx context.Context, tx *store.Tx, machineID, leadID, workerID string) (bool, error) {
	return a.service.CloseWorker(ctx, tx, machineID, leadID, workerID)
}

func (a agentWorkers) ListWorkers(ctx context.Context, tx *store.Tx, leadID string) ([]agents.Worker, error) {
	return a.service.ListWorkers(ctx, tx, leadID)
}

func (a agentWorkers) PauseTeams(ctx context.Context, tx *store.Tx, leadID, workerID string, resume bool) ([]string, error) {
	return a.service.PauseTeams(ctx, tx, leadID, workerID, resume)
}
