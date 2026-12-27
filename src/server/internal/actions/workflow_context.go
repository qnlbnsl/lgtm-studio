package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/structpb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

type workflowOptions struct {
	WorkflowSHA256   string
	RunName          string
	ConcurrencyGroup string
	CancelInProgress string
	ManualEvent      string
	DispatchDefaults []byte
	// Unsupported holds the parts of the file that the machine cannot run, which the website shows
	// under "Not run here".
	Unsupported []string `json:",omitempty"`
	// DispatchInputs holds the declared workflow_dispatch inputs.
	DispatchInputs []dispatchInput `json:",omitempty"`
}

// dispatchInput is a declared workflow_dispatch input, as a listing names it.
type dispatchInput struct {
	Name       string
	Type       string
	Required   bool     `json:",omitempty"`
	HasDefault bool     `json:",omitempty"`
	Options    []string `json:",omitempty"`
}

// fileOptions reads the options of a listed action file, as the cache keeps them.
func fileOptions(file *linkv1.ActionFile) workflowOptions {
	defaults := file.GetDispatchDefaults()
	if len(defaults) > 12<<10 || !json.Valid(defaults) {
		defaults = nil
	}
	options := workflowOptions{
		RunName: clip(file.GetRunName(), 1024), ConcurrencyGroup: clip(file.GetConcurrencyGroup(), 1024),
		CancelInProgress: clip(file.GetCancelInProgress(), 1024), ManualEvent: clip(file.GetManualEvent(), 32),
		DispatchDefaults: defaults, WorkflowSHA256: file.GetWorkflowSha256(),
	}
	for _, entry := range file.GetUnsupported() {
		if len(options.Unsupported) == 32 {
			break
		}
		options.Unsupported = append(options.Unsupported, strings.ToValidUTF8(clip(entry, maxNameBytes), ""))
	}
	for _, input := range file.GetDispatchInputs() {
		if len(options.DispatchInputs) == maxDispatchInputs {
			break
		}
		declared := dispatchInput{Name: strings.ToValidUTF8(clip(input.GetName(), 128), ""),
			Type: strings.ToValidUTF8(clip(input.GetType(), 32), ""), Required: input.GetRequired(),
			HasDefault: input.GetDefaultValue() != nil}
		for _, option := range input.GetOptions() {
			if len(declared.Options) == 64 {
				break
			}
			declared.Options = append(declared.Options, strings.ToValidUTF8(clip(option, 1024), ""))
		}
		options.DispatchInputs = append(options.DispatchInputs, declared)
	}
	return options
}

type workflowContext struct {
	eventName string
	payload   map[string]any
	values    map[string]any
}

func actionContext(run newRun, options workflowOptions) workflowContext {
	eventName := options.ManualEvent
	if run.trigger != "" && run.trigger != "nightly" {
		eventName = run.trigger
	}
	switch eventName {
	case "workflow_call", "workflow_run":
		eventName = "push"
	}
	ref := "refs/heads/" + run.where.branch
	payload := map[string]any{"ref": ref}
	inputs := make(map[string]any)
	if eventName == "repository_dispatch" {
		payload["action"] = run.studioEvent
	}
	if eventName == "workflow_dispatch" {
		if json.Unmarshal(options.DispatchDefaults, &inputs) != nil || inputs == nil {
			inputs = make(map[string]any)
		}
		for key, value := range run.inputs {
			inputs[key] = value
		}
		payload["inputs"] = inputs
	}
	github := map[string]any{
		"event_name": eventName, "event": payload, "ref": ref, "ref_name": run.where.branch, "ref_type": "branch",
		"sha": run.commit, "workflow": run.name, "head_ref": "", "base_ref": "",
	}
	if eventName == "pull_request" {
		base := run.where.mergeTarget
		if run.baseBranch != "" {
			base = run.baseBranch
		}
		github["head_ref"], github["base_ref"] = run.where.branch, base
		payload["action"] = run.pullAction
		payload["pull_request"] = map[string]any{
			"head": map[string]any{"ref": run.where.branch, "sha": run.commit},
			"base": map[string]any{"ref": base},
		}
	}
	if eventName == "push" {
		payload["after"], payload["deleted"] = run.commit, false
	}
	return workflowContext{eventName: eventName, payload: payload, values: map[string]any{"github": github, "inputs": inputs}}
}

func nextPullAction(ctx context.Context, tx *store.Tx, projectID, key, commit string) (string, error) {
	var prior string
	prefix := "pull_request:" + projectID + ":"
	err := tx.QueryRow(ctx, `
SELECT event_commit FROM action_triggers WHERE left(key, length($1)) = $1 AND key <> $2 AND event_commit <> ''
ORDER BY handled_at DESC, key DESC LIMIT 1`, prefix, key).Scan(&prior)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "opened", nil
	case err != nil:
		return "", err
	case prior == commit:
		return "reopened", nil
	default:
		return "synchronize", nil
	}
}

// workflowExpression matches an expression, also one that a folded or literal block of YAML spreads
// over several lines.
var workflowExpression = regexp.MustCompile(`(?s)\$\{\{(.*?)\}\}`)

// lineBreaks folds the line breaks and tabs inside an expression to spaces, as GitHub reads them.
var lineBreaks = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ")

func interpolateWorkflow(text string, values map[string]any) string {
	return workflowExpression.ReplaceAllStringFunc(text, func(match string) string {
		return workflowString(workflowValue(strings.TrimSpace(lineBreaks.Replace(match[3:len(match)-2])), values))
	})
}

func workflowString(value any) string {
	switch value := value.(type) {
	case nil:
		return ""
	case string:
		return value
	default:
		return fmt.Sprint(value)
	}
}

func workflowTruthy(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case string:
		return value != ""
	case float64:
		return value != 0
	default:
		return true
	}
}

// splitExpression recognizes separators outside strings and function arguments.
func splitExpression(text, sep string) []string {
	var parts []string
	start, depth := 0, 0
	quoted := false
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\'':
			quoted = !quoted
		case '(':
			if !quoted {
				depth++
			}
		case ')':
			if !quoted {
				depth--
			}
		}
		if !quoted && depth == 0 && strings.HasPrefix(text[i:], sep) {
			parts = append(parts, strings.TrimSpace(text[start:i]))
			start = i + len(sep)
			i = start - 1
		}
	}
	return append(parts, strings.TrimSpace(text[start:]))
}

func workflowValue(text string, values map[string]any) any {
	for _, op := range []string{"||", "&&", "==", "!="} {
		args := splitExpression(text, op)
		if len(args) > 1 {
			value := workflowValue(args[0], values)
			for _, arg := range args[1:] {
				switch op {
				case "||":
					if !workflowTruthy(value) {
						value = workflowValue(arg, values)
					}
				case "&&":
					if workflowTruthy(value) {
						value = workflowValue(arg, values)
					}
				default:
					equal := strings.EqualFold(workflowString(value), workflowString(workflowValue(arg, values)))
					value = equal == (op == "==")
				}
			}
			return value
		}
	}
	if strings.HasPrefix(text, "(") && strings.HasSuffix(text, ")") {
		return workflowValue(strings.TrimSpace(text[1:len(text)-1]), values)
	}
	if strings.HasPrefix(text, "!") {
		return !workflowTruthy(workflowValue(strings.TrimSpace(text[1:]), values))
	}
	if prefix, ok := strings.CutPrefix(text, "format("); ok && strings.HasSuffix(prefix, ")") {
		args := splitExpression(prefix[:len(prefix)-1], ",")
		format := workflowString(workflowValue(args[0], values))
		replacements := make([]string, 0, 2*len(args))
		for i, arg := range args[1:] {
			replacements = append(replacements, "{"+strconv.Itoa(i)+"}", workflowString(workflowValue(arg, values)))
		}
		return strings.NewReplacer(replacements...).Replace(format)
	}
	if len(text) >= 2 && text[0] == '\'' && text[len(text)-1] == '\'' {
		return strings.ReplaceAll(text[1:len(text)-1], "''", "'")
	}
	switch strings.ToLower(text) {
	case "true":
		return true
	case "false":
		return false
	case "null":
		return nil
	}
	if number, err := strconv.ParseFloat(text, 64); err == nil {
		return number
	}
	var value any = values
	for _, key := range strings.Split(strings.ReplaceAll(strings.ReplaceAll(text, "['", "."), "']", ""), ".") {
		object, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		value = object[key]
	}
	return value
}

// maxDispatchInputs is the most workflow_dispatch inputs of a run, as GitHub allows.
const maxDispatchInputs = 25

// inputRefusal is a value of a run's inputs that its file does not accept. Its sentence reaches the
// owner or the agent as it is.
type inputRefusal struct{ sentence string }

func (r *inputRefusal) Error() string { return r.sentence }

func refuseInputs(format string, args ...any) error {
	return &inputRefusal{sentence: fmt.Sprintf(format, args...)}
}

// dispatchValues checks the inputs of a run against the declared workflow_dispatch inputs of its
// file, and returns every input with its value: the given value in the input's type, or else the
// default. A name that the file does not declare, a value of another type, a choice outside its
// options and a missing required input without a default are refused. A file that is not started by
// hand as workflow_dispatch takes no inputs.
func dispatchValues(given map[string]*structpb.Value, options workflowOptions) (map[string]any, error) {
	if options.ManualEvent == "repository_dispatch" {
		return nil, refuseInputs("A local repository dispatch requires an approved Studio event.")
	}
	if options.ManualEvent != "workflow_dispatch" {
		if len(given) != 0 {
			return nil, refuseInputs("The action takes no inputs, because it does not start with workflow_dispatch.")
		}
		return nil, nil
	}
	if len(given) > maxDispatchInputs {
		return nil, refuseInputs("The action takes at most %d inputs.", maxDispatchInputs)
	}
	declared := make(map[string]dispatchInput, len(options.DispatchInputs))
	for _, input := range options.DispatchInputs {
		declared[input.Name] = input
	}
	names := make([]string, 0, len(given))
	for name := range given {
		names = append(names, name)
	}
	slices.Sort(names)
	inputs := make(map[string]any, len(options.DispatchInputs))
	if json.Unmarshal(options.DispatchDefaults, &inputs) != nil || inputs == nil {
		inputs = make(map[string]any)
	}
	for _, name := range names {
		input, ok := declared[name]
		if !ok {
			return nil, refuseInputs("The action declares no input %q.", clip(strings.ToValidUTF8(name, ""), 128))
		}
		value, err := inputValue(input, given[name])
		if err != nil {
			return nil, err
		}
		inputs[name] = value
	}
	for _, input := range options.DispatchInputs {
		if _, ok := given[input.Name]; !ok && input.Required && !input.HasDefault {
			return nil, refuseInputs("The input %q is required.", input.Name)
		}
	}
	if encoded, err := json.Marshal(inputs); err != nil || len(encoded) > 12<<10 {
		return nil, refuseInputs("The inputs are longer than 12 KiB.")
	}
	return inputs, nil
}

// inputValue reads one given value in the declared type of its input. A boolean or a number may
// also be written as text, and a text input takes a boolean or a number as its text.
func inputValue(input dispatchInput, value *structpb.Value) (any, error) {
	switch given := value.AsInterface().(type) {
	case string:
		if !validText(given, 8192) {
			return nil, refuseInputs("The input %q is longer than 8 KiB or holds a zero byte.", input.Name)
		}
		switch input.Type {
		case "boolean":
			if flag, err := strconv.ParseBool(given); err == nil && (given == "true" || given == "false") {
				return flag, nil
			}
			return nil, refuseInputs("The input %q must be true or false.", input.Name)
		case "number":
			if number, err := strconv.ParseFloat(strings.TrimSpace(given), 64); err == nil {
				return number, nil
			}
			return nil, refuseInputs("The input %q must be a number.", input.Name)
		case "choice":
			if len(input.Options) != 0 && !slices.Contains(input.Options, given) {
				return nil, refuseInputs("The input %q must be one of %s.", input.Name, strings.Join(input.Options, ", "))
			}
		}
		return given, nil
	case bool:
		switch input.Type {
		case "boolean":
			return given, nil
		case "number", "choice":
		default:
			return strconv.FormatBool(given), nil
		}
	case float64:
		switch input.Type {
		case "number":
			return given, nil
		case "boolean", "choice":
		default:
			return strconv.FormatFloat(given, 'f', -1, 64), nil
		}
	}
	return nil, refuseInputs("The input %q has a value of another type than %s.", input.Name, input.Type)
}

func workflowRunMatches(tr triggers, name, branch string) bool {
	return slices.Contains(tr.workflowRuns, name) && tr.workflowRunFilter.matches(branch) &&
		(len(tr.workflowRunTypes) == 0 || slices.Contains(tr.workflowRunTypes, "completed"))
}

// retryWorkflow queues a second attempt of the failed workflow. The caller holds the failed
// run's row, so recording the end and scheduling the retry are atomic on replay.
func (p *Part) retryWorkflow(ctx context.Context, tx *store.Tx, run runRecord) error {
	var name string
	var attempt int16
	var superseded, studio bool
	if err := tx.QueryRow(ctx, `
SELECT r.workflow_name, r.attempt, r.subscription_id<>'', r.concurrency_group <> '' AND EXISTS (
    SELECT FROM action_runs later WHERE later.repository_id = r.repository_id
      AND later.concurrency_group = r.concurrency_group AND later.cancel_in_progress AND (later.sent OR later.subscription_id='')
      AND (later.created_at, later.id) > (r.created_at, r.id))
FROM action_runs r WHERE r.id = $1`, run.id).Scan(&name, &attempt, &studio, &superseded); err != nil {
		return err
	}
	if attempt != 1 || name == "" || superseded {
		return nil
	}
	files, err := readCachedFiles(ctx, tx, run.place.scope())
	if err != nil {
		return err
	}
	var retry bool
	for _, file := range files {
		if !workflowRunMatches(parseTriggers(file.triggerLines), name, run.branch) {
			continue
		}
		retry, err = approved(ctx, tx, run.repositoryID, file.path, file.options.WorkflowSHA256)
		if err != nil {
			return err
		}
		if retry {
			break
		}
	}
	if !retry {
		return nil
	}
	if studio {
		if err := lockStudio(ctx, tx, run.repositoryID); err != nil {
			return err
		}
	}
	id, err := store.NewID()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO action_runs (id, project_id, repository_id, path, name, commit, branch, machine_id, checkout_path, role,
    starter, starter_agent_id, trigger, event_name, event_payload, workflow_name, concurrency_group, attempt, retry_of, workflow_sha256,subscription_id,studio_event_key)
SELECT $2, project_id, repository_id, path, name, commit, branch, machine_id, checkout_path, role,
    starter, starter_agent_id, trigger, event_name, event_payload, workflow_name, concurrency_group, 2, id, workflow_sha256,subscription_id,studio_event_key
FROM action_runs WHERE id = $1`, run.id, id); err != nil {
		return err
	}
	if p.workflows != nil {
		if err := p.workflows.AskAgain(ctx, tx, workflow.ResourceAction, id, run.id); err != nil {
			return err
		}
	}
	if err := recordRun(tx, run.place, id); err != nil {
		return err
	}
	if studio {
		if err := p.trimStudio(ctx, tx, run.repositoryID); err != nil {
			return err
		}
	}
	return pruneRuns(ctx, tx, run.place)
}
