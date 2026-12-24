package workflow

import (
	"context"
	"strconv"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// ReportDuty says when an agent owes a closing report.
type ReportDuty int

const (
	// NoReport belongs to an agent whose profile lacks the tool of the report or its permission.
	NoReport ReportDuty = iota
	// ReportAssignment is a report for each step and each assignment, from its first turn on.
	ReportAssignment
	// ReportProject is a report when the project is finished.
	ReportProject
	// ReportWork is a report after work of its own.
	ReportWork
)

// Duty is an agent's duty to report. Step names one attempt of the step that the agent has, and
// StepName is the name that a person reads. Both are empty for an agent without a step.
type Duty struct {
	Report         ReportDuty
	Step, StepName string
}

// DutyOf returns when an agent owes a closing report. The profile that its assignment pinned decides
// whether it owes one, and its place in the workflow decides when. A step ends with its result, a
// workflow with phases ends for its first place with the project, and a conversation has no end that
// a workflow knows.
func DutyOf(ctx context.Context, q Querier, agentID string) (Duty, error) {
	a, err := ReadAssignment(ctx, q, agentID)
	if err != nil || a == nil || !allows(a.Profile, reportTool) {
		return Duty{}, err
	}
	switch {
	case a.RunID == "":
		return Duty{Report: ReportWork}, nil
	case a.StepID != "":
		return Duty{Report: ReportAssignment, Step: a.RunID + "/" + a.StepID + "/" + strconv.Itoa(a.Attempt),
			StepName: Step(a.run.workflow, a.StepID).GetName()}, nil
	case KindOf(a.run.workflow, a.PlaceID) != webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD:
		return Duty{Report: ReportAssignment}, nil
	case a.run.workflow.GetId() == repositoryAgent:
		return Duty{Report: ReportWork}, nil
	}
	return Duty{Report: ReportProject}, nil
}
