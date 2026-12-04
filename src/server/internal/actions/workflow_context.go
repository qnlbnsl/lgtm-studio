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

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type workflowOptions struct {
	RunName          string
	ConcurrencyGroup string
	CancelInProgress string
	ManualEvent      string
	DispatchDefaults []byte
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
	if eventName == "workflow_dispatch" {
		if json.Unmarshal(options.DispatchDefaults, &inputs) != nil || inputs == nil {
			inputs = make(map[string]any)
		}
		for key, value := range run.inputs {
			inputs[key] = value
		}
		payload["inputs"] = run.inputs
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

func dispatchValues(req *lgtmv1.RunActionRequest, event string) (map[string]any, error) {
	if len(req.GetInputs()) == 0 {
		return nil, nil
	}
	if event != "workflow_dispatch" || len(req.GetInputs()) > 25 {
		return nil, errInvalid
	}
	inputs := make(map[string]any, len(req.GetInputs()))
	for name, value := range req.GetInputs() {
		if !validText(name, 128) || name == "" || strings.ContainsAny(name, "=\x00") {
			return nil, errInvalid
		}
		switch scalar := value.AsInterface().(type) {
		case string:
			if !validText(scalar, 8192) {
				return nil, errInvalid
			}
			inputs[name] = scalar
		case float64, bool:
			inputs[name] = scalar
		default:
			return nil, errInvalid
		}
	}
	if encoded, err := json.Marshal(inputs); err != nil || len(encoded) > 12<<10 {
		return nil, errInvalid
	}
	return inputs, nil
}

func workflowRunMatches(tr triggers, name, branch string) bool {
	return slices.Contains(tr.workflowRuns, name) && tr.workflowRunFilter.matches(branch) &&
		(len(tr.workflowRunTypes) == 0 || slices.Contains(tr.workflowRunTypes, "completed"))
}

// retryWorkflow queues a second attempt of the failed workflow. The caller holds the failed
// run's row, so recording the end and scheduling the retry are atomic on replay.
func retryWorkflow(ctx context.Context, tx *store.Tx, run runRecord) error {
	var name string
	var attempt int16
	var superseded bool
	if err := tx.QueryRow(ctx, `
SELECT r.workflow_name, r.attempt, r.concurrency_group <> '' AND EXISTS (
    SELECT FROM action_runs later WHERE later.repository_id = r.repository_id
      AND later.concurrency_group = r.concurrency_group AND later.cancel_in_progress
      AND (later.created_at, later.id) > (r.created_at, r.id))
FROM action_runs r WHERE r.id = $1`, run.id).Scan(&name, &attempt, &superseded); err != nil {
		return err
	}
	if attempt != 1 || name == "" || superseded {
		return nil
	}
	files, err := readCachedFiles(ctx, tx, run.place.scope())
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(files, func(file cachedFile) bool {
		return workflowRunMatches(parseTriggers(file.triggerLines), name, run.branch)
	}) {
		return nil
	}
	id, err := store.NewID()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO action_runs (id, project_id, repository_id, path, name, commit, branch, machine_id, checkout_path, role,
    starter, starter_agent_id, trigger, event_name, event_payload, workflow_name, concurrency_group, attempt)
SELECT $2, project_id, repository_id, path, name, commit, branch, machine_id, checkout_path, role,
    starter, starter_agent_id, trigger, event_name, event_payload, workflow_name, concurrency_group, 2
FROM action_runs WHERE id = $1`, run.id, id); err != nil {
		return err
	}
	if err := recordRun(tx, run.place, id); err != nil {
		return err
	}
	return pruneRuns(ctx, tx, run.place)
}
