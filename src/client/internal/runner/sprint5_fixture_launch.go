package runner

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// ScriptedLaunch returns the launch of the scripted agent for Options.Launch in tests. A start
// runs adapter with the scenario scripts/<start-id>.json, and the guard checks the adapter
// against digest before it executes.
//
// A regular file scripts/claude or scripts/codex is a copy of the scripted agent with the same
// digest. The first becomes the companion of Claude Code and the second the verified Codex program,
// so that a description, a start's account check and a Codex relay read the account (usage.go).
func ScriptedLaunch(adapter string, digest [32]byte, scripts string) func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) {
	return func(_ context.Context, start string, request *linkv1.StartAgent) (adapterLaunch, error) {
		if !filepath.IsAbs(scripts) {
			return adapterLaunch{}, errGuardAdapter
		}
		harness := ""
		if request != nil {
			if harnessProfileOf(request.GetHarness()) == nil {
				return adapterLaunch{}, errGuardAdapter
			}
			harness = profileHarness(request.GetHarness())
		}
		if start == "" {
			// A description and the app-server of a sign-in have no start of their own. Their
			// request names only the harness, so that the launch is the harness's own.
			start = "describe"
		}
		launch := adapterLaunch{
			Program: adapter, Args: []string{filepath.Join(scripts, start+".json")},
			Version: "scripted", Members: map[string][32]byte{adapter: digest}, Harness: harness,
		}
		if request.GetGlobalChat() || start == "describe" && filepath.Dir(scripts) == filepath.Dir(adapter) {
			// Global isolation excludes the test user's folders. Make only this
			// scripted start's instructions a checked, read-only runtime file.
			body, err := os.ReadFile(launch.Args[0])
			if err != nil {
				return adapterLaunch{}, errGuardAdapter
			}
			launch.Members[launch.Args[0]] = sha256.Sum256(body)
		}
		if harness == antigravityHarness {
			launch.AntigravityAuth = antigravityGoogleFiles | antigravityGoogleTerminal | antigravityGeminiKey | antigravityEnterpriseADC
		}
		for _, name := range []string{adapterCompanionName, codexHarness} {
			path := filepath.Join(scripts, name)
			if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
				continue
			}
			launch.Members[path] = digest
			if name == codexHarness {
				launch.CodexOverride = path
			}
		}
		return launch, nil
	}
}

// Describe probes the adapter with the same supervision and screening as a lead.
// It registers the probe as runner work so shutdown joins its group cleanup.
func (r *Runner) Describe(ctx context.Context, id string, request *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error) {
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return nil, errRunnerStopping
	}
	r.workers.Add(1)
	r.mu.Unlock()
	defer r.workers.Done()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	detach := context.AfterFunc(r.ctx, cancel)
	defer detach()
	if !nativeAgentExecution {
		// Refuse before resolving an adapter or fetching credentials from the server.
		return &linkv1.HarnessDescribed{CommandId: id, Harness: request.GetHarness(),
			Result: &linkv1.HarnessDescribed_Failure{Failure: linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER}}, nil
	}
	if request.GetRegistryId() != "" {
		return r.describeRegistry(ctx, id, request)
	}
	if !knownHarness(request.GetHarness()) {
		return nil, errRunnerCommand
	}
	d := describer{
		harness:  request.GetHarness(),
		stateDir: r.opts.StateDir, helper: r.opts.HelperExecutable, env: r.opts.Env,
		filter: r.opts.Filter, start: r.opts.StartGuard, startupLimit: r.opts.GuardStartupLimit,
		signIns: r.opts.SignIns, signInStore: r.opts.SignInStore,
	}
	switch {
	case r.opts.Launch != nil:
		d.resolve = func(ctx context.Context, _ bool) (adapterLaunch, error) {
			return r.opts.Launch(ctx, "", &linkv1.StartAgent{Harness: d.harness})
		}
	case r.resolver(d.harness) != nil:
		// The description is the only path that installs the pinned adapter.
		d.resolve = r.resolver(d.harness)
	}
	return d.Describe(ctx, id, request)
}

// RecoverDescriptions proves the exit of any orphaned description groups before a dial
// or before releasing the state folder. These probes have no start receipt or slot.
func (r *Runner) RecoverDescriptions(ctx context.Context) error {
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return errGuardJournal
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "describe-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		path := filepath.Join(r.dir, name)
		cleanup, cancel := context.WithTimeout(ctx, acpCleanupLimit)
		err := recoverGuard(cleanup, path, nil)
		cancel()
		if err != nil {
			return errGuardUnproved
		}
		startID := strings.TrimSuffix(name, ".json")
		if err := sandbox.RemoveTempFolder(r.opts.StateDir, startID); err != nil {
			return errGuardJournal
		}
		if err := os.Remove(path); err != nil {
			return errGuardJournal
		}
		if err := os.Remove(path + ".lease"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errGuardJournal
		}
		if err := os.RemoveAll(filepath.Join(r.opts.StateDir, startID)); err != nil {
			return errGuardJournal
		}
	}
	return nil
}
