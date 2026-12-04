package actions

import (
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// checkoutAction is the published action that checks out a repository.
const checkoutAction = "actions/checkout"

// ownRepository matches the input repository that names the run's own repository by expression.
var ownRepository = regexp.MustCompile(`^\$\{\{\s*github\.repository\s*\}\}$`)

// runRepository returns the owner/name that a run sees as GITHUB_REPOSITORY: the server's name of
// the repository, or, when the server sent none that GitHub would allow, "local/" and the name of
// the checkout's folder.
func runRepository(sent, main string) string {
	if owner, name, ok := strings.Cut(sent, "/"); ok && slugPart(owner) && slugPart(name) {
		return sent
	}
	var out strings.Builder
	for _, c := range filepath.Base(main) {
		if out.Len() >= 100 {
			break
		}
		if nameCharacter(c) {
			out.WriteRune(c)
		} else {
			out.WriteByte('-')
		}
	}
	name := strings.Trim(out.String(), "-")
	if !slugPart(name) {
		name = "repository"
	}
	return "local/" + name
}

func slugPart(part string) bool {
	if part == "" || part == "." || part == ".." || len(part) > 100 {
		return false
	}
	for _, c := range part {
		if !nameCharacter(c) {
			return false
		}
	}
	return true
}

func nameCharacter(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.'
}

// LocalCheckout makes each step that checks out the run's own repository with actions/checkout use
// the run's worktree, which is at the run's commit. The runner copies the worktree in place of such
// a step, with no GitHub token and no fetch, when the step names no ref and no other repository. The
// step therefore keeps only its input path, whatever its ref, fetch-depth or token say. A step that
// checks out another repository stays as it is. It returns the number of steps it changed.
func (w *Workflow) LocalCheckout(repository string) int {
	if w.root == nil {
		return 0
	}
	jobs := mapValue(w.root.Content[0], "jobs")
	if jobs == nil || jobs.Kind != yaml.MappingNode {
		return 0
	}
	changed := 0
	for i := 0; i+1 < len(jobs.Content); i += 2 {
		steps := mapValue(jobs.Content[i+1], "steps")
		if steps == nil || steps.Kind != yaml.SequenceNode {
			continue
		}
		for _, step := range steps.Content {
			if localCheckout(step, repository) {
				changed++
			}
		}
	}
	return changed
}

// localCheckout changes one step when it checks out the run's own repository.
func localCheckout(step *yaml.Node, repository string) bool {
	if step.Kind != yaml.MappingNode {
		return false
	}
	uses := mapValue(step, "uses")
	if uses == nil || uses.Kind != yaml.ScalarNode {
		return false
	}
	action, version, ok := strings.Cut(strings.TrimSpace(uses.Value), "@")
	if !ok || version == "" || !strings.EqualFold(action, checkoutAction) {
		return false
	}
	with := mapValue(step, "with")
	if with != nil && with.Kind != yaml.MappingNode {
		return false
	}
	if named := mapValue(with, "repository"); named != nil {
		value := strings.TrimSpace(scalarValue(named))
		if named.Kind != yaml.ScalarNode || value != "" && !strings.EqualFold(value, repository) && !ownRepository.MatchString(value) {
			return false
		}
	}
	setValue(step, "uses", scalar(checkoutAction+"@"+version))
	path := mapValue(with, "path")
	if path == nil {
		removeKey(step, "with")
	} else {
		setValue(step, "with", &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{scalar("path"), path}})
	}
	return true
}
