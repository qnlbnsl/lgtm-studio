package agents

import "github.com/qnlbnsl/lgtm-studio/src/contracts/agentreports"

// failureSentences are the server's fixed sentences for the stored failure reasons of an agent.
var failureSentences = map[string]string{
	"account_unreadable":     agentreports.IdentityUnreadable,
	"account_check_died":     "The harness did not start or died during the account check.",
	"account_blocked":        "The account was blocked.",
	"quota_exhausted":        "The account ran out of usage.",
	"adapter_missing":        "The harness's adapter is missing on the machine.",
	"signed_out":             "The harness is not signed in on the machine.",
	"choice_refused":         "The harness refused the model, the effort or the permission level.",
	"level_not_offered":      "This harness does not offer that permission level.",
	"model_unavailable":      "The saved model assignment is no longer available.",
	"start_timed_out":        "The start did not finish in time.",
	"start_not_delivered":    "The start did not reach the machine.",
	"start_interrupted":      "The start was interrupted.",
	"folder_missing":         "The folder is missing on the machine.",
	"folder_changed":         "The folder was replaced while the agent worked.",
	"process_ended":          "The harness's process died.",
	"cancel_ignored":         "The harness ignored a cancellation.",
	"runner_restarted":       "The runner restarted.",
	"machine_did_not_answer": "The machine did not answer.",
	"machine_removed":        "The machine was removed.",
	"history_restored":       "The machine's history was restored to the server's state.",
	"process_not_reported":   "The runner did not report the harness's process.",
	"session_missing":        "The saved session is missing.",
	"instructions_missing":   "The start's instructions could not be fetched or did not match.",
	"worktree_refused":       "The worktree could not be made.",
	"account_changed":        "Studio could not verify the selected account on this machine. Check the sign-in before trying again.",
	"machine_restarted":      "The machine restarted, and LGTM Studio could not resume the agent.",
	"runner_updated":         "The runner was updated, and LGTM Studio could not resume the agent.",
}

// FailureSentence returns the server's fixed sentence for a stored failure reason of an agent.
func FailureSentence(reason string) string {
	if sentence, ok := failureSentences[reason]; ok {
		return sentence
	}
	return "The agent errored for another reason."
}
