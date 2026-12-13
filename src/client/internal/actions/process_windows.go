package actions

import (
	"os"
	"os/exec"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/winjob"
)

type actionTree = *winjob.Job

func (c *run) startRunner(cmd *exec.Cmd) error {
	tree, err := winjob.Start(cmd)
	c.tree = tree
	return err
}

func (c *run) waitRunner(cmd *exec.Cmd, reader *os.File) error {
	// A background step may hold the pipe. Close the job as soon as act exits,
	// allowing the reader to drain the last bytes without waiting on that step.
	result := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		_ = c.tree.Close()
		result <- err
	}()
	c.read(reader)
	_ = reader.Close()
	return <-result
}

func (r *Runner) actionTree(id string) actionTree {
	r.mu.Lock()
	current := r.current
	r.mu.Unlock()
	if current == nil || current.id != id {
		return nil
	}
	current.mu.Lock()
	defer current.mu.Unlock()
	return current.tree
}

func (r *Runner) runProcesses(id string) []int {
	if tree := r.actionTree(id); tree != nil {
		ids, _ := tree.ProcessIDs()
		return ids
	}
	return nil
}

// Jobs end on owner exit. A recovered record can never authorize killing
// another process by its recycled ID.
func (r *Runner) reap(id string, runner int, withRunner bool) {
	tree := r.actionTree(id)
	if tree == nil {
		return
	}
	if withRunner || runner == 0 {
		_ = tree.Kill()
		return
	}
	if err := tree.KillChildren(runner); err != nil {
		_ = tree.Kill()
	}
}
