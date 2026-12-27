package architecture

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// hold says which rows a change of a job locks before the job itself.
type hold int

const (
	// holdJob locks the job only.
	holdJob hold = iota
	// holdRepository also locks the repository, for a change that touches more than the job's row.
	holdRepository
	// holdAgent also locks the machines of the Architecture agents, for a change that starts, tells or
	// stops one.
	holdAgent
)

// machineTries is how often a write runs when the machines that it needs change while it waits.
const machineTries = 5

// errMachinesMoved ends a write that would need a further machine after it holds the repository.
var errMachinesMoved = store.NewDomainError("The Architecture agent moved to another machine meanwhile.")

// lockMachine locks a machine. A machine that is gone needs no lock.
func lockMachine(ctx context.Context, tx *store.Tx, machine string) error {
	var id string
	err := tx.QueryRow(ctx, "SELECT id FROM machines WHERE id=$1 FOR NO KEY UPDATE", machine).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

// lockMachinesAndRepo locks the needed machines in one order, and the repository after them. A report of
// an agent holds its machine while it takes the repository, so a write that takes the repository first
// and reaches the agent later could wait in a circle. The machines are read again under the lock of the
// repository, which orders everything that moves an agent.
func lockMachinesAndRepo(ctx context.Context, tx *store.Tx, repositoryID string, needed func() ([]string, error)) (repoRow, error) {
	held, err := needed()
	if err != nil {
		return repoRow{}, err
	}
	slices.Sort(held)
	held = slices.Compact(held)
	for _, machine := range held {
		if err := lockMachine(ctx, tx, machine); err != nil {
			return repoRow{}, err
		}
	}
	repo, err := lockRepo(ctx, tx, repositoryID)
	if err != nil {
		return repoRow{}, err
	}
	now, err := needed()
	if err != nil {
		return repoRow{}, err
	}
	for _, machine := range now {
		if !slices.Contains(held, machine) {
			return repoRow{}, errMachinesMoved
		}
	}
	return repo, nil
}

// lockForAgent locks a repository for a write that starts, tells or stops its Architecture agent. The
// further machines are those of a new agent.
func (s *Service) lockForAgent(ctx context.Context, tx *store.Tx, repositoryID string, further ...string) (repoRow, error) {
	return lockMachinesAndRepo(ctx, tx, repositoryID, func() ([]string, error) {
		needed := slices.Clone(further)
		if chats := s.chats(); chats != nil {
			repo, err := readRepo(ctx, tx, repositoryID)
			if err != nil {
				return nil, err
			}
			living, err := chats.Machines(ctx, tx, repositoryID, repo.chatID)
			if err != nil {
				return nil, err
			}
			needed = append(needed, living...)
		}
		return needed, nil
	})
}

// untilMachinesStay runs a write again when it found that it needs a further machine.
func untilMachinesStay(write func() error) error {
	var err error
	for range machineTries {
		if err = write(); !errors.Is(err, errMachinesMoved) {
			return err
		}
	}
	return err
}
