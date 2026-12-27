package sandbox

import (
	"context"
	"slices"
)

func wrapJob(ctx context.Context, program, state string, writable, tools []string, socket string, loopback bool, argv []string) (Command, error) {
	plan, err := jobPlan(ctx, state, writable, tools, socket)
	if err != nil {
		return Command{}, err
	}
	cmd, err := BubblewrapCommand(program, plan, argv)
	if err == nil && loopback {
		// Bubblewrap brings up loopback in the same sandbox as the mounts.
		cmd.Args = slices.Insert(cmd.Args, 1, "--unshare-net")
	}
	return cmd, err
}

func jobPlan(ctx context.Context, state string, writable, tools []string, socket string) (*Plan, error) {
	plan := &Plan{Dir: "/"}
	for _, path := range systemPaths {
		plan.addHostPath(path)
	}
	plan.Rows = append(plan.Rows,
		Row{Kind: RowProc, Target: "/proc"},
		Row{Kind: RowDev, Target: "/dev"},
		Row{Kind: RowTmpfs, Target: "/tmp"},
		Row{Kind: RowSymlink, Source: "/tmp", Target: "/var/tmp"},
		Row{Kind: RowTmpfs, Target: state},
	)
	firstMount := len(plan.Rows)
	for _, path := range tools {
		plan.bind(path, path, false)
	}
	if socket != "" {
		plan.bind(socket, socket, false)
	}
	for _, path := range writable {
		plan.bind(path, path, true)
	}
	if err := plan.protectEnvironment(ctx, state, plan.Rows[firstMount:]); err != nil {
		return nil, err
	}
	plan.Rows = append(plan.Rows, Row{Kind: RowRemountRO, Target: state})
	return plan, nil
}
