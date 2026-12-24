package actions

import (
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/studioevents"
)

const artifactAddress = "127.0.0.1"

func artifactPort() (string, error) {
	listener, err := net.Listen("tcp4", artifactAddress+":0")
	if err != nil {
		return "", err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	return strconv.Itoa(port), listener.Close()
}

func (c *run) event(workflow *Workflow) (string, []byte, []string, error) {
	event := c.request.GetEventName()
	if event == "" {
		event = workflow.File.GetManualEvent()
	}
	if event == "" {
		event = "push"
	}
	// Only these events have a local execution context.
	switch event {
	case "push", "pull_request", "schedule", "workflow_dispatch", "repository_dispatch":
	default:
		return "", nil, nil, errors.New("unsupported action event")
	}

	payload := make(map[string]any)
	raw := c.request.GetEventPayload()
	if len(raw) > 16<<10 || (len(raw) > 0 && (json.Unmarshal(raw, &payload) != nil || payload == nil)) {
		return "", nil, nil, errors.New("invalid action event payload")
	}
	ref := ""
	if c.branch != "" {
		ref = "refs/heads/" + c.branch
	}
	if existing, ok := payload["ref"].(string); ok && existing != "" {
		ref = existing
	} else if ref != "" {
		payload["ref"] = ref
	}
	var args []string
	switch event {
	case "repository_dispatch":
		action, _ := payload["action"].(string)
		if c.request.GetEventName() != event || !studioevents.Known(action) {
			return "", nil, nil, errors.New("missing or unknown Studio event")
		}
		payload = map[string]any{"action": action, "ref": ref}
		prepareStudioDispatch(workflow.root.Content[0])
	case "push":
		payload["after"], payload["deleted"] = c.commit, false
		if _, ok := payload["before"]; !ok {
			if before, err := c.runner.gitIn(c.runner.ctx, c.main, "rev-parse", "--verify", c.commit+"^1"); err == nil {
				payload["before"] = strings.TrimSpace(string(before))
			} else {
				payload["before"] = strings.Repeat("0", len(c.commit))
			}
		}
	case "workflow_dispatch":
		if workflow.File.GetManualEvent() != event {
			return "", nil, nil, errors.New("undeclared dispatch event")
		}
		dispatch := mapValue(mapValue(workflow.root.Content[0], "on"), "workflow_dispatch")
		spec := mapValue(dispatch, "inputs")
		values := dispatchDefaults(spec)
		given, ok := payload["inputs"].(map[string]any)
		if _, present := payload["inputs"]; present && !ok {
			return "", nil, nil, errors.New("invalid dispatch inputs")
		}
		for _, field := range workflow.File.GetDispatchInputs() {
			if _, present := given[field.GetName()]; !present && field.GetRequired() && field.GetDefaultValue() == nil {
				return "", nil, nil, errors.New("missing required dispatch input")
			}
		}
		for key, value := range given {
			if !validDispatchInput(mapValue(spec, key), value) {
				return "", nil, nil, errors.New("invalid dispatch input")
			}
			values[key] = value
		}
		keys := make([]string, 0, len(values))
		for key := range values {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			var cliValue string
			switch value := values[key].(type) {
			case bool:
				// The pinned act reads event booleans as GitHub's string-valued event inputs,
				// then converts them to booleans in the inputs expression context.
				cliValue = strconv.FormatBool(value)
				values[key] = cliValue
			case string:
				cliValue = value
			default:
				data, err := json.Marshal(value)
				if err != nil {
					return "", nil, nil, err
				}
				cliValue = string(data)
			}
			if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(cliValue, 0) {
				return "", nil, nil, errors.New("invalid dispatch argument")
			}
			args = append(args, "--input", key+"="+cliValue)
		}
		payload["inputs"] = values
	case "pull_request":
		if pull, ok := payload["pull_request"].(map[string]any); ok {
			if base, ok := pull["base"].(map[string]any); ok && base["sha"] == nil {
				if branch, ok := base["ref"].(string); ok {
					for _, prefix := range []string{"refs/heads/", "refs/remotes/origin/"} {
						result, err := c.runner.gitIn(c.runner.ctx, c.main, "rev-parse", "--verify", prefix+branch+"^{commit}")
						if err == nil {
							base["sha"] = strings.TrimSpace(string(result))
							break
						}
					}
				}
			}
		}
	}
	args = append(args, "--eventpath", filepath.Join(c.scratch, "event.json"),
		"--env", "SHA_REF="+c.commit,
		"--env", "GITHUB_RUN_ATTEMPT="+strconv.Itoa(max(1, int(c.request.GetAttempt()))))
	if ref != "" {
		args = append(args, "--env", "GITHUB_REF="+ref)
	}
	data, err := json.Marshal(payload)
	return event, data, args, err
}

func validDispatchInput(spec *yaml.Node, value any) bool {
	if spec == nil {
		return false
	}
	switch scalarValue(mapValue(spec, "type")) {
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "number":
		_, ok := value.(float64)
		return ok
	case "choice":
		options := mapValue(spec, "options")
		if options != nil && options.Kind == yaml.SequenceNode {
			for _, option := range options.Content {
				if value == option.Value {
					return true
				}
			}
		}
		return false
	default:
		_, ok := value.(string)
		return ok
	}
}

// The file has already passed the digest check. Only act's private copy
// gets the extra event. Leave job and step conditions for act to evaluate.
func prepareStudioDispatch(root *yaml.Node) {
	setValue(root, "on", scalar("repository_dispatch"))
	jobs := mapValue(root, "jobs")
	if jobs == nil {
		return
	}
	for i := 1; i < len(jobs.Content); i += 2 {
		job := jobs.Content[i]
		steps := mapValue(job, "steps")
		if steps == nil {
			continue
		}
		for _, step := range steps.Content {
			if step.Kind != yaml.MappingNode {
				continue
			}
			env := map[string]bool{}
			for _, scope := range []*yaml.Node{root, job, step} {
				if vars := mapValue(scope, "env"); vars != nil {
					for j := 1; j < len(vars.Content); j += 2 {
						env[vars.Content[j-1].Value] = missingStudioInput(vars.Content[j], env)
					}
				}
			}
			for _, key := range []string{"run", "with", "working-directory"} {
				if missingStudioInput(mapValue(step, key), env) {
					for _, k := range []string{"uses", "with", "env", "working-directory", "shell"} {
						removeKey(step, k)
					}
					setValue(step, "run", scalar("echo 'Missing action input. Studio dispatch has no pull request, client payload or workflow inputs.' >&2\nexit 1"))
					break
				}
			}
		}
	}
}

var indexKey = regexp.MustCompile(`\[\s*'([a-zA-Z_]+)'\s*\]`)

// Only direct reads require a value. Leave expressions with alternatives,
// predicates and function calls to act. An unused environment variable is
// not a requirement of every step in its job.
var directInput = regexp.MustCompile(`(?i)^\s*(github\s*\.\s*(event\s*\.\s*(pull_request|number|inputs|client_payload)|head_ref|base_ref)|inputs)(\s*\.\s*[a-z_0-9-]+|\s*\[[0-9]+\])*\s*$`)
var studioExpression = regexp.MustCompile(`\$\{\{([^{}]*)\}\}`)
var envRead = regexp.MustCompile(`\$([a-zA-Z_][a-zA-Z_0-9]*)|\$\{([a-zA-Z_][a-zA-Z_0-9]*)\}|\$\{\{\s*env\s*\.\s*([a-zA-Z_][a-zA-Z_0-9]*)\s*\}\}`)

func missingStudioInput(node *yaml.Node, env map[string]bool) bool {
	if node == nil {
		return false
	}
	if node.Kind == yaml.ScalarNode {
		value := indexKey.ReplaceAllString(node.Value, ".$1")
		for _, expr := range studioExpression.FindAllStringSubmatch(value, -1) {
			if directInput.MatchString(expr[1]) {
				return true
			}
		}
		for _, ref := range envRead.FindAllStringSubmatch(value, -1) {
			if env[ref[1]] || env[ref[2]] || env[ref[3]] {
				return true
			}
		}
		return false
	}
	for i, child := range node.Content {
		if node.Kind == yaml.MappingNode && i%2 == 0 {
			continue
		}
		if missingStudioInput(child, env) {
			return true
		}
	}
	return false
}
