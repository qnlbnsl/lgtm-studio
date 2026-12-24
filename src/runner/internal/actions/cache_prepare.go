package actions

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// prefillActionCache gives act a private Git clone at each known action path. Its new cache still
// fetches on a hit, so the runner uses --action-offline-mode with the clone cache.
func (c *run) prefillActionCache(workflow *Workflow, dest string) bool {
	r := c.runner
	// Tests that override act's repository cache supply their own inputs.
	if len(r.opts.ExtraArgs) != 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
	defer cancel()
	c.mu.Lock()
	if c.cancelled {
		c.mu.Unlock()
		return false
	}
	c.cmdCancel = cancel
	c.mu.Unlock()

	jobs := mapValue(workflow.root.Content[0], "jobs")
	var pending []string
	seen := make(map[string]bool)
	enqueue := func(uses []string) {
		for _, use := range uses {
			if len(pending) == MaxJobs*MaxSteps {
				return
			}
			if !seen[use] {
				seen[use] = true
				pending = append(pending, use)
			}
		}
	}
	for i := 1; i < len(jobs.Content); i += 2 {
		enqueue(actionUses(mapValue(jobs.Content[i], "steps")))
	}

	fetch := r.fetchAction
	// Studio events may reuse cached actions, but never contact GitHub.
	if c.request.GetEventName() == "repository_dispatch" {
		fetch = func(context.Context, string, actionRef) error { return os.ErrNotExist }
	}
	cache := actionCache{root: filepath.Join(r.opts.StateDir, actionCacheFolder), limit: actionCacheLimit}
	aliases := make(map[string]bool)
	for i := 0; i < len(pending) && ctx.Err() == nil; i++ {
		uses := pending[i]
		if subpath, ok := strings.CutPrefix(uses, "./"); ok && filepath.IsLocal(subpath) {
			enqueue(compositeUses(c.worktree, subpath))
			continue
		}
		ref, subpath, ok := parseActionRef(uses)
		if !ok {
			continue
		}
		alias := strings.ReplaceAll(uses, "/", "-")
		path := filepath.Join(dest, alias)
		if _, exists := aliases[alias]; exists {
			// The runner flattens slashes in its filenames. Let it handle colliding names.
			_ = os.RemoveAll(path)
			aliases[alias] = false
			continue
		}
		aliases[alias] = false
		if err := cache.copy(ctx, ref, c.scratch, path, fetch); err != nil {
			r.logger.Debug("action_cache_prefill_failed", "action", uses, "message", err.Error())
		}
		if !fileExists(path) {
			continue
		}
		aliases[alias] = true
		enqueue(compositeUses(path, subpath))
	}
	for _, prefilled := range aliases {
		if prefilled {
			return true
		}
	}
	return false
}

func actionUses(steps *yaml.Node) []string {
	if steps == nil || steps.Kind != yaml.SequenceNode {
		return nil
	}
	var uses []string
	for _, step := range steps.Content {
		if use := scalarValue(mapValue(step, "uses")); use != "" {
			action := strings.TrimSpace(use)
			if action == "" {
				continue
			}
			if name, _, _ := strings.Cut(action, "@"); name == checkoutAction {
				with := mapValue(step, "with")
				if scalarValue(mapValue(with, "repository")) == "" {
					// The prepared workflow already replaced its own checkout.
					continue
				}
			}
			uses = append(uses, action)
		}
	}
	return uses
}

func compositeUses(tree, subpath string) []string {
	root, err := os.OpenRoot(tree)
	if err != nil {
		return nil
	}
	defer root.Close()
	for _, name := range []string{"action.yml", "action.yaml"} {
		data, err := readRegular(root, filepath.Join(subpath, name))
		if err != nil {
			continue
		}
		var doc yaml.Node
		if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) != 1 {
			return nil
		}
		runs := mapValue(doc.Content[0], "runs")
		if scalarValue(mapValue(runs, "using")) != "composite" {
			return nil
		}
		return actionUses(mapValue(runs, "steps"))
	}
	return nil
}

// fetchAction fills the cache anonymously. An action that requires a credential goes through act
// with the run's token and stays private to that run.
func (r *Runner) fetchAction(ctx context.Context, dir string, ref actionRef) error {
	version := ref.version
	refspec := version
	if len(version) != 40 || !ValidCommit(version) {
		tag := "refs/tags/" + version
		refspec = tag + ":" + tag
	}
	url := ref.url()
	for _, args := range [][]string{
		{"init", "--quiet", "--template=", "--object-format=sha1"},
		{"remote", "add", "origin", url},
		{"fetch", "--quiet", "--depth=1", "--no-tags", "--", url, refspec},
		{"checkout", "--quiet", "--detach", "FETCH_HEAD"},
	} {
		full := append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "protocol.allow=never", "-c", "protocol.https.allow=always"}, args...)
		cmd := exec.CommandContext(ctx, r.git(), full...)
		cmd.Dir = dir
		for _, env := range os.Environ() {
			if !gitVariable(env) {
				cmd.Env = append(cmd.Env, env)
			}
		}
		cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0")
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("Git %s: %w", args[0], err)
		}
	}
	return nil
}
