// Package studioevents defines the portable subset of local workflow subscriptions.
package studioevents

import (
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const (
	TaskCompleted  = "studio:task_completed"
	ReviewFinished = "studio:review_finished"
	MergeFinished  = "studio:merge_finished"
)

func Known(event string) bool {
	return event == TaskCompleted || event == ReviewFinished || event == MergeFinished
}

func Workflow(file string) bool {
	name, ok := strings.CutPrefix(file, ".github/workflows/")
	ext := path.Ext(name)
	return ok && len(file) <= 512 && utf8.ValidString(file) && !strings.ContainsFunc(file, unicode.IsControl) &&
		!strings.ContainsAny(name, "/\\") && !strings.HasPrefix(name, ".") && (ext == ".yml" || ext == ".yaml")
}

func Valid(list []*web.StudioActionTrigger) bool {
	if len(list) > 64 {
		return false
	}
	seen := map[[2]string]bool{}
	for _, item := range list {
		key := [2]string{item.GetEvent(), item.GetWorkflow()}
		if !Known(key[0]) || !Workflow(key[1]) || seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

func Contains(list []*web.StudioActionTrigger, item *web.StudioActionTrigger) bool {
	for _, other := range list {
		if other.GetEvent() == item.GetEvent() && other.GetWorkflow() == item.GetWorkflow() {
			return true
		}
	}
	return false
}

// Matches verifies the approved pair against a committed main branch.
func Matches(inv *web.RepositoryInventory, setup, event, file, digest string) bool {
	if inv == nil || inv.Invalid || inv.SetupObject != setup || !Contains(inv.ActionTriggers, &web.StudioActionTrigger{Event: event, Workflow: file}) {
		return false
	}
	for _, f := range inv.StudioWorkflows {
		if f.Path == file && digest != "" && f.WorkflowSha256 == digest {
			return true
		}
	}
	return false
}
