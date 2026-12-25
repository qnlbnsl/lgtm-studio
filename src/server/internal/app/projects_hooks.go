package app

import (
	"context"
	"errors"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agentfiles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// registerProjectHooks installs the Projects block after the Agents block: the typed reports of the
// folder and repository commands, their settlements, the second inventory hook and removal. The
// clone, the merge and the branch log are the repository commands of stage 1, part 5.
func registerProjectHooks(state *link.State, service *projects.Service) error {
	return state.RegisterPart(link.PartHooks{
		ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportFolderSeen: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyFolderSeen(ctx, tx, machineID, event.GetFolderSeen())
			},
			link.ReportRepositoryMade: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyRepositoryMade(ctx, tx, machineID, event.GetRepositoryMade())
			},
			link.ReportRepositoryCloned: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyRepositoryCloned(ctx, tx, machineID, event.GetRepositoryCloned())
			},
			link.ReportBranchMerged: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyBranchMerged(ctx, tx, machineID, event.GetBranchMerged())
			},
			link.ReportBranchLogSeen: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyBranchLogSeen(ctx, tx, machineID, event.GetBranchLogSeen())
			},
			// The folder scan and the folder tree of the guided first run of 2026-12-07.
			link.ReportFolderScanned: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyFolderScanned(ctx, tx, machineID, event.GetFolderScanned())
			},
			link.ReportChildrenListed: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyChildrenListed(ctx, tx, machineID, event.GetChildrenListed())
			},
		},
		CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{
			link.CommandLookAtFolder:    service.SettleRepositoryCommand,
			link.CommandMakeRepository:  service.SettleRepositoryCommand,
			link.CommandCloneRepository: service.SettleCloneCommand,
			link.CommandMergeBranch:     service.SettleRepositoryCommand,
			link.CommandReadBranchLog:   service.SettleRepositoryCommand,
			link.CommandScanFolder:      service.SettleFolderScan,
			link.CommandListChildren:    service.SettleFolderScan,
		},
		MachineRemoved:     service.RemoveMachine,
		AgentStartsApplied: service.AgentStartsApplied,
		InventoryRole:      link.InventoryProjects,
	})
}

// projectText stores the text that a new project copies from its workspace as the first text of
// the project's level of agent files.
func projectText(files *agentfiles.Service) projects.ProjectText {
	return func(ctx context.Context, tx *store.Tx, projectID, text string) error {
		err := files.BeginProjectText(ctx, tx, projectID, text)
		if errors.Is(err, agentfiles.ErrTooLarge) {
			return projects.ErrProjectFilesTooLarge
		}
		return err
	}
}
