package board

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
)

// A pending delivery can start at the merge of the previous delivery on GitHub.
const importDeliveryBase = "coalesce(nullif(o.refresh_base,'')," + importscope.SourceCommit + ")"

var importPathBrief = "Limit every import commit to " + importpaths.DeliveryPaths() + ". Moving a file in a later commit does not remove it from the history.\n"

// Check the submitting agent's checkout before recording work for the candidate.
// The runner observes the task head. Verify submits the integrated team head.
func (b *Board) checkImportPaths(ctx context.Context, q querier, project, agent, commit string) error {
	var source string
	var direct bool
	if err := q.QueryRow(ctx, `SELECT p.import_start_commit IS NOT NULL, `+importDeliveryBase+`
 FROM projects p LEFT JOIN import_options o ON o.project_id=p.id WHERE p.id=$1`, project).Scan(&direct, &source); err != nil || !direct {
		return err
	}
	var machine, folder string
	if err := q.QueryRow(ctx, `SELECT a.machine_id,coalesce(a.worktree_path,CASE WHEN a.branch IS NULL THEN l.worktree_path END,'')
 FROM agents a LEFT JOIN agents l ON l.id=a.started_by_agent_id AND l.machine_id=a.machine_id AND l.project_id=a.project_id
 WHERE a.id=$1 AND a.project_id=$2`, agent, project).Scan(&machine, &folder); err != nil {
		return err
	}
	unavailable := &Refusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Passes: true, Sentence: "Studio could not check the import history. Make sure the runner is connected and the checkout contains the commit " + source + ". Merge that commit if it is missing, then try again."}
	if folder == "" || !commitForm.MatchString(source) || b.ImportHistory == nil {
		return unavailable
	}
	// Compare the checkout against the same revision used to bound the
	// history. Refresh probes omit Revision and exclude known Studio tips.
	key := strings.Join([]string{"import history", project, agent, machine, folder, source, commit}, "\x00")
	got, _ := link.Ask(ctx, key, func(ctx context.Context) any {
		probe := &linkv1.ArchitectureProbe{Revision: source, ImportSince: source}
		result, err := b.ImportHistory(ctx, machine, machinecalls.Request{Call: &linkv1.MachineCall{
			CheckoutPath: folder, Kind: &linkv1.MachineCall_Architecture{Architecture: &linkv1.ArchitectureCall{
				Action: &linkv1.ArchitectureCall_Probe{Probe: probe},
			}},
		}})
		if err != nil || result.EndError != nil {
			return nil
		}
		return result.Reply.GetArchitecture().GetProbe()
	}).(*linkv1.ArchitectureProbeReply)
	if !got.GetCompared() || !got.ImportCompared || got.ImportCommitsTruncated || !commitForm.MatchString(got.Revision) {
		return unavailable
	}
	if commit != "" && got.Revision != commit {
		return invalid("The checkout head changed. Check the commit and finish the task again.")
	}
	if got.ChangedFiles == 0 && len(got.ChangedPaths) == 0 {
		return nil
	}
	var names []string
	size := 0
	for _, name := range got.ChangedPaths {
		quoted := strconv.Quote(name)
		if size+len(quoted) > maxListBytes {
			break
		}
		names = append(names, quoted)
		size += len(quoted) + 2
	}
	if len(names) == 0 {
		return unavailable
	}
	files := strings.Join(names, ", ")
	if left := int(got.ChangedFiles) - len(names); left > 0 {
		files += fmt.Sprintf(" and %d more files", left)
	}
	return invalid("The import history since source commit " + source + " includes " + files + ". " + strings.TrimSpace(importPathBrief) + " Rebuild each affected commit without those files before submitting again. If the files came from the import branch, the Import lead must rebuild that branch without them.")
}
