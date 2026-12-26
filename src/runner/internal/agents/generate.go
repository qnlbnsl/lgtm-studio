package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// SetAgentLimit applies the owner's limit of agents from the machine's standing (stage 2, part 9,
// "The agent limit of a machine"). A valid limit replaces the machine's own for new starts;
// nil or another value returns to the machine's own. An agent above a lowered limit keeps running.
func (r *Runner) SetAgentLimit(limit *uint32) {
	if limit == nil || *limit < 1 || *limit > agentcapacity.Max {
		r.agentLimit.Store(0)
		return
	}
	r.agentLimit.Store(*limit)
}

// startLimit is the number of agents that may hold a start: the owner's limit when one is set, and
// the machine's own otherwise.
func (r *Runner) startLimit() int {
	if limit := r.agentLimit.Load(); limit != 0 {
		return int(limit)
	}
	return r.opts.Limit
}

// Limits of GenerateText, from the contract and the rule "Generate writes a commit message".
const (
	generatePromptLimit = 57344
	generateReplyLimit  = 4096
	generateLimit       = 60 * time.Second
)

// The sentences of a refused generation. The first is the design's; the server maps the kind
// unsupported of GenerateText to failed_precondition.
const (
	generateUnavailable = "The model for Git messages is not available on this machine."
	generateNoText      = "The harness did not write the text."
	generateLate        = "The machine did not answer in time."
	generateInvalid     = "The call is not valid."
)

// GenerateText writes one text with a harness: it opens a session of the named harness and model in
// an empty temporary folder, at the most restrictive permission level, sends the prompt as one
// message, and returns the agent's text, screened and cut to 4 KiB. The session closes after the
// reply or after 60 seconds. A generation never installs an adapter, and nothing of it is counted
// as an agent's work.
func (r *Runner) GenerateText(ctx context.Context, request *linkv1.GenerateText) (*linkv1.GenerateTextReply, *linkv1.CallError) {
	if request.GetLaunchPolicy() != nil && (r.opts.MachineID == "" || r.opts.MachineID != request.LaunchPolicy.Placement.GetMachineId()) || validateGenerationPolicy(request) != nil || !knownHarness(request.GetHarness()) || !acpIdentifier(request.GetModelId(), 128) ||
		request.EffortId != nil && !acpIdentifier(request.GetEffortId(), 128) ||
		request.GetPrompt() == "" || len(request.GetPrompt()) > generatePromptLimit || !utf8.ValidString(request.GetPrompt()) {
		return nil, generateError(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, generateInvalid)
	}
	if !nativeAgentExecution {
		return nil, generateError(linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, generateUnavailable)
	}
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return nil, generateError(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, generateNoText)
	}
	r.workers.Add(1)
	r.mu.Unlock()
	defer r.workers.Done()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	detach := context.AfterFunc(r.ctx, cancel)
	defer detach()

	d := describer{
		harness:  request.GetHarness(),
		stateDir: r.opts.StateDir, helper: r.opts.HelperExecutable, env: r.opts.Env,
		filter: r.opts.Filter, start: r.opts.StartGuard, startupLimit: r.opts.GuardStartupLimit,
		signIns: r.opts.SignIns, signInStore: r.opts.SignInStore,
	}
	switch {
	case r.opts.Launch != nil:
		d.resolve = func(ctx context.Context, _ bool) (adapterLaunch, error) {
			return r.opts.Launch(ctx, "", nil)
		}
	case r.resolver(d.harness) != nil:
		d.resolve = r.resolver(d.harness)
	}
	if request.LaunchPolicy != nil {
		d.guardJournal = generationGuardJournal(d.stateDir, request)
	}
	text, observed, err := d.generateObserved(ctx, request)
	switch {
	case err == nil:
		return &linkv1.GenerateTextReply{Text: text, ObservedSelection: observed}, nil
	case errors.Is(err, errGuardUnproved):
		return nil, generateError(linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_OUTCOME_UNCERTAIN, "The generation cleanup remains uncertain.")
	case errors.Is(err, acpQuotaExhausted):
		return nil, generateError(linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_QUOTA_EXHAUSTED, "The provider refused this attempt because its quota is exhausted.")
	case errors.Is(err, acpAccountBlocked):
		return nil, generateError(linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_ACCOUNT_BLOCKED, "The provider blocked this attempt's account.")
	case errors.Is(err, localUnavailable), errors.Is(err, errGenerateUnavailable):
		// The model or adapter disappeared before launch. No prompt was sent.
		// Keep this distinct from a policy mismatch or an uncertain outcome.
		if request.LaunchPolicy != nil {
			return nil, generateError(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, generateUnavailable)
		}
		return nil, generateError(linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, generateUnavailable)
	case errors.Is(err, acpChoiceRefused), errors.Is(err, errGuardAdapter):
		return nil, generateError(linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, generateUnavailable)
	case errors.Is(err, context.DeadlineExceeded):
		return nil, generateError(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, generateLate)
	default:
		return nil, generateError(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, generateNoText)
	}
}

func generateError(kind linkv1.CallErrorKind, detail string) *linkv1.CallError {
	return &linkv1.CallError{Kind: kind, Detail: detail}
}

var (
	errGenerateUnavailable = errors.New("runner: the harness is not installed on this machine")
	errGenerateNoText      = errors.New("runner: the harness did not write a text")
)

// generate runs the generation on the description's session: the same guard, the same new harness
// folder and the same temporary folder, which go with the work.
func (d *describer) generate(ctx context.Context, request *linkv1.GenerateText) (string, error) {
	text, _, err := d.generateObserved(ctx, request)
	return text, err
}
func (d *describer) generateObserved(ctx context.Context, request *linkv1.GenerateText) (string, *v1.ModelObservedSelection, error) {
	if err := validateGenerationPolicy(request); err != nil {
		return "", nil, err
	}
	var observed *v1.ModelObservedSelection
	if d.resolve == nil {
		return "", nil, errGenerateUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, generateLimit)
	defer cancel()
	// Only a description installs the pinned adapter.
	launch, err := d.resolve(ctx, false)
	if err != nil {
		if errors.Is(err, errGuardAdapter) || errors.Is(err, os.ErrNotExist) {
			return "", nil, errGenerateUnavailable
		}
		return "", nil, err
	}
	if d.harness == openCodeHarness {
		launch.LocalContext = request.GetLaunchPolicy().GetContextWindow()
		credential, err := fetchLocalCredential(ctx, d.stateDir, d.signIns)
		if err != nil {
			return "", nil, err
		}
		path, closeRelay, err := prepareOpenCode(ctx, d.stateDir, d.stateDir, request.GetModelId(), &launch.LocalContext, credential, nil)
		if err != nil {
			return "", nil, err
		}
		defer closeRelay()
		launch.LocalModel = request.GetModelId()
		launch.LocalSocket = path
	}
	if signInHarness(d.harness) && request.SignInId != nil {
		signIn, err := fetchHarnessSignIn(ctx, d.signIns, d.stateDir, d.harness, request.GetSignInId())
		if err != nil {
			return "", nil, err
		}
		launch.SignIn = signIn
	}
	if err := validatePolicyCredentials(generationStart(request), launch.SignIn); err != nil {
		return "", nil, err
	}
	var text generatedText
	err = d.guarded(ctx, launch, generateLimit, func(ctx context.Context, process *guardProcess, dir *os.File) error {
		session, err := openHarnessSession(ctx, process, dir, d.harness, "")
		if err != nil {
			return err
		}
		session.filter = d.filter
		session.builtins = adapterBuiltinsForVersion(launch.Version)
		choices, err := session.configure(ctx, generationStart(request))
		if err != nil {
			return err
		}
		observed, err = observeModelPolicy(generationStart(request), choices)
		if err != nil {
			return err
		}
		if err := session.setModelPolicy(generationStart(request)); err != nil {
			return err
		}
		turn, err := session.prompt(ctx, request.GetPrompt(), OutputOptions{
			AgentID: "generate", StartID: "generate", RunID: "generate", Turn: 1,
			Filter: d.filter, TryEmit: text.add,
		})
		if err != nil {
			return err
		}
		select {
		case outcome := <-turn:
			if outcome != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
				return errGenerateNoText
			}
		case <-ctx.Done():
			return ctx.Err()
		}
		observed = session.modelObservation()
		return session.checkModelPolicy()
	})
	if err != nil {
		return "", nil, err
	}
	result := strings.TrimSpace(text.String())
	if result == "" {
		return "", nil, errGenerateNoText
	}
	return result[:outputPrefix([]byte(result), generateReplyLimit)], observed, nil
}

// generatedText gathers the agent's screened text of a generation. Notes and tools are left out.
type generatedText struct {
	mu   sync.Mutex
	text strings.Builder
}

func (g *generatedText) add(_ context.Context, event *linkv1.Event) (bool, error) {
	output := event.GetThreadOutput()
	if output.GetKind() == linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT {
		if part := output.GetText(); part != nil {
			g.mu.Lock()
			if g.text.Len() <= 4*generateReplyLimit {
				g.text.WriteString(part.GetText())
			}
			g.mu.Unlock()
		}
	}
	return true, nil
}

func (g *generatedText) String() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.text.String()
}

// Generator answers the service stream's GenerateText with the runner of the current link run,
// which the link composes after the service stream exists. Before the first runner it answers
// nothing, which the service stream reports as unsupported.
type Generator struct{ current atomic.Pointer[Runner] }

// Keep makes r the runner that answers. A nil runner keeps the previous one.
func (g *Generator) Keep(r *Runner) {
	if r != nil {
		g.current.Store(r)
	}
}

// GenerateText runs the call on the kept runner.
func (g *Generator) GenerateText(ctx context.Context, request *linkv1.GenerateText) (*linkv1.GenerateTextReply, *linkv1.CallError) {
	r := g.current.Load()
	if r == nil {
		return nil, nil
	}
	return r.GenerateText(ctx, request)
}

func generationGuardJournal(stateDir string, request *linkv1.GenerateText) string {
	digest := sha256.Sum256([]byte(request.GetLaunchPolicy().GetResolutionId()))
	return filepath.Join(stateDir, "generation-guards", hex.EncodeToString(digest[:])+".json")
}

// ReconcileGeneration checks the exact guard journal before declaring an interrupted attempt ended.
func (g *Generator) ReconcileGeneration(ctx context.Context, request *linkv1.GenerateText) *linkv1.CallError {
	r := g.current.Load()
	if r == nil || request.GetLaunchPolicy() == nil || r.opts.MachineID == "" || request.LaunchPolicy.Placement.GetMachineId() != r.opts.MachineID {
		return nil
	}
	path := generationGuardJournal(r.opts.StateDir, request)
	if _, err := os.Lstat(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if _, err := os.Lstat(path); err == nil {
		if recoverGuard(ctx, path, nil) != nil {
			return nil
		}
	}
	return generateError(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, "The interrupted generation ended without a verified result.")
}
