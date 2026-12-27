// Package actions reads and runs the GitHub Actions workflow files of a checkout. It is part 9 of
// stage 2, sprint F, in docs/specs/2026-12-02-rest-of-the-website-design.md, "Actions".
//
// An action is a file in .github/workflows/ that ends in .yml or .yaml. The runner reads each file
// with gopkg.in/yaml.v3 and returns its name, its trigger lines, its jobs with their steps, and the
// keys that the machine does not run. A run goes through the pinned release of nektos/act on the
// host, without containers, in a temporary worktree of the run's commit.
package actions

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"gopkg.in/yaml.v3"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Limits of an action file, from the contract of sprint F.
const (
	// WorkflowsFolder is the folder of the action files, relative to the checkout's root.
	WorkflowsFolder = ".github/workflows"
	// maxFileBytes is the largest action file that the runner reads.
	maxFileBytes = 1 << 20
	// maxFiles is the most action files of one checkout that the runner reads.
	maxFiles = 200
	// maxTriggerLines is the most trigger lines of one file.
	maxTriggerLines = 32
	// maxLineBytes bounds one trigger line, a name and an entry of the unsupported keys.
	maxLineBytes = 256
	// maxRunBytes bounds the command of a step.
	maxRunBytes = 2048
	// maxDispatchDescriptionBytes bounds the help text of one input in the listing.
	maxDispatchDescriptionBytes = 2048
	// maxUnsupported is the most unsupported keys of one file.
	maxUnsupported = 32
	// MaxJobs and MaxSteps bound the plan of a run.
	MaxJobs  = 64
	MaxSteps = 64
	// replyLimit is the most bytes of a reply. A message of the link holds at most 65,536 bytes,
	// and the reply keeps room for its frame.
	replyLimit = 65536 - 1024
)

// detailUnreadable is the entry of the unsupported keys of a file that is not a workflow.
const detailUnreadable = "The file could not be read as an action."

// Hold the directory we inspected. Git allows links in place of either
// directory, and an agent may edit the checkout while a listing is in flight.
func openWorkflows(root *os.Root) (*os.Root, error) {
	parent, err := openDirectory(root, path.Dir(WorkflowsFolder))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	return openDirectory(parent, path.Base(WorkflowsFolder))
}

func openDirectory(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil || !info.IsDir() {
		return nil, fs.ErrNotExist
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	actual, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, actual) {
		dir.Close()
		return nil, fs.ErrNotExist
	}
	return dir, nil
}

func workflowDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// List reads the action files of the checkout at root. A file that cannot be read is listed with
// one unsupported entry. The reply is cut to fit a message of the link.
func List(root string) (*linkv1.ListActionsReply, error) {
	opened, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	dir, err := openWorkflows(opened)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) {
		return &linkv1.ListActionsReply{}, nil
	}
	if err != nil {
		// A link in place of the folder, or a folder that leaves the checkout, has no actions.
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			return &linkv1.ListActionsReply{}, nil
		}
		return nil, err
	}
	defer dir.Close()
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return nil, err
	}
	reply := &linkv1.ListActionsReply{}
	count := 0
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !IsActionName(name) {
			continue
		}
		if count++; count > maxFiles {
			break
		}
		relative := WorkflowsFolder + "/" + name
		data, err := readRegular(dir, name)
		var file *linkv1.ActionFile
		if err != nil {
			file = &linkv1.ActionFile{Path: relative, Name: baseName(name), Unsupported: []string{detailUnreadable}}
		} else {
			file = Parse(relative, data).File
		}
		reply.Actions = append(reply.Actions, file)
		trimScriptPreviews(reply)
		if proto.Size(reply) > replyLimit {
			reply.Actions = reply.Actions[:len(reply.Actions)-1]
			break
		}
	}
	return reply, nil
}

// trimScriptPreviews reserves space for workflow, job and step names before retaining scripts.
func trimScriptPreviews(reply *linkv1.ListActionsReply) {
	for limit := maxRunBytes / 2; limit >= 32 && proto.Size(reply) > replyLimit; limit /= 2 {
		for _, file := range reply.GetActions() {
			for _, job := range file.GetJobs() {
				for _, step := range job.GetSteps() {
					if step.Run != nil && len(step.GetRun()) > limit {
						value := cut(step.GetRun(), limit)
						step.Run = &value
					}
				}
			}
		}
	}
}

// IsActionName says whether a file name is that of an action file.
func IsActionName(name string) bool {
	return (strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")) && !strings.HasPrefix(name, ".") &&
		len(name) > len(".yml")
}

// ValidFile says whether a relative path names an action file directly in the workflows folder.
func ValidFile(relative string) bool {
	folder, name := path.Split(relative)
	return folder == WorkflowsFolder+"/" && IsActionName(name) && !strings.ContainsAny(name, "\x00\\") && utf8.ValidString(name)
}

// readRegular reads a regular file beneath the root, at most maxFileBytes.
func readRegular(root *os.Root, relative string) ([]byte, error) {
	info, err := root.Lstat(relative)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFileBytes {
		return nil, errors.New("actions: not a regular file of an allowed size")
	}
	file, err := root.OpenFile(relative, workflowReadFlags, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, errors.New("actions: file replaced while opening")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil || int64(len(data)) != info.Size() {
		return nil, errors.New("actions: file changed while reading")
	}
	return data, nil
}

func baseName(name string) string {
	return strings.TrimSuffix(strings.TrimSuffix(name, ".yml"), ".yaml")
}

// Workflow is a parsed action file: what the website shows, the plan of a run, and the parts that
// the runner needs.
type Workflow struct {
	// File is the action as the website lists it.
	File *linkv1.ActionFile
	// Event is the first trigger of the file, which a run names as its event.
	Event string
	// Jobs are the file's jobs in their order.
	Jobs []Job
	// root is the parsed document, nil when the file is not a workflow.
	root *yaml.Node
}

// Job is one job of a file.
type Job struct {
	// ID is the job's key.
	ID string
	// Name is the job's name, or its key.
	Name string
	// Steps are the names of its steps.
	Steps []string
	// StepIDs are the identifiers that the runner gives its steps: the step's id, or its index.
	StepIDs []string
	// Matrix is the static expansion of the job's matrix. Nil when the job has no matrix or a
	// matrix that only the runner can expand.
	Matrix []map[string]any
	// DynamicMatrix says that act must expand the matrix during the run.
	DynamicMatrix bool
	// Refused names the key for which the machine refuses the job, such as "services".
	Refused string
	// TimeoutMinutes is the job's own timeout-minutes, or zero.
	TimeoutMinutes float64
}

// Parse reads one action file. A file that is not a workflow has one unsupported entry.
func Parse(relative string, data []byte) *Workflow {
	file := &linkv1.ActionFile{Path: relative, Name: baseName(path.Base(relative)), WorkflowSha256: workflowDigest(data)}
	w := &Workflow{File: file}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil || doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 ||
		doc.Content[0].Kind != yaml.MappingNode {
		file.Unsupported = []string{detailUnreadable}
		return w
	}
	root := doc.Content[0]
	w.root = &doc
	if name := mapValue(root, "name"); name != nil && name.Kind == yaml.ScalarNode && name.Value != "" {
		file.Name = cut(name.Value, maxLineBytes)
	}
	if key, on := mapEntry(root, "on"); on != nil {
		file.TriggerLines = triggerLines(data, key, on)
		w.Event = firstEvent(on)
		file.ManualEvent = w.Event
		if !slices.Contains(runEvents, w.Event) || w.Event == "repository_dispatch" {
			for _, event := range runEvents {
				if declaresEvent(on, event) {
					file.ManualEvent = event
					break
				}
			}
		}
		if declaresEvent(on, "workflow_dispatch") {
			file.ManualEvent = "workflow_dispatch"
			inputs := mapValue(mapValue(on, "workflow_dispatch"), "inputs")
			defaults := dispatchDefaults(inputs)
			file.DispatchDefaults, _ = json.Marshal(defaults)
			file.DispatchInputs = dispatchInputs(inputs, defaults)
		}
	}
	unsupported := func(entry string) {
		if len(file.Unsupported) < maxUnsupported {
			file.Unsupported = append(file.Unsupported, cut(entry, maxLineBytes))
		}
	}
	for _, event := range unsupportedTriggers(mapValue(root, "on")) {
		unsupported("on." + event)
	}
	file.RunName = cut(scalarValue(mapValue(root, "run-name")), 1024)
	if concurrency := mapValue(root, "concurrency"); concurrency != nil {
		if concurrency.Kind == yaml.MappingNode {
			file.ConcurrencyGroup = cut(scalarValue(mapValue(concurrency, "group")), 1024)
			file.CancelInProgress = cut(scalarValue(mapValue(concurrency, "cancel-in-progress")), 1024)
		} else {
			file.ConcurrencyGroup = cut(scalarValue(concurrency), 1024)
			unsupported("concurrency")
		}
	}
	jobs := mapValue(root, "jobs")
	if jobs == nil || jobs.Kind != yaml.MappingNode {
		if len(file.Unsupported) == 0 {
			file.Unsupported = []string{detailUnreadable}
		}
		return w
	}
	for i := 0; i+1 < len(jobs.Content); i += 2 {
		id, body := jobs.Content[i].Value, jobs.Content[i+1]
		job := Job{ID: id, Name: id}
		out := &linkv1.ActionJob{Id: cut(id, maxLineBytes), Name: cut(id, maxLineBytes)}
		if body.Kind == yaml.MappingNode {
			if name := mapValue(body, "name"); name != nil && name.Kind == yaml.ScalarNode && name.Value != "" {
				job.Name = name.Value
				out.Name = cut(name.Value, maxLineBytes)
			}
			out.Needs = needsOf(mapValue(body, "needs"))
			for _, key := range []string{"container", "services"} {
				if mapValue(body, key) != nil {
					unsupported("jobs." + id + "." + key)
					if job.Refused == "" {
						job.Refused = key
					}
				}
			}
			for _, key := range []string{"uses", "environment", "concurrency"} {
				if mapValue(body, key) != nil {
					unsupported("jobs." + id + "." + key)
				}
			}
			for _, key := range []string{"uses", "environment"} {
				if mapValue(body, key) != nil && job.Refused == "" {
					job.Refused = key
				}
			}
			if scalarValue(mapValue(mapValue(body, "permissions"), "id-token")) == "write" {
				unsupported("jobs." + id + ".permissions.id-token")
				if job.Refused == "" {
					job.Refused = "permissions.id-token"
				}
			}
			if scalarValue(mapValue(mapValue(root, "permissions"), "id-token")) == "write" && mapValue(body, "permissions") == nil {
				unsupported("jobs." + id + ".permissions.id-token")
				if job.Refused == "" {
					job.Refused = "permissions.id-token"
				}
			}
			if timeout := mapValue(body, "timeout-minutes"); timeout != nil && timeout.Kind == yaml.ScalarNode {
				if minutes, err := strconv.ParseFloat(timeout.Value, 64); err == nil && minutes > 0 {
					job.TimeoutMinutes = minutes
				}
			}
			matrix := mapValue(mapValue(body, "strategy"), "matrix")
			job.DynamicMatrix = matrixExpression(matrix)
			if !job.DynamicMatrix {
				job.Matrix = staticMatrix(matrix)
			}
			if steps := mapValue(body, "steps"); steps != nil && steps.Kind == yaml.SequenceNode {
				for n, step := range steps.Content {
					s := stepOf(step)
					if job.Refused != "" {
						s.Supported = false
					}
					if strings.HasPrefix(s.GetUses(), "docker://") {
						unsupported("jobs." + id + ".steps[" + strconv.Itoa(n) + "].uses")
					}
					out.Steps = append(out.Steps, s)
					job.Steps = append(job.Steps, s.GetName())
					stepID := strconv.Itoa(n)
					if value := mapValue(step, "id"); value != nil && value.Kind == yaml.ScalarNode && value.Value != "" {
						stepID = value.Value
					}
					job.StepIDs = append(job.StepIDs, stepID)
				}
			}
		}
		file.Jobs = append(file.Jobs, out)
		w.Jobs = append(w.Jobs, job)
	}
	return w
}

// stepOf reads one step: its name, its command or the action it uses, and whether the machine runs
// it.
func stepOf(step *yaml.Node) *linkv1.ActionStep {
	out := &linkv1.ActionStep{Supported: true}
	if step.Kind != yaml.MappingNode {
		out.Name = "Step"
		out.Supported = false
		return out
	}
	if run := mapValue(step, "run"); run != nil && run.Kind == yaml.ScalarNode {
		text := cut(run.Value, maxRunBytes)
		out.Run = &text
	}
	if uses := mapValue(step, "uses"); uses != nil && uses.Kind == yaml.ScalarNode {
		text := cut(uses.Value, maxLineBytes)
		out.Uses = &text
		if strings.HasPrefix(text, "docker://") {
			out.Supported = false
		}
	}
	if name := mapValue(step, "name"); name != nil && name.Kind == yaml.ScalarNode && name.Value != "" {
		out.Name = cut(name.Value, maxLineBytes)
	}
	switch {
	case out.Name != "":
	case out.Run != nil:
		first, _, _ := strings.Cut(strings.TrimSpace(out.GetRun()), "\n")
		out.Name = cut("Run "+first, maxLineBytes)
	case out.Uses != nil:
		out.Name = cut("Run "+out.GetUses(), maxLineBytes)
	default:
		out.Name = "Step"
	}
	if out.Run == nil && out.Uses == nil {
		out.Supported = false
	}
	return out
}

// needsOf reads the needs of a job: one name or a list.
func needsOf(node *yaml.Node) []string {
	if node == nil {
		return nil
	}
	switch node.Kind {
	case yaml.ScalarNode:
		if node.Value != "" {
			return []string{cut(node.Value, maxLineBytes)}
		}
	case yaml.SequenceNode:
		var out []string
		for _, item := range node.Content {
			if item.Kind == yaml.ScalarNode && item.Value != "" && len(out) < MaxJobs {
				out = append(out, cut(item.Value, maxLineBytes))
			}
		}
		return out
	}
	return nil
}

// triggerLines returns the lines of the file under its key on, without their common indent. A
// trigger on the key's own line is that one line.
func triggerLines(data []byte, key, value *yaml.Node) []string {
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if value.Kind == yaml.ScalarNode || value.Style&yaml.FlowStyle != 0 || value.Line == key.Line {
		start := value.Line - 1
		if start < 0 || start >= len(lines) {
			return nil
		}
		line := strings.TrimSpace(lines[start])
		if value.Line == key.Line {
			_, after, _ := strings.Cut(line, ":")
			line = strings.TrimSpace(after)
		}
		if line == "" {
			return nil
		}
		return []string{cut(line, maxLineBytes)}
	}
	var block []string
	for n := key.Line; n < len(lines); n++ {
		line := lines[n]
		trimmed := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") && indent <= key.Column-1 {
			break
		}
		block = append(block, line)
	}
	// The common indent of the lines that hold text.
	common := -1
	for _, line := range block {
		if strings.TrimSpace(line) == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if common < 0 || indent < common {
			common = indent
		}
	}
	var out []string
	for _, line := range block {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if len(out) == maxTriggerLines {
			break
		}
		out = append(out, cut(strings.TrimRight(line[common:], " \t"), maxLineBytes))
	}
	return out
}

// firstEvent returns the first event that the trigger names.
func firstEvent(on *yaml.Node) string {
	switch on.Kind {
	case yaml.ScalarNode:
		return on.Value
	case yaml.SequenceNode:
		if len(on.Content) > 0 && on.Content[0].Kind == yaml.ScalarNode {
			return on.Content[0].Value
		}
	case yaml.MappingNode:
		if len(on.Content) > 0 {
			return on.Content[0].Value
		}
	}
	return ""
}

// staticMatrix expands a matrix whose values are all written in the file, by GitHub's rules: the
// product of the lists, without each combination that an entry of exclude matches, then each entry
// of include added to every combination whose original values it does not change, or as a new
// combination when it fits none. A matrix with an expression returns nil, and the runner expands it.
func staticMatrix(node *yaml.Node) []map[string]any {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	var keys []string
	var lists [][]any
	var include, exclude []map[string]any
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i].Value, node.Content[i+1]
		var decoded any
		if err := value.Decode(&decoded); err != nil {
			return nil
		}
		switch key {
		case "include", "exclude":
			list, ok := decoded.([]any)
			if !ok {
				return nil
			}
			for _, item := range list {
				entry, ok := item.(map[string]any)
				if !ok {
					return nil
				}
				if key == "include" {
					include = append(include, entry)
				} else {
					exclude = append(exclude, entry)
				}
			}
		default:
			list, ok := decoded.([]any)
			if !ok {
				return nil
			}
			keys = append(keys, key)
			lists = append(lists, list)
		}
	}
	combos := []map[string]any{{}}
	if len(keys) == 0 {
		combos = nil
	}
	for k, key := range keys {
		var next []map[string]any
		for _, combo := range combos {
			for _, value := range lists[k] {
				grown := make(map[string]any, len(combo)+1)
				for name, v := range combo {
					grown[name] = v
				}
				grown[key] = value
				next = append(next, grown)
			}
		}
		combos = next
	}
	kept := combos[:0]
	for _, combo := range combos {
		excluded := false
		for _, entry := range exclude {
			if matches(combo, entry) {
				excluded = true
				break
			}
		}
		if !excluded {
			kept = append(kept, combo)
		}
	}
	combos = kept
	original := make(map[string]bool, len(keys))
	for _, key := range keys {
		original[key] = true
	}
	for _, entry := range include {
		added := false
		for _, combo := range combos {
			fits := true
			for key, value := range entry {
				if original[key] && !sameValue(combo[key], value) {
					fits = false
					break
				}
			}
			if !fits {
				continue
			}
			for key, value := range entry {
				combo[key] = value
			}
			added = true
		}
		if !added {
			copied := make(map[string]any, len(entry))
			for key, value := range entry {
				copied[key] = value
			}
			combos = append(combos, copied)
		}
	}
	if len(combos) == 0 {
		return nil
	}
	return combos
}

// matches says whether every value of entry equals the combination's value of its key.
func matches(combo, entry map[string]any) bool {
	for key, value := range entry {
		if !sameValue(combo[key], value) {
			return false
		}
	}
	return true
}

// sameValue compares two values of a matrix by their JSON form, so that a number read from YAML
// equals the same number read from JSON.
func sameValue(a, b any) bool { return canonical(a) == canonical(b) }

// canonical returns the JSON form of a value of a matrix, with the keys of every map sorted.
func canonical(value any) string {
	encoded, err := json.Marshal(normalize(value))
	if err != nil {
		return ""
	}
	return string(encoded)
}

// normalize turns the maps that YAML decodes into maps that JSON can encode, and every number into
// a float64, as JSON decodes it.
func normalize(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = normalize(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = normalize(item)
		}
		return out
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case uint64:
		return float64(v)
	}
	return value
}

// matrixLabel names a combination as GitHub does: its values in the order of their keys.
func matrixLabel(combo map[string]any) string {
	keys := make([]string, 0, len(combo))
	for key := range combo {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		switch v := combo[key].(type) {
		case string:
			parts = append(parts, v)
		default:
			parts = append(parts, strings.Trim(canonical(v), "\""))
		}
	}
	return strings.Join(parts, ", ")
}

// mapEntry returns the key and the value of a mapping's key, or nils.
func mapEntry(node *yaml.Node, key string) (*yaml.Node, *yaml.Node) {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i], node.Content[i+1]
		}
	}
	return nil, nil
}

func mapValue(node *yaml.Node, key string) *yaml.Node {
	_, value := mapEntry(node, key)
	return value
}

func scalarValue(node *yaml.Node) string {
	if node != nil && node.Kind == yaml.ScalarNode {
		return node.Value
	}
	return ""
}

// runEvents are the triggers that a run on the machine has a local context for.
var runEvents = []string{"push", "pull_request", "schedule", "workflow_dispatch", "repository_dispatch"}

// Report each incompatible event, even on a mixed workflow.
func unsupportedTriggers(on *yaml.Node) []string {
	if on == nil {
		return nil
	}
	var out []string
	switch on.Kind {
	case yaml.ScalarNode:
		out = append(out, on.Value)
	case yaml.SequenceNode:
		for _, item := range on.Content {
			out = append(out, item.Value)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(on.Content); i += 2 {
			out = append(out, on.Content[i].Value)
		}
	}
	kept := out[:0]
	for _, event := range out {
		if event != "" && !slices.Contains(runEvents, event) {
			kept = append(kept, event)
		}
	}
	return kept
}

func declaresEvent(on *yaml.Node, event string) bool {
	switch on.Kind {
	case yaml.ScalarNode:
		return on.Value == event
	case yaml.MappingNode:
		return mapValue(on, event) != nil
	case yaml.SequenceNode:
		for _, item := range on.Content {
			if item.Value == event {
				return true
			}
		}
	}
	return false
}

func dispatchDefaults(inputs *yaml.Node) map[string]any {
	values := make(map[string]any)
	if inputs == nil || inputs.Kind != yaml.MappingNode {
		return values
	}
	for i := 0; i+1 < len(inputs.Content); i += 2 {
		id, spec := inputs.Content[i].Value, inputs.Content[i+1]
		var value any
		if initial := mapValue(spec, "default"); initial != nil {
			if initial.Decode(&value) != nil {
				continue
			}
		} else {
			switch scalarValue(mapValue(spec, "type")) {
			case "boolean":
				value = false
			case "number":
				value = 0
			default:
				value = ""
			}
		}
		values[id] = value
	}
	return values
}

// dispatchInputs lists the fields the owner can fill, and distinguishes explicit defaults from
// the implicit values used when a run starts.
func dispatchInputs(inputs *yaml.Node, defaults map[string]any) []*linkv1.DispatchInput {
	if inputs == nil || inputs.Kind != yaml.MappingNode {
		return nil
	}
	fields := make([]*linkv1.DispatchInput, 0, len(inputs.Content)/2)
	for i := 0; i+1 < len(inputs.Content); i += 2 {
		name, spec := inputs.Content[i].Value, inputs.Content[i+1]
		field := &linkv1.DispatchInput{Name: name, Type: scalarValue(mapValue(spec, "type"))}
		if description := mapValue(spec, "description"); description != nil && description.Tag == "!!str" {
			field.Description = cut(description.Value, maxDispatchDescriptionBytes)
		}
		if field.Type == "" {
			field.Type = "string"
		}
		if required := mapValue(spec, "required"); required != nil {
			_ = required.Decode(&field.Required)
		}
		if mapValue(spec, "default") != nil {
			switch value := defaults[name].(type) {
			case bool, int, int64, uint64, float64, string:
				field.DefaultValue, _ = structpb.NewValue(value)
			}
		}
		if options := mapValue(spec, "options"); field.Type == "choice" && options != nil && options.Kind == yaml.SequenceNode {
			for _, option := range options.Content {
				if option.Kind == yaml.ScalarNode {
					field.Options = append(field.Options, option.Value)
				}
			}
		}
		fields = append(fields, field)
	}
	return fields
}

func matrixExpression(node *yaml.Node) bool {
	if node == nil {
		return false
	}
	if node.Kind == yaml.ScalarNode && strings.Contains(node.Value, "${{") {
		return true
	}
	for _, child := range node.Content {
		if matrixExpression(child) {
			return true
		}
	}
	return false
}

// cut shortens a text to at most limit bytes, at a whole character, and replaces invalid UTF-8.
func cut(text string, limit int) string {
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "�")
	}
	if len(text) <= limit {
		return text
	}
	end := limit
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end]
}

// Prepare returns the copy of the file that the runner runs: every job runs on the host, as the
// label self-hosted, and a refused job has one step that fails, with the identifier refusedStep, in
// place of its own. It returns nil for a file that is not a workflow.
func (w *Workflow) Prepare() ([]byte, error) {
	if w.root == nil {
		return nil, errors.New("actions: the file is not a workflow")
	}
	root := w.root.Content[0]
	jobs := mapValue(root, "jobs")
	if jobs == nil || jobs.Kind != yaml.MappingNode {
		return nil, errors.New("actions: the file has no jobs")
	}
	for i := 0; i+1 < len(jobs.Content); i += 2 {
		body := jobs.Content[i+1]
		if body.Kind != yaml.MappingNode {
			continue
		}
		setValue(body, "runs-on", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: hostLabel})
		if strategy := mapValue(body, "strategy"); strategy != nil && strategy.Kind == yaml.MappingNode {
			// The host runner reaps stragglers at each job boundary. A single active matrix
			// job keeps those signals and the time limit scoped to the right step processes.
			setValue(strategy, "max-parallel", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "1"})
		}
		refused := ""
		for _, job := range w.Jobs {
			if job.ID == jobs.Content[i].Value {
				refused = job.Refused
			}
		}
		if refused == "" {
			continue
		}
		for _, key := range []string{"container", "services", "uses", "with", "secrets", "environment"} {
			removeKey(body, key)
		}
		step := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
			scalar("id"), scalar(refusedStep),
			scalar("run"), scalar("exit 1"),
		}}
		setValue(body, "steps", &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{step}})
	}
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(w.root); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// hostLabel is the label that the runner maps to the host.
const hostLabel = "self-hosted"

// refusedStep is the identifier of the one step of a refused job.
const refusedStep = "lgtm-refused"

func scalar(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}

func setValue(node *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			node.Content[i+1] = value
			return
		}
	}
	node.Content = append(node.Content, scalar(key), value)
}

func removeKey(node *yaml.Node, key string) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			node.Content = append(node.Content[:i], node.Content[i+2:]...)
			return
		}
	}
}
